package longhorn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

const (
	// Driver is the CSI driver of the package's volumes.
	Driver = "driver.longhorn.io"
	// className is the StorageClass the chart makes.
	className = "longhorn"

	claimLabel  = "serendip.dev/volume-id"
	volumeLabel = "longhornvolume"

	apiPath = "/apis/longhorn.io/v1beta2/namespaces/" + Namespace
)

const startOver = "restore a backup, or delete the Volume to start empty"

// Claims makes apps' replicated volumes. Deleting them is the same for
// every kind of storage, so it's the local provider's.
type Claims struct {
	client *kubernetes.Client
}

// NewClaims is a Claims on the cluster c reaches.
func NewClaims(c *kubernetes.Client) *Claims { return &Claims{client: c} }

type claimSpec struct {
	AccessModes []string `json:"accessModes"`
	Resources   struct {
		Requests map[string]string `json:"requests"`
	} `json:"resources"`
	StorageClassName string `json:"storageClassName"`
	VolumeName       string `json:"volumeName,omitempty"`
}

// EnsureClaim makes c's claim if it's missing and create is true, and
// reports its state. A claim that exists isn't written again.
func (p *Claims) EnsureClaim(ctx context.Context, c reconcile.Claim, create bool) (reconcile.ClaimState, error) {
	path := "/api/v1/namespaces/" + c.Place + "/persistentvolumeclaims/" + c.Name
	obj, err := p.client.Get(ctx, path)
	if errors.Is(err, kubernetes.ErrNotFound) {
		if !create {
			return reconcile.ClaimState{}, nil
		}
		spec := claimSpec{AccessModes: []string{"ReadWriteOnce"}, StorageClassName: className}
		spec.Resources.Requests = map[string]string{"storage": strconv.FormatInt(c.SizeBytes, 10)}
		raw, merr := json.Marshal(spec)
		if merr != nil {
			return reconcile.ClaimState{}, fmt.Errorf("longhorn: encode claim %s: %w", c.Name, merr)
		}
		obj, err = p.client.Apply(ctx, path, kubernetes.Object{
			APIVersion: "v1", Kind: "PersistentVolumeClaim",
			Metadata: kubernetes.ObjectMeta{Name: c.Name, Namespace: c.Place,
				Labels: map[string]string{"app.kubernetes.io/managed-by": "serendip", claimLabel: c.VolumeID}},
			Spec: raw,
		}, kubernetes.FieldManager)
	}
	if err != nil {
		return reconcile.ClaimState{}, fmt.Errorf("longhorn: claim %s: %w", c.Name, err)
	}
	if obj.Metadata.Labels[claimLabel] != c.VolumeID {
		return reconcile.ClaimState{}, fmt.Errorf("longhorn: claim %s isn't this Volume's", c.Name)
	}
	return p.state(ctx, obj)
}

// state reads what the cluster made of a claim. The volume is a block
// device of its size, so files can't outgrow it. Growing one isn't built,
// so it isn't offered.
func (p *Claims) state(ctx context.Context, obj kubernetes.Object) (reconcile.ClaimState, error) {
	var spec claimSpec
	var status struct {
		Phase string `json:"phase"`
	}
	if err := decode(obj, &spec, &status); err != nil {
		return reconcile.ClaimState{}, err
	}
	st := reconcile.ClaimState{Exists: true, SizeEnforced: true}
	switch {
	case obj.Metadata.DeletionTimestamp != "":
		st.Reason, st.Message = "Terminating", "the storage is being removed from the cluster"
		return st, nil
	case status.Phase == "" || status.Phase == "Pending":
		st.Reason, st.Message = reconcile.ReasonPending, "the storage is being made"
		return st, nil
	case status.Phase != "Bound":
		st.Reason, st.Message = status.Phase, "the cluster reports the storage as "+status.Phase
		return st, nil
	}
	vol, err := p.client.Get(ctx, apiPath+"/volumes/"+spec.VolumeName)
	if errors.Is(err, kubernetes.ErrNotFound) {
		st.Reason, st.Message = reconcile.ReasonDataMissing, "the storage is gone from the cluster, with any data in it; "+startOver
		return st, nil
	}
	if err != nil {
		return reconcile.ClaimState{}, fmt.Errorf("longhorn: read volume %s: %w", spec.VolumeName, err)
	}
	var want struct {
		Replicas int `json:"numberOfReplicas"`
	}
	var health struct {
		Robustness string `json:"robustness"`
		ActualSize int64  `json:"actualSize"`
	}
	if err := decode(vol, &want, &health); err != nil {
		return reconcile.ClaimState{}, err
	}
	nodes, held, err := p.copies(ctx, spec.VolumeName)
	if err != nil {
		return reconcile.ClaimState{}, err
	}
	st.Nodes, st.Copies, st.Wanted = nodes, len(nodes), want.Replicas
	switch {
	case !held && (health.ActualSize > 0 || health.Robustness == "faulted"):
		// Its last copy went with a removed node, acknowledged (T017).
		st.Reason, st.Message = reconcile.ReasonDataMissing, "no copy of the data is left in the cluster; "+startOver
	case !held:
		st.Reason, st.Message = reconcile.ReasonWaitingForFirstUse, "the copies are made when the app first starts"
	case len(nodes) == 0 || health.Robustness == "faulted":
		st.Reason, st.Message = "NoUsableCopy", "no copy of the data can be used now. If the nodes that hold them come back, so does the data; otherwise restore a backup"
	default:
		st.Bound = true
	}
	return st, nil
}

// copies are the nodes with a complete copy of a volume, sorted, and whether
// any copy has held data: until it's first attached, no copy is complete and
// none has failed. A copy on a node that isn't ready doesn't count: the
// package goes on calling it healthy for a while after the node is lost.
func (p *Claims) copies(ctx context.Context, volume string) (nodes []string, held bool, err error) {
	list, err := p.client.List(ctx, apiPath+"/replicas?labelSelector="+url.QueryEscape(volumeLabel+"="+volume))
	if err != nil {
		return nil, false, fmt.Errorf("longhorn: list volume %s's copies: %w", volume, err)
	}
	ready, err := p.readyNodes(ctx)
	if err != nil {
		return nil, false, err
	}
	for _, o := range list {
		var r struct {
			NodeID    string `json:"nodeID"`
			HealthyAt string `json:"healthyAt"`
			FailedAt  string `json:"failedAt"`
		}
		if err := decode(o, &r, nil); err != nil {
			return nil, false, err
		}
		held = held || r.HealthyAt != "" || r.FailedAt != ""
		// One being rebuilt has no healthyAt until it's whole.
		if r.HealthyAt != "" && r.FailedAt == "" && ready[r.NodeID] {
			nodes = append(nodes, r.NodeID)
		}
	}
	slices.Sort(nodes)
	return slices.Compact(nodes), held, nil
}

func (p *Claims) readyNodes(ctx context.Context) (map[string]bool, error) {
	items, err := p.client.List(ctx, "/api/v1/nodes")
	if err != nil {
		return nil, fmt.Errorf("longhorn: list the cluster's nodes: %w", err)
	}
	out := map[string]bool{}
	for _, o := range items {
		n, err := readNode(o)
		if err != nil {
			return nil, err
		}
		out[n.name] = n.ready
	}
	return out, nil
}

// decode reads o's spec and status; either target may be nil.
func decode(o kubernetes.Object, spec, status any) error {
	for _, part := range []struct {
		raw  json.RawMessage
		into any
	}{{o.Spec, spec}, {o.Status, status}} {
		if part.into == nil || len(part.raw) == 0 {
			continue
		}
		if err := json.Unmarshal(part.raw, part.into); err != nil {
			return fmt.Errorf("longhorn: decode %s %s: %w", o.Kind, o.Metadata.Name, err)
		}
	}
	return nil
}
