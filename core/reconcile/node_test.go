package reconcile_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// fakeNodeCluster is a cluster of machines whose cordon the reconciler
// sets; every other method is unused here.
type fakeNodeCluster struct {
	reconcile.NodeCluster
	machines []reconcile.ClusterNode
	err      error
	sets     []string // name=on, with the caller's audit actor
	// For the plan runner: the managed objects, the pods an eviction
	// pass leaves, and the machines deleted.
	objects   []reconcile.ObjectRef
	objectErr error
	evictLeft []reconcile.PodRef
	evictErr  error
	evictHang bool // an eviction pass lasts as long as it's let
	evicted   []string
	deleted   []string
	// RefreshWatchers: the passes it answers Waiting first, its DNS
	// outcome after (resolved when empty), an error, and the times asked.
	refreshWaits int
	refreshDNS   reconcile.DNSCheck
	refreshErr   error
	refreshSince []time.Time
	// The bundled ingress controller (spec 037): what's left of it, an
	// error, the claims asked, and how many definitions each claim
	// changes (0 once the list runs out).
	bundled      reconcile.BundledIngress
	bundledErr   error
	claimErr     error
	claims       int
	claimChanges []int
}

func (c *fakeNodeCluster) BundledIngress(context.Context) (reconcile.BundledIngress, error) {
	return c.bundled, c.bundledErr
}

func (c *fakeNodeCluster) ClaimGatewayDefinitions(context.Context) (int, error) {
	c.claims++
	if c.claimErr != nil {
		return 0, c.claimErr
	}
	if len(c.claimChanges) == 0 {
		return 0, nil
	}
	n := c.claimChanges[0]
	c.claimChanges = c.claimChanges[1:]
	return n, nil
}

func (c *fakeNodeCluster) RefreshWatchers(_ context.Context, since time.Time) (reconcile.WatchRefresh, error) {
	c.refreshSince = append(c.refreshSince, since)
	out := reconcile.WatchRefresh{Restarted: []string{"Deployment kube-system/dns", "Deployment shop/web"}, Unmanaged: []string{"shop/loose"},
		Unavailable: []string{"Deployment shop/broken"}}
	if c.refreshWaits > 0 {
		c.refreshWaits--
		out.Waiting = []string{"Deployment shop/web (0 of 1 ready, 1 from before)"}
		return out, c.refreshErr
	}
	out.DNS = cmp.Or(c.refreshDNS, reconcile.DNSResolved)
	out.DNSMessage = "the DNS check: " + string(out.DNS)
	return out, c.refreshErr
}

func (c *fakeNodeCluster) ManagedObjects(context.Context) (reconcile.Snapshot, error) {
	return reconcile.Snapshot{Objects: append([]reconcile.ObjectRef(nil), c.objects...)}, c.objectErr
}

func (c *fakeNodeCluster) Evict(ctx context.Context, name string, _ []string) ([]reconcile.PodRef, error) {
	c.evicted = append(c.evicted, name+" by "+audit.ActorFrom(ctx))
	if c.evictHang {
		<-ctx.Done()
		return c.evictLeft, ctx.Err()
	}
	return c.evictLeft, c.evictErr
}

func (c *fakeNodeCluster) DeleteNode(ctx context.Context, name string) error {
	c.deleted = append(c.deleted, name+" by "+audit.ActorFrom(ctx))
	c.machines = slices.DeleteFunc(c.machines, func(m reconcile.ClusterNode) bool { return m.Name == name })
	return nil
}

func (c *fakeNodeCluster) Nodes(context.Context) ([]reconcile.ClusterNode, error) {
	return append([]reconcile.ClusterNode(nil), c.machines...), c.err
}

func (c *fakeNodeCluster) SetSchedulable(ctx context.Context, name string, on bool) error {
	c.sets = append(c.sets, fmt.Sprintf("%s=%t by %s", name, on, audit.ActorFrom(ctx)))
	for i := range c.machines {
		if c.machines[i].Name == name {
			c.machines[i].Unschedulable = !on
			return nil
		}
	}
	return reconcile.ErrNotInCluster
}

type nodeHealthFixture struct {
	t       *testing.T
	db      sqlite.NodeStores
	cluster *fakeNodeCluster
	hb      *reconcile.NodeHeartbeats
	now     time.Time
	started time.Time
	logs    []string
	opsFor  reconcile.NodeOperationsFunc
	r       *reconcile.NodeReconciler
	ctx     context.Context
}

func newNodeHealthFixture(t *testing.T, withCluster bool) *nodeHealthFixture {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "nodes.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	f := &nodeHealthFixture{t: t, db: sqlite.NewNodeStores(db, nil), hb: reconcile.NewNodeHeartbeats(),
		now: start, started: start.Add(-time.Hour),
		cluster: &fakeNodeCluster{machines: []reconcile.ClusterNode{
			{Name: "cp-1", UID: "u1", Ready: true, ControlPlane: true, DatastoreMember: true, Version: "v1.36.4+k3s1", Addresses: []string{"10.0.0.1"}},
			{Name: "w-2", UID: "u2", Ready: true, Version: "v1.36.4+k3s1", Addresses: []string{"10.0.0.2"}},
		}},
		ctx: audit.WithActor(ctx, reconcile.ActorName)}
	opsFor := func(ctx context.Context, id string, phases ...resource.NodeOperationPhase) ([]resource.NodeOperation, error) {
		return sqlite.NodeOperationsFor(ctx, db, id, phases...)
	}
	f.opsFor = opsFor
	var cluster reconcile.NodeCluster
	if withCluster {
		cluster = f.cluster
	}
	f.r = reconcile.NewNodeReconciler(f.db.Nodes, f.db.Operations, opsFor, cluster, f.hb).
		WithClock(func() time.Time { return f.now }, start.Add(-time.Hour)).
		WithLogf(func(format string, args ...any) { f.logs = append(f.logs, fmt.Sprintf(format, args...)) })
	return f
}

// restart makes the reconciler a fresh process started at the current
// time, with an empty heartbeat record.
func (f *nodeHealthFixture) restart() {
	f.hb = reconcile.NewNodeHeartbeats()
	f.started = f.now
	f.r = reconcile.NewNodeReconciler(f.db.Nodes, f.db.Operations, f.opsFor, f.cluster, f.hb).
		WithClock(func() time.Time { return f.now }, f.now).
		WithLogf(func(format string, args ...any) { f.logs = append(f.logs, fmt.Sprintf(format, args...)) })
}

func (f *nodeHealthFixture) node(name string, role resource.NodeRole, addr string, primary bool) resource.Node {
	f.t.Helper()
	n, err := f.db.Nodes.Create(context.Background(), resource.Node{Metadata: resource.Metadata{Name: name},
		Spec:   resource.NodeSpec{Role: role, Address: addr},
		Status: resource.NodeStatus{Phase: resource.NodeJoined, Primary: primary, LastHeartbeat: f.now}})
	if err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *nodeHealthFixture) reconcile(id string) resource.Node {
	f.t.Helper()
	if err := f.r.Reconcile(f.ctx, graph.ResourceRef{Kind: resource.KindNode, ID: id}); err != nil {
		f.t.Fatalf("Reconcile: %v", err)
	}
	return f.get(id)
}

func (f *nodeHealthFixture) get(id string) resource.Node {
	f.t.Helper()
	n, err := f.db.Nodes.Get(context.Background(), id)
	if err != nil {
		f.t.Fatal(err)
	}
	return n
}

func nodeCond(n resource.Node, typ string) *resource.Condition {
	for i := range n.Status.Conditions {
		if n.Status.Conditions[i].Type == typ {
			return &n.Status.Conditions[i]
		}
	}
	return nil
}

func wantCond(t *testing.T, n resource.Node, typ string, status resource.ConditionStatus, reason string) {
	t.Helper()
	c := nodeCond(n, typ)
	if c == nil {
		t.Fatalf("%s: no %s condition; have %+v", n.Metadata.Name, typ, n.Status.Conditions)
	}
	if c.Status != status || c.Reason != reason {
		t.Fatalf("%s: %s = %s/%s (%s), want %s/%s", n.Metadata.Name, typ, c.Status, c.Reason, c.Message, status, reason)
	}
}

func (f *nodeHealthFixture) events(name string) []string {
	var out []string
	for _, l := range f.logs {
		if strings.Contains(l, reconcile.EventNodeUnhealthy) || strings.Contains(l, reconcile.EventNodeRecovered) {
			if strings.Contains(l, "node "+name+" ") {
				out = append(out, l)
			}
		}
	}
	return out
}

func TestNodeReconcilerHealthyAndIdle(t *testing.T) {
	f := newNodeHealthFixture(t, true)
	n := f.node("w", resource.NodeRoleWorker, "10.0.0.2", false)
	got := f.reconcile(n.Metadata.ID)
	wantCond(t, got, resource.NodeConditionHealthy, resource.ConditionTrue, reconcile.ReasonHealthy)
	wantCond(t, got, resource.NodeConditionAgentConnected, resource.ConditionTrue, reconcile.ReasonHeartbeatRecent)
	wantCond(t, got, resource.NodeConditionSchedulable, resource.ConditionTrue, reconcile.ReasonSchedulable)
	if got.Status.ClusterName != "w-2" || got.Status.ClusterUID != "u2" || got.Status.Ready != "True" || got.Status.ClusterVersion != "v1.36.4+k3s1" {
		t.Fatalf("cluster fields: %+v", got.Status)
	}
	if got.Status.Membership != nil {
		t.Fatalf("a worker has no membership: %+v", got.Status.Membership)
	}
	if len(f.events("w")) != 0 || len(f.cluster.sets) != 0 {
		t.Fatalf("a healthy first look: events %v, cordon calls %v", f.events("w"), f.cluster.sets)
	}
	// Nothing changed: no store write.
	f.now = f.now.Add(30 * time.Second)
	again := f.reconcile(n.Metadata.ID)
	if again.Metadata.ResourceVersion != got.Metadata.ResourceVersion {
		t.Fatalf("a pass with nothing changed wrote the Node (%v → %v)", got.Metadata.ResourceVersion, again.Metadata.ResourceVersion)
	}
}

func TestNodeReconcilerControlPlaneMembership(t *testing.T) {
	f := newNodeHealthFixture(t, true)
	n := f.node("cp", resource.NodeRoleControlPlane, "10.0.0.1", true)
	got := f.reconcile(n.Metadata.ID)
	if got.Status.Membership == nil || !got.Status.Membership.Member {
		t.Fatalf("membership from the cluster: %+v", got.Status.Membership)
	}
}

// Criteria 14 and 15 at unit level: unhealthy once the heartbeat is
// over 90 s old, back without anyone acting, one event each way.
func TestNodeReconcilerHeartbeatLossAndRecovery(t *testing.T) {
	f := newNodeHealthFixture(t, true)
	n := f.node("w", resource.NodeRoleWorker, "10.0.0.2", false)
	f.hb.Seen(n.Metadata.ID, f.now)
	f.reconcile(n.Metadata.ID)

	f.now = f.now.Add(reconcile.NodeHeartbeatTimeout)
	wantCond(t, f.reconcile(n.Metadata.ID), resource.NodeConditionHealthy, resource.ConditionTrue, reconcile.ReasonHealthy)

	f.now = f.now.Add(time.Second)
	got := f.reconcile(n.Metadata.ID)
	wantCond(t, got, resource.NodeConditionHealthy, resource.ConditionFalse, reconcile.ReasonHeartbeatMissing)
	wantCond(t, got, resource.NodeConditionAgentConnected, resource.ConditionFalse, reconcile.ReasonHeartbeatMissing)
	if ev := f.events("w"); len(ev) != 1 || !strings.Contains(ev[0], reconcile.EventNodeUnhealthy) {
		t.Fatalf("events: %v", ev)
	}
	// Still down: no second event, no write.
	f.now = f.now.Add(30 * time.Second)
	if again := f.reconcile(n.Metadata.ID); again.Metadata.ResourceVersion != got.Metadata.ResourceVersion {
		t.Fatal("a pass with nothing changed wrote the Node")
	}
	if len(f.events("w")) != 1 {
		t.Fatalf("events: %v", f.events("w"))
	}

	// The agent calls in again: the in-memory time is enough.
	f.hb.Seen(n.Metadata.ID, f.now)
	got = f.reconcile(n.Metadata.ID)
	wantCond(t, got, resource.NodeConditionHealthy, resource.ConditionTrue, reconcile.ReasonHealthy)
	if ev := f.events("w"); len(ev) != 2 || !strings.Contains(ev[1], reconcile.EventNodeRecovered) {
		t.Fatalf("events: %v", ev)
	}
}

func TestNodeReconcilerNotReady(t *testing.T) {
	f := newNodeHealthFixture(t, true)
	n := f.node("w", resource.NodeRoleWorker, "10.0.0.2", false)
	f.reconcile(n.Metadata.ID)

	f.cluster.machines[1].Ready = false
	got := f.reconcile(n.Metadata.ID)
	wantCond(t, got, resource.NodeConditionHealthy, resource.ConditionFalse, reconcile.ReasonNotReady)
	if got.Status.Ready != "False" {
		t.Fatalf("Ready = %q", got.Status.Ready)
	}
	f.cluster.machines[1].Ready = true
	wantCond(t, f.reconcile(n.Metadata.ID), resource.NodeConditionHealthy, resource.ConditionTrue, reconcile.ReasonHealthy)
	if ev := f.events("w"); len(ev) != 2 {
		t.Fatalf("events: %v", ev)
	}

	// Gone from the cluster: unhealthy, its name kept, Ready Unknown.
	f.cluster.machines = f.cluster.machines[:1]
	got = f.reconcile(n.Metadata.ID)
	wantCond(t, got, resource.NodeConditionHealthy, resource.ConditionFalse, reconcile.ReasonNotInCluster)
	if got.Status.ClusterName != "w-2" || got.Status.Ready != "Unknown" {
		t.Fatalf("after leaving the cluster: %+v", got.Status)
	}
}

// T028 F9: a machine not Ready whose agent reports none of the addresses
// the cluster knows it by says its address changed, naming both.
func TestNodeReconcilerAddressChanged(t *testing.T) {
	f := newNodeHealthFixture(t, true)
	n := f.node("w", resource.NodeRoleWorker, "10.0.0.2", false)
	f.hb.Seen(n.Metadata.ID, f.now)
	report := func(addrs ...string) {
		t.Helper()
		cur := f.get(n.Metadata.ID)
		cur.Status.Report = &resource.NodeReport{Addresses: addrs}
		if _, err := f.db.Nodes.Update(context.Background(), cur); err != nil {
			t.Fatal(err)
		}
	}
	report("10.0.0.2/24", "100.64.0.9/32")
	f.reconcile(n.Metadata.ID)

	// Not Ready on its old address: only NotReady.
	f.cluster.machines[1].Ready = false
	wantCond(t, f.reconcile(n.Metadata.ID), resource.NodeConditionHealthy, resource.ConditionFalse, reconcile.ReasonNotReady)

	// DHCP moved it: the agent reports .7 now.
	report("10.0.0.7/24", "100.64.0.9/32")
	got := f.reconcile(n.Metadata.ID)
	wantCond(t, got, resource.NodeConditionHealthy, resource.ConditionFalse, reconcile.ReasonAddressChanged)
	msg := nodeCond(got, resource.NodeConditionHealthy).Message
	if !strings.Contains(msg, "knows it as 10.0.0.2") || !strings.Contains(msg, "reports 10.0.0.7;") {
		t.Fatalf("message: %q", msg)
	}

	// Ready again on the new address (a worker re-registers): healthy.
	f.cluster.machines[1].Ready = true
	f.cluster.machines[1].Addresses = []string{"10.0.0.7"}
	wantCond(t, f.reconcile(n.Metadata.ID), resource.NodeConditionHealthy, resource.ConditionTrue, reconcile.ReasonHealthy)

	// The agent silent: its report may be stale, so no address claim.
	f.cluster.machines[1].Ready = false
	f.cluster.machines[1].Addresses = []string{"10.0.0.2"}
	f.now = f.now.Add(reconcile.NodeHeartbeatTimeout + time.Second)
	wantCond(t, f.reconcile(n.Metadata.ID), resource.NodeConditionHealthy, resource.ConditionFalse, reconcile.ReasonNotReady)
}

// T028 F8: a Removed Node recorded before the fix loses its last health
// on the next pass, once; the pass after writes nothing.
func TestNodeReconcilerRemovedDropsHealth(t *testing.T) {
	f := newNodeHealthFixture(t, true)
	old := f.now.Add(-time.Hour)
	n, err := f.db.Nodes.Create(context.Background(), resource.Node{Metadata: resource.Metadata{Name: "gone"},
		Spec: resource.NodeSpec{Role: resource.NodeRoleWorker, Address: "10.0.0.9"},
		Status: resource.NodeStatus{Phase: resource.NodeRemoved, Recommendation: &resource.NodeRecommendation{Role: resource.NodeRoleWorker},
			Status: resource.Status{Conditions: []resource.Condition{
				{Type: resource.NodeConditionHealthy, Status: resource.ConditionFalse, Reason: reconcile.ReasonNotReady, LastTransitionTime: old},
				{Type: resource.NodeConditionAgentConnected, Status: resource.ConditionFalse, Reason: reconcile.ReasonHeartbeatMissing, LastTransitionTime: old},
				{Type: resource.NodeConditionRemoved, Status: resource.ConditionTrue, Reason: reconcile.ReasonRemoved, LastTransitionTime: old},
			}}}})
	if err != nil {
		t.Fatal(err)
	}
	got := f.reconcile(n.Metadata.ID)
	if len(got.Status.Conditions) != 1 || got.Status.Conditions[0].Type != resource.NodeConditionRemoved || got.Status.Recommendation != nil {
		t.Fatalf("conditions: %+v", got.Status.Conditions)
	}
	if again := f.reconcile(n.Metadata.ID); again.Metadata.ResourceVersion != got.Metadata.ResourceVersion {
		t.Fatal("a second pass over a Removed Node wrote it")
	}
}

// T028 F8: a joined Node drops its join-time recommendation.
func TestNodeReconcilerJoinedDropsRecommendation(t *testing.T) {
	f := newNodeHealthFixture(t, true)
	n := f.node("w", resource.NodeRoleWorker, "10.0.0.2", false)
	n.Status.Recommendation = &resource.NodeRecommendation{Role: resource.NodeRoleWorker, Address: "10.0.0.2"}
	if _, err := f.db.Nodes.Update(context.Background(), n); err != nil {
		t.Fatal(err)
	}
	if got := f.reconcile(n.Metadata.ID); got.Status.Recommendation != nil {
		t.Fatalf("recommendation kept: %+v", got.Status.Recommendation)
	}
}

// RP-178: a fresh process doesn't call an agent disconnected on the
// stored time alone until the grace has passed.
func TestNodeReconcilerRestartGrace(t *testing.T) {
	f := newNodeHealthFixture(t, true)
	n := f.node("w", resource.NodeRoleWorker, "10.0.0.2", false)
	f.reconcile(n.Metadata.ID)
	// The stored time is 4 minutes old (written at most every 5), and
	// serendipd restarts.
	f.now = f.now.Add(4 * time.Minute)
	f.restart()
	got := f.reconcile(n.Metadata.ID)
	wantCond(t, got, resource.NodeConditionHealthy, resource.ConditionTrue, reconcile.ReasonHealthy)
	wantCond(t, got, resource.NodeConditionAgentConnected, resource.ConditionTrue, reconcile.ReasonHeartbeatRecent)
	if len(f.events("w")) != 0 {
		t.Fatalf("a restart raised %v", f.events("w"))
	}
	// The cluster's NotReady still counts at once.
	f.cluster.machines[1].Ready = false
	wantCond(t, f.reconcile(n.Metadata.ID), resource.NodeConditionHealthy, resource.ConditionFalse, reconcile.ReasonNotReady)
	f.cluster.machines[1].Ready = true
	f.reconcile(n.Metadata.ID)

	// The agent calls in during the grace: healthy.
	f.now = f.now.Add(20 * time.Second)
	f.hb.Seen(n.Metadata.ID, f.now)
	wantCond(t, f.reconcile(n.Metadata.ID), resource.NodeConditionHealthy, resource.ConditionTrue, reconcile.ReasonHealthy)

	// A second Node whose agent never calls in is unhealthy once the
	// grace is over.
	m := f.node("cp", resource.NodeRoleControlPlane, "10.0.0.1", false)
	f.now = f.now.Add(-20 * time.Second)
	stale := f.get(m.Metadata.ID)
	stale.Status.LastHeartbeat = f.now.Add(-4 * time.Minute)
	if _, err := f.db.Nodes.Update(context.Background(), stale); err != nil {
		t.Fatal(err)
	}
	if c := nodeCond(f.reconcile(m.Metadata.ID), resource.NodeConditionAgentConnected); c != nil {
		t.Fatalf("inside the grace: %+v", c)
	}
	f.now = f.now.Add(reconcile.NodeStartGrace)
	wantCond(t, f.reconcile(m.Metadata.ID), resource.NodeConditionHealthy, resource.ConditionFalse, reconcile.ReasonHeartbeatMissing)
}

// The cordon follows spec.schedulable, drain and remove, from the
// reconcile path only, under the engine's identity.
func TestNodeReconcilerCordon(t *testing.T) {
	f := newNodeHealthFixture(t, true)
	n := f.node("w", resource.NodeRoleWorker, "10.0.0.2", false)
	f.reconcile(n.Metadata.ID)

	off := false
	n = f.get(n.Metadata.ID)
	n.Spec.Schedulable = &off
	if _, err := f.db.Nodes.Update(context.Background(), n); err != nil {
		t.Fatal(err)
	}
	got := f.reconcile(n.Metadata.ID)
	wantCond(t, got, resource.NodeConditionSchedulable, resource.ConditionFalse, reconcile.ReasonCordoned)
	f.reconcile(n.Metadata.ID)
	if want := []string{"w-2=false by " + reconcile.ActorName}; fmt.Sprint(f.cluster.sets) != fmt.Sprint(want) {
		t.Fatalf("cordon calls %v, want %v", f.cluster.sets, want)
	}

	n = f.get(n.Metadata.ID)
	n.Spec.Schedulable = nil
	n.Spec.Drain = true
	if _, err := f.db.Nodes.Update(context.Background(), n); err != nil {
		t.Fatal(err)
	}
	f.reconcile(n.Metadata.ID)
	if len(f.cluster.sets) != 1 {
		t.Fatalf("a drain uncordoned: %v", f.cluster.sets)
	}
	n = f.get(n.Metadata.ID)
	n.Spec.Drain = false
	if _, err := f.db.Nodes.Update(context.Background(), n); err != nil {
		t.Fatal(err)
	}
	wantCond(t, f.reconcile(n.Metadata.ID), resource.NodeConditionSchedulable, resource.ConditionTrue, reconcile.ReasonSchedulable)
	if len(f.cluster.sets) != 2 || !strings.HasPrefix(f.cluster.sets[1], "w-2=true") {
		t.Fatalf("uncordon calls %v", f.cluster.sets)
	}
}

func TestNodeReconcilerNoCluster(t *testing.T) {
	f := newNodeHealthFixture(t, false)
	n := f.node("w", resource.NodeRoleWorker, "10.0.0.2", false)
	got := f.reconcile(n.Metadata.ID)
	wantCond(t, got, resource.NodeConditionHealthy, resource.ConditionUnknown, reconcile.ReasonProviderNotReady)
	wantCond(t, got, resource.NodeConditionAgentConnected, resource.ConditionTrue, reconcile.ReasonHeartbeatRecent)
}

func TestNodeReconcilerSkipsFinishedAndOldNodes(t *testing.T) {
	f := newNodeHealthFixture(t, true)
	for _, phase := range []resource.NodePhase{"", resource.NodeRejected, resource.NodeRemoved} {
		n, err := f.db.Nodes.Create(context.Background(), resource.Node{Metadata: resource.Metadata{Name: "n" + string(phase)},
			Status: resource.NodeStatus{Phase: phase}})
		if err != nil {
			t.Fatal(err)
		}
		if got := f.reconcile(n.Metadata.ID); got.Metadata.ResourceVersion != n.Metadata.ResourceVersion {
			t.Fatalf("phase %q: written", phase)
		}
	}
}

func (f *nodeHealthFixture) operation(node resource.Node, typ resource.NodeOperationType, st resource.NodeOperationStatus) resource.NodeOperation {
	f.t.Helper()
	op, err := f.db.Operations.Create(context.Background(), resource.NodeOperation{
		Metadata: resource.Metadata{Name: string(typ), OwnerRefs: []resource.OwnerRef{{Kind: resource.KindNode, ID: node.Metadata.ID}}},
		Spec:     resource.NodeOperationSpec{Type: typ, ApprovalID: "appr-1"},
		Status:   st})
	if err != nil {
		f.t.Fatal(err)
	}
	return op
}

func (f *nodeHealthFixture) op(id string) resource.NodeOperation {
	f.t.Helper()
	op, err := f.db.Operations.Get(context.Background(), id)
	if err != nil {
		f.t.Fatal(err)
	}
	return op
}

// M1 go-review finding 8: a Claimed operation whose agent stopped
// reporting fails after ClaimedOperationTimeout, with the reason.
func TestNodeReconcilerClaimedOperationTimeout(t *testing.T) {
	f := newNodeHealthFixture(t, true)
	n := f.node("w", resource.NodeRoleWorker, "10.0.0.2", false)
	claimed := f.now
	stuck := f.operation(n, resource.OpAdopt, resource.NodeOperationStatus{Phase: resource.OpClaimed, ClaimedAt: claimed})
	pending := f.operation(n, resource.OpLeave, resource.NodeOperationStatus{Phase: resource.OpPending})

	// The agent keeps calling in: the operation runs on, however long.
	f.now = claimed.Add(2 * reconcile.ClaimedOperationTimeout)
	f.hb.Seen(n.Metadata.ID, f.now)
	f.reconcile(n.Metadata.ID)
	if op := f.op(stuck.Metadata.ID); op.Status.Phase != resource.OpClaimed {
		t.Fatalf("a reporting agent's operation: %s", op.Status.Phase)
	}

	// Then it stops: progress keeps it alive for a while...
	progressAt := f.now.Add(5 * time.Minute)
	op := f.op(stuck.Metadata.ID)
	op.Status.Progress = []resource.OperationProgress{{At: progressAt, Message: "working"}}
	if _, err := f.db.Operations.Update(context.Background(), op); err != nil {
		t.Fatal(err)
	}
	f.now = progressAt.Add(reconcile.ClaimedOperationTimeout)
	f.reconcile(n.Metadata.ID)
	if op := f.op(stuck.Metadata.ID); op.Status.Phase != resource.OpClaimed {
		t.Fatalf("at the timeout: %s", op.Status.Phase)
	}
	// ...until the timeout passes with nothing heard.
	f.now = f.now.Add(time.Second)
	f.reconcile(n.Metadata.ID)
	got := f.op(stuck.Metadata.ID)
	if got.Status.Phase != resource.OpFailed || !got.Status.FinishedAt.Equal(f.now) ||
		!strings.Contains(got.Status.Error, "stopped reporting") || !strings.Contains(got.Status.Error, "10m0s") {
		t.Fatalf("timed out: %+v", got.Status)
	}
	if p := f.op(pending.Metadata.ID); p.Status.Phase != resource.OpPending {
		t.Fatalf("a Pending operation was touched: %s", p.Status.Phase)
	}
}

func TestNodeReconcilerClaimedOperationAfterRestart(t *testing.T) {
	f := newNodeHealthFixture(t, true)
	n := f.node("w", resource.NodeRoleWorker, "10.0.0.2", false)
	stuck := f.operation(n, resource.OpAdopt, resource.NodeOperationStatus{Phase: resource.OpClaimed, ClaimedAt: f.now})
	// serendipd was down for an hour; on restart the clock counts from
	// its own start.
	f.now = f.now.Add(time.Hour)
	f.restart()
	f.reconcile(n.Metadata.ID)
	if op := f.op(stuck.Metadata.ID); op.Status.Phase != resource.OpClaimed {
		t.Fatalf("failed at once after a restart: %+v", op.Status)
	}
	f.now = f.now.Add(reconcile.ClaimedOperationTimeout + time.Second)
	f.reconcile(n.Metadata.ID)
	if op := f.op(stuck.Metadata.ID); op.Status.Phase != resource.OpFailed {
		t.Fatalf("after the timeout: %s", op.Status.Phase)
	}
}

func TestNodeReconcilerSettingsDrift(t *testing.T) {
	f := newNodeHealthFixture(t, true)
	f.cluster.machines = append(f.cluster.machines,
		reconcile.ClusterNode{Name: "cp-3", UID: "u3", Ready: true, ControlPlane: true, DatastoreMember: true, Version: "v1.36.4+k3s1", Addresses: []string{"10.0.0.3"}})
	primary := f.node("cp", resource.NodeRoleControlPlane, "10.0.0.1", true)
	worker := f.node("w", resource.NodeRoleWorker, "10.0.0.2", false)
	member := f.node("cp3", resource.NodeRoleControlPlane, "10.0.0.3", false)

	// No primary version yet: unknown.
	wantCond(t, f.reconcile(worker.Metadata.ID), resource.NodeConditionSettingsDrift, resource.ConditionUnknown, reconcile.ReasonNoReference)
	wantCond(t, f.reconcile(primary.Metadata.ID), resource.NodeConditionSettingsDrift, resource.ConditionFalse, reconcile.ReasonSettingsSource)
	wantCond(t, f.reconcile(worker.Metadata.ID), resource.NodeConditionSettingsDrift, resource.ConditionFalse, reconcile.ReasonSettingsMatch)

	f.operation(primary, resource.OpAdopt, resource.NodeOperationStatus{Phase: resource.OpSucceeded,
		Result: map[string]string{"settings": "cluster-cidr=10.42.0.0/16 secrets-encryption=true"}})
	f.operation(member, resource.OpAdopt, resource.NodeOperationStatus{Phase: resource.OpSucceeded,
		Result: map[string]string{"settings": "cluster-cidr=10.42.0.0/16 secrets-encryption=false flannel-backend=none"}})
	got := f.reconcile(member.Metadata.ID)
	wantCond(t, got, resource.NodeConditionSettingsDrift, resource.ConditionTrue, reconcile.ReasonSettingsDiffer)
	if msg := nodeCond(got, resource.NodeConditionSettingsDrift).Message; !strings.Contains(msg, "flannel-backend, secrets-encryption") {
		t.Fatalf("drift message: %q", msg)
	}

	// A worker on another version drifts; settings aren't compared.
	f.cluster.machines[1].Version = "v1.35.0+k3s1"
	got = f.reconcile(worker.Metadata.ID)
	wantCond(t, got, resource.NodeConditionSettingsDrift, resource.ConditionTrue, reconcile.ReasonSettingsDiffer)
	if msg := nodeCond(got, resource.NodeConditionSettingsDrift).Message; !strings.Contains(msg, "v1.35.0+k3s1") {
		t.Fatalf("drift message: %q", msg)
	}
}

// racingNodes makes the first Update lose to a heartbeat written just
// before it, as the agent channel would.
type racingNodes struct {
	store.Store[resource.NodeSpec, resource.NodeStatus]
	race func()
}

func (s *racingNodes) Update(ctx context.Context, n resource.Node) (resource.Node, error) {
	if race := s.race; race != nil {
		s.race = nil
		race()
	}
	return s.Store.Update(ctx, n)
}

// go-review finding 1: a write that loses to a heartbeat re-reads the
// Node, keeps what the heartbeat wrote, and cordons once.
func TestNodeReconcilerWriteConflict(t *testing.T) {
	f := newNodeHealthFixture(t, true)
	n := f.node("cp", resource.NodeRoleControlPlane, "10.0.0.1", false)
	off := false
	n.Spec.Schedulable = &off
	if _, err := f.db.Nodes.Update(context.Background(), n); err != nil {
		t.Fatal(err)
	}
	nodes := &racingNodes{Store: f.db.Nodes, race: func() {
		hb := f.get(n.Metadata.ID)
		hb.Status.Membership = &resource.NodeMembership{ActivePeers: 3, HasLeader: true}
		if _, err := f.db.Nodes.Update(context.Background(), hb); err != nil {
			t.Fatal(err)
		}
	}}
	f.r = reconcile.NewNodeReconciler(nodes, f.db.Operations, f.opsFor, f.cluster, f.hb).
		WithClock(func() time.Time { return f.now }, f.started).WithLogf(func(string, ...any) {})
	got := f.reconcile(n.Metadata.ID)
	if m := got.Status.Membership; m == nil || !m.Member || m.ActivePeers != 3 || !m.HasLeader {
		t.Fatalf("membership after the race: %+v", m)
	}
	wantCond(t, got, resource.NodeConditionSchedulable, resource.ConditionFalse, reconcile.ReasonCordoned)
	if len(f.cluster.sets) != 1 {
		t.Fatalf("cordon calls %v, want one", f.cluster.sets)
	}
}

func TestNodeReconcilerClusterUnreadable(t *testing.T) {
	f := newNodeHealthFixture(t, true)
	n := f.node("w", resource.NodeRoleWorker, "10.0.0.2", false)
	f.reconcile(n.Metadata.ID)

	f.cluster.err = reconcile.ErrProviderNotReady
	var requeue reconcile.RequeueAfter
	if err := f.r.Reconcile(f.ctx, graph.ResourceRef{Kind: resource.KindNode, ID: n.Metadata.ID}); !errors.As(err, &requeue) {
		t.Fatalf("not ready: %v, want a requeue", err)
	}
	wantCond(t, f.get(n.Metadata.ID), resource.NodeConditionHealthy, resource.ConditionUnknown, reconcile.ReasonProviderNotReady)

	// Unhealthy, then unreadable, then healthy: still one event each way.
	f.cluster.err = nil
	f.cluster.machines[1].Ready = false
	f.reconcile(n.Metadata.ID)
	f.cluster.err = errors.New("connection refused")
	if err := f.r.Reconcile(f.ctx, graph.ResourceRef{Kind: resource.KindNode, ID: n.Metadata.ID}); err == nil {
		t.Fatal("an unreadable cluster: no error")
	}
	wantCond(t, f.get(n.Metadata.ID), resource.NodeConditionHealthy, resource.ConditionFalse, reconcile.ReasonNotReady)
	f.cluster.err = nil
	f.cluster.machines[1].Ready = true
	f.reconcile(n.Metadata.ID)
	ev := f.events("w")
	if len(ev) != 2 || !strings.Contains(ev[0], reconcile.EventNodeUnhealthy) || !strings.Contains(ev[1], reconcile.EventNodeRecovered) {
		t.Fatalf("events: %v", ev)
	}
}

type failingCordon struct{ *fakeNodeCluster }

func (failingCordon) SetSchedulable(context.Context, string, bool) error {
	return errors.New("forbidden")
}

func TestNodeReconcilerCordonFailure(t *testing.T) {
	f := newNodeHealthFixture(t, true)
	n := f.node("w", resource.NodeRoleWorker, "10.0.0.2", false)
	n.Spec.Drain = true
	if _, err := f.db.Nodes.Update(context.Background(), n); err != nil {
		t.Fatal(err)
	}
	f.r = reconcile.NewNodeReconciler(f.db.Nodes, f.db.Operations, f.opsFor, failingCordon{f.cluster}, f.hb).
		WithClock(func() time.Time { return f.now }, f.started).WithLogf(func(string, ...any) {})
	if err := f.r.Reconcile(f.ctx, graph.ResourceRef{Kind: resource.KindNode, ID: n.Metadata.ID}); err == nil || !strings.Contains(err.Error(), "forbidden") {
		t.Fatalf("cordon failure: %v", err)
	}
	got := f.get(n.Metadata.ID)
	// The rest of what was seen is still written; the cordon isn't claimed.
	wantCond(t, got, resource.NodeConditionHealthy, resource.ConditionTrue, reconcile.ReasonHealthy)
	if c := nodeCond(got, resource.NodeConditionSchedulable); c != nil {
		t.Fatalf("Schedulable after a failed cordon: %+v", c)
	}
}

func TestNodeReconcilerMachineMatching(t *testing.T) {
	f := newNodeHealthFixture(t, true)
	// Two machines with one address: neither is guessed.
	f.cluster.machines[0].Addresses = []string{"10.0.0.2"}
	n := f.node("w", resource.NodeRoleWorker, "10.0.0.2", false)
	got := f.reconcile(n.Metadata.ID)
	if got.Status.ClusterName != "" {
		t.Fatalf("matched %q on a shared address", got.Status.ClusterName)
	}
	wantCond(t, got, resource.NodeConditionHealthy, resource.ConditionFalse, reconcile.ReasonNotInCluster)
	wantCond(t, got, resource.NodeConditionSchedulable, resource.ConditionUnknown, reconcile.ReasonNotInCluster)

	// A member that left the cluster is no longer a member; its agent's
	// own view is kept.
	cp := f.node("cp", resource.NodeRoleControlPlane, "", false)
	cp.Status.ClusterName = "cp-1"
	cp.Status.Membership = &resource.NodeMembership{Member: true, ActivePeers: 3}
	if _, err := f.db.Nodes.Update(context.Background(), cp); err != nil {
		t.Fatal(err)
	}
	f.cluster.machines = f.cluster.machines[1:]
	got = f.reconcile(cp.Metadata.ID)
	if m := got.Status.Membership; m == nil || m.Member || m.ActivePeers != 3 {
		t.Fatalf("membership after leaving: %+v", m)
	}

	// A failed join that never reached the cluster isn't judged.
	failed, err := f.db.Nodes.Create(context.Background(), resource.Node{Metadata: resource.Metadata{Name: "f"},
		Status: resource.NodeStatus{Phase: resource.NodeFailed, LastHeartbeat: f.now}})
	if err != nil {
		t.Fatal(err)
	}
	if got := f.reconcile(failed.Metadata.ID); nodeCond(got, resource.NodeConditionHealthy) != nil {
		t.Fatalf("a failed join judged: %+v", got.Status.Conditions)
	}
}

// go-review finding 3: an operation stuck while its agent still calls in
// fails after ClaimedOperationLimit without progress.
func TestNodeReconcilerHungOperation(t *testing.T) {
	f := newNodeHealthFixture(t, true)
	n := f.node("w", resource.NodeRoleWorker, "10.0.0.2", false)
	claimed := f.now
	hung := f.operation(n, resource.OpJoinWorker, resource.NodeOperationStatus{Phase: resource.OpClaimed, ClaimedAt: claimed})
	f.now = claimed.Add(reconcile.ClaimedOperationLimit)
	f.hb.Seen(n.Metadata.ID, f.now)
	f.reconcile(n.Metadata.ID)
	if op := f.op(hung.Metadata.ID); op.Status.Phase != resource.OpClaimed {
		t.Fatalf("at the limit: %s", op.Status.Phase)
	}
	f.now = f.now.Add(time.Second)
	f.hb.Seen(n.Metadata.ID, f.now)
	f.reconcile(n.Metadata.ID)
	op := f.op(hung.Metadata.ID)
	if op.Status.Phase != resource.OpFailed || !strings.Contains(op.Status.Error, "no progress") || !strings.Contains(op.Status.Error, "1h0m0s") {
		t.Fatalf("hung: %+v", op.Status)
	}
}
