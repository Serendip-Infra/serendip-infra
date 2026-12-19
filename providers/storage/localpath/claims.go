package localpath

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// Apps' volumes (spec 032 plan decision 4) use the cluster's own
// local-path provisioner, since an app's pod gives it the node to make the
// directory on. Spec 007's Volumes have no pod, hence Provider's static
// binding.

// provisionerName is how the class is found: K3s calls it "local-path"
// and kind "standard".
const provisionerName = "rancher.io/local-path"

const (
	claimLabel       = "serendip.dev/volume-id"
	defaultClassNote = "storageclass.kubernetes.io/is-default-class"
	hostnameLabel    = "kubernetes.io/hostname"
)

var _ reconcile.ClaimProvider = (*Provider)(nil)

func claimsPath(namespace string) string {
	return "/api/v1/namespaces/" + namespace + "/persistentvolumeclaims"
}

type appClaimSpec struct {
	AccessModes      []string     `json:"accessModes"`
	Resources        pvcResources `json:"resources"`
	StorageClassName string       `json:"storageClassName"`
	VolumeName       string       `json:"volumeName,omitempty"`
}

// EnsureClaim makes c's claim on the local-path class if it's missing and
// create is true, and reports its state. A claim that exists isn't written
// again: its spec can't change.
func (p *Provider) EnsureClaim(ctx context.Context, c reconcile.Claim, create bool) (reconcile.ClaimState, error) {
	path := claimsPath(c.Place) + "/" + c.Name
	obj, err := p.client.Get(ctx, path)
	if errors.Is(err, kubernetes.ErrNotFound) {
		if !create {
			return reconcile.ClaimState{}, nil
		}
		obj, err = p.createClaim(ctx, path, c)
	}
	if err != nil {
		return reconcile.ClaimState{}, fmt.Errorf("localpath: claim %s: %w", c.Name, err)
	}
	if owner := obj.Metadata.Labels[claimLabel]; owner != c.VolumeID {
		return reconcile.ClaimState{}, fmt.Errorf("localpath: claim %s isn't this Volume's", c.Name)
	}
	return p.claimState(ctx, obj)
}

func (p *Provider) createClaim(ctx context.Context, path string, c reconcile.Claim) (kubernetes.Object, error) {
	class, err := p.localClass(ctx)
	if err != nil {
		return kubernetes.Object{}, err
	}
	spec, err := json.Marshal(appClaimSpec{
		AccessModes:      []string{"ReadWriteOnce"},
		Resources:        pvcResources{Requests: map[string]string{"storage": quantityBytes(c.SizeBytes)}},
		StorageClassName: class,
	})
	if err != nil {
		return kubernetes.Object{}, fmt.Errorf("marshal its spec: %w", err)
	}
	return p.client.Apply(ctx, path, kubernetes.Object{
		APIVersion: "v1",
		Kind:       "PersistentVolumeClaim",
		Metadata: kubernetes.ObjectMeta{Name: c.Name, Namespace: c.Place,
			Labels: map[string]string{"app.kubernetes.io/managed-by": "serendip", claimLabel: c.VolumeID}},
		Spec: spec,
	}, kubernetes.FieldManager)
}

// localClass is the local-path provisioner's class: the cluster's default
// if that's one, else the first by name.
func (p *Provider) localClass(ctx context.Context) (string, error) {
	raw, err := p.client.GetRaw(ctx, "/apis/storage.k8s.io/v1/storageclasses")
	if err != nil {
		return "", fmt.Errorf("list storage classes: %w", err)
	}
	var list struct {
		Items []struct {
			Metadata    kubernetes.ObjectMeta `json:"metadata"`
			Provisioner string                `json:"provisioner"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return "", fmt.Errorf("decode storage classes: %w", err)
	}
	var names []string
	for _, c := range list.Items {
		if c.Provisioner != provisionerName {
			continue
		}
		if c.Metadata.Annotations[defaultClassNote] == "true" {
			return c.Metadata.Name, nil
		}
		names = append(names, c.Metadata.Name)
	}
	if len(names) == 0 {
		return "", fmt.Errorf("the cluster has no storage class of the local-path provisioner (%s)", provisionerName)
	}
	return slices.Min(names), nil
}

// claimState reads what the cluster made of a claim. Local storage keeps
// one copy, doesn't enforce the size and can't grow.
func (p *Provider) claimState(ctx context.Context, obj kubernetes.Object) (reconcile.ClaimState, error) {
	var spec appClaimSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		return reconcile.ClaimState{}, fmt.Errorf("localpath: decode claim %s: %w", obj.Metadata.Name, err)
	}
	var status pvcStatusWire
	if len(obj.Status) > 0 {
		if err := json.Unmarshal(obj.Status, &status); err != nil {
			return reconcile.ClaimState{}, fmt.Errorf("localpath: decode claim %s's status: %w", obj.Metadata.Name, err)
		}
	}
	st := reconcile.ClaimState{Exists: true, Copies: 1}
	switch {
	case obj.Metadata.DeletionTimestamp != "":
		st.Reason, st.Message = "Terminating", "the storage is being removed from the cluster"
	case status.Phase == "Bound":
		st.Bound = true
	case status.Phase == "" || status.Phase == "Pending":
		st.Reason, st.Message = reconcile.ReasonWaitingForFirstUse, "the storage is made on the node where the app first runs"
	default:
		st.Reason, st.Message = status.Phase, "the cluster reports the storage as "+status.Phase
	}
	if spec.VolumeName == "" {
		return st, nil
	}
	pv, err := p.client.Get(ctx, "/api/v1/persistentvolumes/"+spec.VolumeName)
	if errors.Is(err, kubernetes.ErrNotFound) {
		return st, nil // Lost, which the phase says.
	}
	if err != nil {
		return reconcile.ClaimState{}, fmt.Errorf("localpath: read volume %s: %w", spec.VolumeName, err)
	}
	st.Nodes, err = volumeNodes(pv)
	return st, err
}

// volumeNodes are the nodes a local volume is pinned to, sorted.
func volumeNodes(pv kubernetes.Object) ([]string, error) {
	var spec struct {
		NodeAffinity struct {
			Required struct {
				NodeSelectorTerms []struct {
					MatchExpressions []struct {
						Key      string   `json:"key"`
						Operator string   `json:"operator"`
						Values   []string `json:"values"`
					} `json:"matchExpressions"`
				} `json:"nodeSelectorTerms"`
			} `json:"required"`
		} `json:"nodeAffinity"`
	}
	if err := json.Unmarshal(pv.Spec, &spec); err != nil {
		return nil, fmt.Errorf("localpath: decode volume %s: %w", pv.Metadata.Name, err)
	}
	var nodes []string
	for _, t := range spec.NodeAffinity.Required.NodeSelectorTerms {
		for _, e := range t.MatchExpressions {
			if e.Key == hostnameLabel && e.Operator == "In" {
				nodes = append(nodes, e.Values...)
			}
		}
	}
	slices.Sort(nodes)
	return slices.Compact(nodes), nil
}

// DeleteClaim deletes one claim of a Volume. Once it's gone the provisioner
// removes its directory by itself, when its node can be reached.
func (p *Provider) DeleteClaim(ctx context.Context, volumeID, name string) (bool, error) {
	claims, err := p.client.List(ctx, "/api/v1/persistentvolumeclaims?labelSelector="+url.QueryEscape(claimLabel+"="+volumeID))
	if err != nil {
		return false, fmt.Errorf("localpath: list volume %s's claims: %w", volumeID, err)
	}
	gone := true
	for _, c := range claims {
		if c.Metadata.Name != name {
			continue
		}
		gone = false
		if c.Metadata.DeletionTimestamp != "" {
			continue
		}
		if err := p.client.Delete(ctx, claimsPath(c.Metadata.Namespace)+"/"+name); err != nil && !errors.Is(err, kubernetes.ErrNotFound) {
			return false, fmt.Errorf("localpath: delete claim %s: %w", name, err)
		}
	}
	return gone, nil
}

// DeleteClaims deletes every claim labelled with the Volume's ID, in any
// namespace, and reports whether they and the volumes behind them are
// gone. The cluster keeps a claim until no pod uses it, and the provisioner
// then removes the directory.
func (p *Provider) DeleteClaims(ctx context.Context, volumeID string) (bool, error) {
	claims, err := p.client.List(ctx, "/api/v1/persistentvolumeclaims?labelSelector="+url.QueryEscape(claimLabel+"="+volumeID))
	if err != nil {
		return false, fmt.Errorf("localpath: list volume %s's claims: %w", volumeID, err)
	}
	var errs []error
	for _, c := range claims {
		if c.Metadata.DeletionTimestamp != "" {
			continue
		}
		if err := p.client.Delete(ctx, claimsPath(c.Metadata.Namespace)+"/"+c.Metadata.Name); err != nil && !errors.Is(err, kubernetes.ErrNotFound) {
			errs = append(errs, fmt.Errorf("localpath: delete claim %s: %w", c.Metadata.Name, err))
		}
	}
	if len(errs) > 0 || len(claims) > 0 {
		return false, errors.Join(errs...)
	}
	// The claim goes before its data does, so the volumes are checked too.
	pvs, err := p.client.List(ctx, "/api/v1/persistentvolumes")
	if err != nil {
		return false, fmt.Errorf("localpath: list volumes: %w", err)
	}
	for _, pv := range pvs {
		var spec struct {
			ClaimRef struct {
				Name string `json:"name"`
			} `json:"claimRef"`
			ReclaimPolicy string `json:"persistentVolumeReclaimPolicy"`
		}
		if err := json.Unmarshal(pv.Spec, &spec); err != nil {
			return false, fmt.Errorf("localpath: decode volume %s: %w", pv.Metadata.Name, err)
		}
		n, ours := strings.CutPrefix(spec.ClaimRef.Name, reconcile.ClaimNamePrefix(volumeID))
		if _, err := strconv.Atoi(n); !ours || err != nil {
			continue
		}
		if spec.ReclaimPolicy == "Retain" {
			return false, fmt.Errorf("localpath: the cluster keeps volume %s (its reclaim policy is Retain); delete it and its data there", pv.Metadata.Name)
		}
		return false, nil
	}
	return true, nil
}
