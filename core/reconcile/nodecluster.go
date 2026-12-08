package reconcile

import (
	"context"
	"errors"
	"slices"
	"strings"
)

// NodeCluster is the Compute capability (spec 031 plan decision 15): what
// the node reconcilers, the topology planner and the node routes read from
// and do to the cluster's machines. A provider implements it over a real
// cluster; core never names the product (constitution 1).
//
// Every method takes the cluster's own name for a machine (the
// Node's status.kubernetesName), never a Serendip Node ID: mapping one to
// the other is the caller's.
type NodeCluster interface {
	// Nodes lists the cluster's machines as the cluster sees them.
	Nodes(ctx context.Context) ([]ClusterNode, error)
	// SetSchedulable cordons (on false) or uncordons (on true) a machine.
	// ErrNotInCluster when the cluster has no machine by that name.
	SetSchedulable(ctx context.Context, name string, on bool) error
	// Evict makes one pass over the pods on a machine, asking each to
	// leave through the cluster's eviction rules (disruption budgets
	// respected; per-machine daemons, static pods and finished pods left
	// where they are). A pod using a volume local to this machine is
	// evicted only when acknowledged names that volume (VolumeRef.Volume);
	// a pod nothing would re-create is never evicted. remaining are the
	// pods still on the machine after the pass, each with why, sorted;
	// one asked to leave in this pass is there too, as PodTerminating.
	// The drain is done when a pass finds none. A caller repeats passes
	// for its own bound (plan decision 12: 10 minutes). With an error,
	// remaining holds what the pass saw before it.
	Evict(ctx context.Context, name string, acknowledged []string) (remaining []PodRef, err error)
	// DeleteNode deletes a machine's record from the cluster (a control
	// plane member leaves the datastore with it). Deleting one that's
	// already gone is no error.
	DeleteNode(ctx context.Context, name string) error
	// LocalVolumes are the bound volumes whose data lives only on this
	// machine's disk, by their claims.
	LocalVolumes(ctx context.Context, name string) ([]VolumeRef, error)
	// ManagedObjects snapshots the cluster objects Serendip manages, for
	// the HA plan's before/after check (plan decision 11, steps 1 and 4).
	ManagedObjects(ctx context.Context) (Snapshot, error)
	// PlatformWorkloads are the platform packages' workloads and the
	// machines their running replicas are on.
	PlatformWorkloads(ctx context.Context) ([]WorkloadPlacement, error)
}

// ErrNotInCluster: the cluster has no machine by the name given.
var ErrNotInCluster = errors.New("no such machine in the cluster")

// ClusterNode is one machine as the cluster reports it.
type ClusterNode struct {
	Name string
	// UID changes when a machine is deleted and joins again under the
	// same name.
	UID   string
	Ready bool
	// ControlPlane: the machine is a control plane member; DatastoreMember:
	// it holds a copy of the cluster's replicated datastore.
	ControlPlane    bool
	DatastoreMember bool
	// Version is the machine's cluster software version, as reported.
	Version string
	// Addresses are the machine's internal IP addresses first, then its
	// external ones, as reported (never a DNS name).
	Addresses     []string
	Unschedulable bool
}

// Why a pod is still on a machine after an eviction pass.
const (
	// PodTerminating: asked to leave (in this pass or before) and still
	// stopping.
	PodTerminating = "Terminating"
	// PodLocalVolume: it uses a volume on this machine's local disk that
	// the request didn't acknowledge.
	PodLocalVolume = "LocalVolume"
	// PodUnmanaged: no controller would re-create it elsewhere, so
	// evicting it would lose it; it's for a person to move or delete.
	PodUnmanaged = "Unmanaged"
	// PodDisruptionBudget: its disruption budget allows no more
	// disruptions now; a later pass may succeed.
	PodDisruptionBudget = "DisruptionBudget"
	// PodEvictionRefused: the cluster refused the eviction for another
	// reason, named in Message.
	PodEvictionRefused = "EvictionRefused"
)

// PodRef names a pod and, in Evict's answer, why it's still there.
type PodRef struct {
	Namespace string
	Name      string
	Reason    string
	Message   string
}

// String is namespace/name.
func (p PodRef) String() string { return p.Namespace + "/" + p.Name }

// VolumeRef is a bound volume and its claim. Volume, unique in the
// cluster, is the name a remove's acknowledgement uses.
type VolumeRef struct {
	Volume         string
	ClaimNamespace string
	Claim          string
}

// ObjectRef names one cluster object, with the UID that tells a
// re-created object from the original.
type ObjectRef struct {
	Kind      string
	Namespace string
	Name      string
	UID       string
}

// Snapshot is the managed objects at one moment, sorted.
type Snapshot struct {
	Objects []ObjectRef
}

// Missing are the objects in s that after doesn't hold, with the same
// UID: gone, or re-created (which loses what the original held), sorted.
func (s Snapshot) Missing(after Snapshot) []ObjectRef {
	have := make(map[ObjectRef]bool, len(after.Objects))
	for _, o := range after.Objects {
		have[o] = true
	}
	var out []ObjectRef
	for _, o := range s.Objects {
		if !have[o] {
			out = append(out, o)
		}
	}
	slices.SortFunc(out, CompareObjectRef)
	return out
}

// Counts are the snapshot's objects by kind.
func (s Snapshot) Counts() map[string]int {
	out := map[string]int{}
	for _, o := range s.Objects {
		out[o.Kind]++
	}
	return out
}

// CompareObjectRef orders by kind, namespace and name.
func CompareObjectRef(a, b ObjectRef) int {
	if c := strings.Compare(a.Kind, b.Kind); c != 0 {
		return c
	}
	if c := strings.Compare(a.Namespace, b.Namespace); c != 0 {
		return c
	}
	return strings.Compare(a.Name, b.Name)
}

// WorkloadPlacement is one platform workload: the packages its namespace
// belongs to (two packages may share one) and the machine each ready
// replica is on, sorted (one entry per replica; a workload with none
// ready has none).
type WorkloadPlacement struct {
	Packages []string
	Kind     string
	Workload string // namespace/name
	Nodes    []string
}
