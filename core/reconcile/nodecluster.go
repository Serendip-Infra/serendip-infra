package reconcile

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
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
	// the HA plan's before/after check (plan decision 11, steps 1 and 4)
	// and the bundled ingress controller's removal (spec 037). The
	// bundled controller's own objects are never in it: they aren't
	// Serendip's, and its removal deletes them.
	ManagedObjects(ctx context.Context) (Snapshot, error)
	// PlatformWorkloads are the platform packages' workloads and the
	// machines their running replicas are on.
	PlatformWorkloads(ctx context.Context) ([]WorkloadPlacement, error)
	// RefreshWatchers makes one pass at restarting every workload with a
	// pod created before since (the HA plan's conversion, Amendment 2):
	// the new datastore's revisions start below the old one's, so a
	// watch resumed across the conversion sees nothing.
	//
	//   - since is the same on every pass of one conversion: a workload
	//     is asked to restart once per since, the passes repeat until
	//     nothing is Waiting, and repeating one is safe. A pod's age is
	//     the cluster's record of its creation, on the cluster API's
	//     clock (this server's, on the primary).
	//   - The cluster's own system workloads go first, others only once
	//     those are back. Each restarts through its own rules (a
	//     rollout, or an eviction per old pod where it rolls only on
	//     delete). A workload is back when no pod of it predates since
	//     and its ready count reaches what it wants.
	//   - Named in Unavailable, restarted but not waited for: a workload
	//     with no available replica when it was first restarted (it
	//     wasn't serving before the conversion).
	//   - Named in Unmanaged, never restarted: a pod no controller would
	//     start again, and a workload whose rollout won't replace every
	//     pod (paused, partitioned).
	//   - Neither restarted nor named: a pod a Job controls. It ends,
	//     or its Job makes a new one, and a crash-looping container
	//     restarts its own process; a long-running one's watches are
	//     not refreshed (an accepted gap).
	//   - With nothing Waiting, it checks that a Service made now
	//     resolves through the cluster's DNS: it makes a temporary
	//     Service in the system's namespace and removes it.
	//
	// The result is valid only when err is nil. The caller's record of
	// the pass (the plan's step) is the audit trail of its writes.
	RefreshWatchers(ctx context.Context, since time.Time) (WatchRefresh, error)
	// BundledIngress reports what's left of the ingress controller the
	// cluster's distribution bundles, which Serendip doesn't use (spec
	// 037): its install records, workload, Service, the load balancer's
	// workload for that Service, and installer pods.
	// A cluster whose distribution bundles none reports nothing.
	BundledIngress(ctx context.Context) (BundledIngress, error)
	// ClaimGatewayDefinitions makes Serendip the gateway definitions'
	// only owner (spec 037): each is marked to be kept when another
	// owner's install is removed, and loses that owner's claim. It
	// returns how many it changed; repeating it changes none. Only the
	// bundled controller's claim is taken over; another owner's is left.
	// The calling plan step is the audit record of its writes.
	ClaimGatewayDefinitions(ctx context.Context) (int, error)
}

// BundledIngress is what's left of the bundled ingress controller.
type BundledIngress struct {
	Present bool
	// Parts are its remaining objects, as "Kind namespace/name", sorted.
	Parts []string
	// Definitions counts the gateway definitions in the cluster, which
	// its removal keeps (the apply approval's preview names the count);
	// 0 when nothing is present or they couldn't be counted.
	Definitions int
}

// WatchRefresh is one RefreshWatchers pass.
type WatchRefresh struct {
	// Restarted are the workloads restarted, in this pass or an earlier
	// one, as "Kind namespace/name", sorted (Unavailable's among them).
	Restarted []string
	// Waiting are those not back yet (pods from before since remain, or
	// fewer ready than wanted), including any not restarted yet.
	Waiting []string
	// Unmanaged are pods from before since that nothing would start
	// again, as "namespace/name", and workloads whose rollout won't
	// replace every pod: named, left running. A Job's pods aren't here.
	Unmanaged []string
	// Unavailable are workloads restarted but not waited for: none of
	// their replicas was available when they were first restarted, as
	// "Kind namespace/name".
	Unavailable []string
	// DNS is the canary's outcome, checked only with nothing Waiting.
	DNS DNSCheck
	// DNSMessage says what the canary found.
	DNSMessage string
}

// DNSCheck is whether a Service made now resolves.
type DNSCheck string

const (
	// DNSNotChecked: something was still Waiting.
	DNSNotChecked DNSCheck = ""
	DNSResolved   DNSCheck = "resolved"
	// DNSNotResolved: the DNS answered, for a name that must exist, but
	// not for the new Service (or wrongly): ask again on a later pass.
	DNSNotResolved DNSCheck = "notResolved"
	// DNSUnreachable: the cluster's DNS couldn't be asked from here (this
	// server isn't on a cluster machine's network). Whether that passes
	// is the caller's to decide.
	DNSUnreachable DNSCheck = "unreachable"
)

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
	// The machine's hardware and system, as it reports them (spec 033's
	// machine page): its CPU, the memory left for pods (allocatable) and
	// in all, its disk for pods' data, and its OS, kernel and architecture.
	// Zero or "" is unknown, never guessed.
	CPUMillicores     int64
	AllocatableMemory int64
	MemoryCapacity    int64
	DiskCapacity      int64
	OS, Kernel, Arch  string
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
	// Replicated: its storage keeps copies on several machines. Otherwise
	// it only ever lives on one machine's disk.
	Replicated bool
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
