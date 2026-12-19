package reconcile_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// nodeVerbFixture is a Node store, a plan store and an approval store
// on one database, and a reconciler that executes the node verbs.
type nodeVerbFixture struct {
	t         *testing.T
	ns        sqlite.NodeStores
	approvals *sqlite.Store[resource.ApprovalSpec, resource.ApprovalStatus]
	now       time.Time
	volumes   []string // the bound local volumes LocalVolumes reports
	volErr    error
	r         *reconcile.ApprovalReconciler
}

func newNodeVerbFixture(t *testing.T, withVerbs bool) *nodeVerbFixture {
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
	f := &nodeVerbFixture{t: t, ns: sqlite.NewNodeStores(db, nil), now: time.Now().UTC()}
	f.approvals = sqlite.NewStore[resource.ApprovalSpec, resource.ApprovalStatus](db, resource.KindApproval)
	exists := func(ctx context.Context, kind resource.Kind, id string) (bool, error) {
		return sqlite.ResourceExists(ctx, db, kind, id)
	}
	del := func(context.Context, resource.Kind, string, bool) error {
		t.Error("a node verb called the delete")
		return nil
	}
	f.r = reconcile.NewApprovalReconciler(f.approvals, del, nil, exists, func() time.Time { return f.now })
	if withVerbs {
		f.r.WithNodeVerbs(reconcile.NodeVerbs{
			Atomic: sqlite.NewDB(db), Approvals: f.approvals, Nodes: f.ns.Nodes, Plans: f.ns.Plans,
			LocalVolumes: func(context.Context, string) ([]reconcile.VolumeRef, error) {
				return volumeRefs(f.volumes...), f.volErr
			},
		})
	}
	return f
}

func (f *nodeVerbFixture) node(name string, phase resource.NodePhase, primary bool) resource.Node {
	f.t.Helper()
	n, err := f.ns.Nodes.Create(context.Background(), resource.Node{Metadata: resource.Metadata{Name: name},
		Status: resource.NodeStatus{Phase: phase, Primary: primary, MemoryBytes: 8 << 30, Report: &resource.NodeReport{Hostname: name},
			Compatibility: []resource.CompatibilityFinding{{Code: "os", OK: true, Message: "operating system: linux"}}, Recommendation: &resource.NodeRecommendation{Role: resource.NodeRoleWorker}}})
	if err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *nodeVerbFixture) plan(phase resource.PlanPhase) resource.TopologyPlan {
	f.t.Helper()
	p, err := f.ns.Plans.Create(context.Background(), resource.TopologyPlan{Metadata: resource.Metadata{Name: "ha"},
		Spec: resource.TopologyPlanSpec{Goal: resource.PlanGoalHA, InventoryVersion: "v1", Steps: []resource.PlanStep{
			{N: 1, Action: resource.PlanSnapshotObjects, Why: "compare later", Check: "counted"},
			{N: 2, Action: resource.PlanFinalCheck, Why: "end", Check: "all Ready"},
		}},
		Status: resource.TopologyPlanStatus{Phase: phase}})
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

// approval stores an approval for act in phase, asked by an agent and
// decided by a person (or still pending, expiring at expires).
func (f *nodeVerbFixture) approval(act resource.ApprovalAction, phase resource.ApprovalPhase, targetVersion int64, expires time.Time) resource.Approval {
	f.t.Helper()
	st := resource.ApprovalStatus{
		Phase: phase, ExpiresAt: expires, TargetVersion: targetVersion,
		RequestedBy: resource.ApprovalActor{Actor: "node:n1", Principal: &resource.PrincipalRef{Type: resource.PrincipalNode, ID: "n1"}},
		BlastRadius: []resource.ApprovalRef{{Kind: act.Target.Kind, ID: act.Target.ID}},
	}
	if phase != resource.ApprovalPending {
		st.Decision = &resource.ApprovalDecision{By: &resource.ApprovalActor{Actor: "person:bob", Principal: &resource.PrincipalRef{Type: resource.PrincipalPerson, ID: "bob"}}}
	}
	a, err := f.approvals.Create(context.Background(), resource.Approval{Metadata: resource.Metadata{Name: string(act.Verb)},
		Spec: resource.ApprovalSpec{Action: act, Reason: "grow"}, Status: st})
	if err != nil {
		f.t.Fatal(err)
	}
	return a
}

func (f *nodeVerbFixture) reconcile(a resource.Approval) error {
	return f.r.Reconcile(context.Background(), graph.ResourceRef{Kind: resource.KindApproval, ID: a.Metadata.ID})
}

func (f *nodeVerbFixture) getApproval(a resource.Approval) resource.Approval {
	f.t.Helper()
	got, err := f.approvals.Get(context.Background(), a.Metadata.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return got
}

func (f *nodeVerbFixture) getNode(n resource.Node) resource.Node {
	f.t.Helper()
	got, err := f.ns.Nodes.Get(context.Background(), n.Metadata.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return got
}

func (f *nodeVerbFixture) setNode(n resource.Node, change func(*resource.Node)) {
	f.t.Helper()
	n = f.getNode(n)
	change(&n)
	if _, err := f.ns.Nodes.Update(context.Background(), n); err != nil {
		f.t.Fatal(err)
	}
}

func nodeScope(n resource.Node) resource.Scope {
	return resource.Scope{Kind: resource.KindNode, ID: n.Metadata.ID}
}

// executed checks a's execution: Executed, with the message, and only
// the desired state written to the Node.
func (f *nodeVerbFixture) mustExecute(a resource.Approval) resource.Approval {
	f.t.Helper()
	if err := f.reconcile(a); err != nil {
		f.t.Fatalf("execute %s: %v", a.Spec.Action.Verb, err)
	}
	got := f.getApproval(a)
	c := condition(got, resource.ApprovalConditionExecuted)
	if got.Status.Phase != resource.ApprovalExecuted || c.Reason != reconcile.ReasonDesiredStateWritten || got.Status.ExecutedAt.IsZero() {
		f.t.Fatalf("%s: phase %q, Executed %+v; want Executed/DesiredStateWritten", a.Spec.Action.Verb, got.Status.Phase, c)
	}
	return got
}

// The node and status fields an executor must never touch: only the
// spec, and a join's phase, are desired state.
func sameObserved(t *testing.T, before, after resource.Node) {
	t.Helper()
	if after.Status.Primary != before.Status.Primary || after.Status.MemoryBytes != before.Status.MemoryBytes ||
		after.Status.Report == nil || after.Status.Report.Hostname != before.Status.Report.Hostname || len(after.Status.Conditions) != len(before.Status.Conditions) {
		t.Errorf("an executor changed the Node's observed status: %+v", after.Status)
	}
}

func (f *nodeVerbFixture) mustNotWrite(a resource.Approval, wantErr error) {
	f.t.Helper()
	before := f.getApproval(a)
	err := f.reconcile(a)
	if wantErr == nil && err != nil {
		f.t.Fatalf("re-run: %v", err)
	}
	if wantErr != nil {
		var rq reconcile.RequeueAfter
		if !errors.As(err, &rq) {
			f.t.Fatalf("re-run: %v, want a requeue", err)
		}
	}
	if got := f.getApproval(a); got.Metadata.ResourceVersion != before.Metadata.ResourceVersion {
		f.t.Error("a re-run with nothing changed wrote the approval")
	}
}

func TestNodeVerbs_JoinWritesRoleAndAddressThenVerifies(t *testing.T) {
	f := newNodeVerbFixture(t, true)
	n := f.node("poc-2", resource.NodeRequested, false)
	a := f.approval(resource.ApprovalAction{Verb: resource.ApprovalVerbJoin, Target: nodeScope(n), Role: resource.NodeRoleWorker, Address: "10.10.0.4"},
		resource.ApprovalApproved, n.Metadata.ResourceVersion, time.Time{})

	got := f.mustExecute(a)
	if msg := condition(got, resource.ApprovalConditionExecuted).Message; !strings.Contains(msg, "poc-2 joins as a worker on 10.10.0.4") {
		t.Errorf("Executed message %q", msg)
	}
	after := f.getNode(n)
	if after.Spec.Role != resource.NodeRoleWorker || after.Spec.Address != "10.10.0.4" || after.Status.Phase != resource.NodeJoining {
		t.Errorf("node spec %+v phase %q; want worker on 10.10.0.4, Joining", after.Spec, after.Status.Phase)
	}
	sameObserved(t, n, after)

	// Executed: Verified waits for the Node, checked again in 30 s.
	err := f.reconcile(got)
	var rq reconcile.RequeueAfter
	if !errors.As(err, &rq) || rq.Delay != 30*time.Second {
		t.Fatalf("waiting: %v, want RequeueAfter 30s", err)
	}
	got = f.getApproval(a)
	if c := condition(got, resource.ApprovalConditionVerified); c.Status != resource.ConditionFalse || c.Reason != reconcile.ReasonWaiting || got.Status.Settled {
		t.Errorf("Verified %+v settled %v; want False/Waiting, unsettled", c, got.Status.Settled)
	}
	f.mustNotWrite(got, reconcile.RequeueAfter{})
	nodeVersion := f.getNode(n).Metadata.ResourceVersion

	f.setNode(n, func(n *resource.Node) { n.Status.Phase = resource.NodeJoined })
	if err := f.reconcile(got); err != nil {
		t.Fatal(err)
	}
	got = f.getApproval(a)
	if c := condition(got, resource.ApprovalConditionVerified); c.Status != resource.ConditionTrue || !got.Status.Settled {
		t.Errorf("Verified %+v settled %v; want True, settled", c, got.Status.Settled)
	}
	f.mustNotWrite(got, nil)
	if v := f.getNode(n).Metadata.ResourceVersion; v != nodeVersion+1 {
		t.Errorf("node version %d, want %d: verifying wrote the Node", v, nodeVersion+1)
	}
}

// A Node's version moves with each heartbeat: a join reviewed at an
// older version still executes while the Node waits to join, and fails
// once it doesn't.
func TestNodeVerbs_JoinChecksThePhaseNotTheVersion(t *testing.T) {
	f := newNodeVerbFixture(t, true)
	n := f.node("poc-2", resource.NodeRequested, false)
	act := resource.ApprovalAction{Verb: resource.ApprovalVerbJoin, Target: nodeScope(n), Role: resource.NodeRoleWorker, Address: "10.10.0.4"}
	a := f.approval(act, resource.ApprovalApproved, n.Metadata.ResourceVersion, time.Time{})
	f.setNode(n, func(n *resource.Node) { n.Status.LastHeartbeat = f.now })
	f.mustExecute(a)

	m := f.node("poc-3", resource.NodeRejected, false)
	act.Target = nodeScope(m)
	b := f.approval(act, resource.ApprovalApproved, m.Metadata.ResourceVersion, time.Time{})
	if err := f.reconcile(b); err != nil {
		t.Fatal(err)
	}
	got := f.getApproval(b)
	if c := condition(got, resource.ApprovalConditionExecuted); got.Status.Phase != resource.ApprovalFailed || c.Reason != reconcile.ReasonStaleTarget || !strings.Contains(c.Message, "rejected") {
		t.Errorf("phase %q, Executed %+v; want Failed/StaleTarget", got.Status.Phase, c)
	}
	if after := f.getNode(m); after.Metadata.ResourceVersion != m.Metadata.ResourceVersion {
		t.Error("a failed join wrote the Node")
	}
}

func TestNodeVerbs_DrainSetsDrainThenVerifiesOnDrained(t *testing.T) {
	f := newNodeVerbFixture(t, true)
	n := f.node("poc-2", resource.NodeJoined, false)
	a := f.approval(resource.ApprovalAction{Verb: resource.ApprovalVerbDrain, Target: nodeScope(n)}, resource.ApprovalApproved, n.Metadata.ResourceVersion, time.Time{})
	got := f.mustExecute(a)
	after := f.getNode(n)
	if !after.Spec.Drain || after.Spec.Remove || after.Status.Phase != resource.NodeJoined {
		t.Errorf("spec %+v phase %q; want only Drain set, phase unchanged", after.Spec, after.Status.Phase)
	}
	sameObserved(t, n, after)

	// A Drained left from an earlier drain doesn't verify this one.
	f.setNode(n, func(n *resource.Node) {
		n.Status.Conditions = []resource.Condition{{Type: resource.NodeConditionDrained, Status: resource.ConditionTrue, Reason: "Evicted",
			LastTransitionTime: f.now.Add(-time.Hour)}}
	})
	var rq reconcile.RequeueAfter
	if err := f.reconcile(got); !errors.As(err, &rq) {
		t.Fatalf("an old Drained: %v, want still waiting", err)
	}
	got = f.getApproval(a)
	f.setNode(n, func(n *resource.Node) {
		n.Status.Conditions = []resource.Condition{{Type: resource.NodeConditionDrained, Status: resource.ConditionTrue, Reason: "Evicted",
			LastTransitionTime: f.now}}
	})
	if err := f.reconcile(got); err != nil {
		t.Fatal(err)
	}
	if got = f.getApproval(a); condition(got, resource.ApprovalConditionVerified).Status != resource.ConditionTrue || !got.Status.Settled {
		t.Errorf("Verified %+v; want True once Drained", condition(got, resource.ApprovalConditionVerified))
	}
}

// Criterion 20 at unit level: the primary, and a Node with a local volume
// nobody acknowledged, are refused; acknowledging every volume lets the
// remove through. The same check answers the API's request (409).
func TestNodeVerbs_RemoveRefusals(t *testing.T) {
	f := newNodeVerbFixture(t, true)
	primary := f.node("l480", resource.NodeJoined, true)
	worker := f.node("poc-2", resource.NodeJoined, false)
	f.volumes = []string{"pg-data", "cache"}

	refused := func(n resource.Node, ack []string, want string) {
		t.Helper()
		a := f.approval(resource.ApprovalAction{Verb: resource.ApprovalVerbRemove, Target: nodeScope(n), AcknowledgeVolumes: ack},
			resource.ApprovalApproved, n.Metadata.ResourceVersion, time.Time{})
		if err := f.reconcile(a); err != nil {
			t.Fatal(err)
		}
		got := f.getApproval(a)
		c := condition(got, resource.ApprovalConditionExecuted)
		if got.Status.Phase != resource.ApprovalFailed || c.Reason != reconcile.ReasonRefused || !strings.Contains(c.Message, want) {
			t.Errorf("phase %q, Executed %+v; want Failed/Refused with %q", got.Status.Phase, c, want)
		}
		if f.getNode(n).Spec.Remove {
			t.Error("a refused remove set spec.remove")
		}
	}
	refused(primary, []string{"pg-data", "cache"}, "the primary")
	refused(worker, []string{"pg-data"}, "(cache)")
	refused(worker, nil, "(cache, pg-data)")

	a := f.approval(resource.ApprovalAction{Verb: resource.ApprovalVerbRemove, Target: nodeScope(worker), AcknowledgeVolumes: []string{"cache", "pg-data"}},
		resource.ApprovalApproved, worker.Metadata.ResourceVersion, time.Time{})
	got := f.mustExecute(a)
	after := f.getNode(worker)
	if !after.Spec.Remove || after.Status.Phase != resource.NodeJoined {
		t.Errorf("spec %+v phase %q; want Remove set, phase unchanged", after.Spec, after.Status.Phase)
	}
	sameObserved(t, worker, after)
	f.setNode(worker, func(n *resource.Node) { n.Status.Phase = resource.NodeRemoved })
	if err := f.reconcile(got); err != nil {
		t.Fatal(err)
	}
	if c := condition(f.getApproval(a), resource.ApprovalConditionVerified); c.Status != resource.ConditionTrue {
		t.Errorf("Verified %+v; want True once Removed", c)
	}
}

func TestNodeVerbs_RemoveVolumeReadErrorIsRetried(t *testing.T) {
	f := newNodeVerbFixture(t, true)
	n := f.node("poc-2", resource.NodeJoined, false)
	f.volErr = errors.New("cluster unreachable")
	a := f.approval(resource.ApprovalAction{Verb: resource.ApprovalVerbRemove, Target: nodeScope(n)}, resource.ApprovalApproved, n.Metadata.ResourceVersion, time.Time{})
	if err := f.reconcile(a); err == nil || !strings.Contains(err.Error(), "cluster unreachable") {
		t.Fatalf("reconcile = %v, want the read error for a retry", err)
	}
	if got := f.getApproval(a); got.Status.Phase != resource.ApprovalApproved || f.getNode(n).Spec.Remove {
		t.Errorf("phase %q; want still Approved and the Node untouched", got.Status.Phase)
	}
	f.volErr = nil
	f.mustExecute(a)
}

func TestCheckRemove(t *testing.T) {
	ctx := context.Background()
	n := resource.Node{Metadata: resource.Metadata{ID: "n", Name: "poc-2"}}
	none := func(context.Context, string) ([]reconcile.VolumeRef, error) { return nil, nil }
	if err := reconcile.CheckRemove(ctx, n, nil, none); err != nil {
		t.Errorf("a worker with no local volumes: %v", err)
	}
	if err := reconcile.CheckRemove(ctx, n, nil, nil); !errors.Is(err, reconcile.ErrRemoveRefused) {
		t.Errorf("no volume reader: %v, want refused (fail closed)", err)
	}
	n.Status.Primary = true
	if err := reconcile.CheckRemove(ctx, n, nil, none); !errors.Is(err, reconcile.ErrRemoveRefused) {
		t.Errorf("the primary: %v, want refused", err)
	}
}

func TestNodeVerbs_ApplyApprovesThePlan(t *testing.T) {
	f := newNodeVerbFixture(t, true)
	p := f.plan(resource.PlanProposed)
	target := resource.Scope{Kind: resource.KindTopologyPlan, ID: p.Metadata.ID}
	a := f.approval(resource.ApprovalAction{Verb: resource.ApprovalVerbApply, Target: target}, resource.ApprovalApproved, p.Metadata.ResourceVersion, time.Time{})
	got := f.mustExecute(a)
	after, err := f.ns.Plans.Get(context.Background(), p.Metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status.Phase != resource.PlanApproved || after.Status.Current != 0 || len(after.Status.Steps) != 0 {
		t.Errorf("plan status %+v; want Approved and nothing run", after.Status)
	}

	after.Status.Phase, after.Status.Current = resource.PlanRunning, 3
	after, _ = f.ns.Plans.Update(context.Background(), after)
	after.Status.Phase = resource.PlanFailed
	if _, err := f.ns.Plans.Update(context.Background(), after); err != nil {
		t.Fatal(err)
	}
	if err := f.reconcile(got); err != nil {
		t.Fatal(err)
	}
	got = f.getApproval(a)
	if c := condition(got, resource.ApprovalConditionVerified); c.Status != resource.ConditionFalse || c.Reason != reconcile.ReasonNotReached || !got.Status.Settled || !strings.Contains(c.Message, "step 3") {
		t.Errorf("Verified %+v settled %v; want False/NotReached at step 3, settled", c, got.Status.Settled)
	}
}

func TestNodeVerbs_ApplyRefusesAChangedOrSupersededPlan(t *testing.T) {
	for name, tc := range map[string]struct {
		phase   resource.PlanPhase
		version int64 // added to the plan's version
	}{
		"superseded": {resource.PlanSuperseded, 0},
		"changed":    {resource.PlanProposed, -1},
	} {
		t.Run(name, func(t *testing.T) {
			f := newNodeVerbFixture(t, true)
			p := f.plan(tc.phase)
			if tc.version != 0 {
				p, _ = f.ns.Plans.Update(context.Background(), p)
			}
			a := f.approval(resource.ApprovalAction{Verb: resource.ApprovalVerbApply, Target: resource.Scope{Kind: resource.KindTopologyPlan, ID: p.Metadata.ID}},
				resource.ApprovalApproved, p.Metadata.ResourceVersion+tc.version, time.Time{})
			if err := f.reconcile(a); err != nil {
				t.Fatal(err)
			}
			got := f.getApproval(a)
			if c := condition(got, resource.ApprovalConditionExecuted); got.Status.Phase != resource.ApprovalFailed || c.Reason != reconcile.ReasonStaleTarget {
				t.Errorf("phase %q, Executed %+v; want Failed/StaleTarget", got.Status.Phase, c)
			}
			if after, _ := f.ns.Plans.Get(context.Background(), p.Metadata.ID); after.Status.Phase != tc.phase {
				t.Errorf("plan phase %q, want %q", after.Status.Phase, tc.phase)
			}
		})
	}
}

// An expired join rejects its Node in the same write; the machine was
// never asked to do anything.
func TestNodeVerbs_ExpiredJoinRejectsTheNode(t *testing.T) {
	f := newNodeVerbFixture(t, true)
	n := f.node("poc-2", resource.NodeRequested, false)
	a := f.approval(resource.ApprovalAction{Verb: resource.ApprovalVerbJoin, Target: nodeScope(n), Role: resource.NodeRoleWorker, Address: "10.10.0.4"},
		resource.ApprovalPending, 0, f.now.Add(-time.Second))
	if err := f.reconcile(a); err != nil {
		t.Fatal(err)
	}
	if got := f.getApproval(a); got.Status.Phase != resource.ApprovalExpired || !got.Status.Settled {
		t.Errorf("approval phase %q; want Expired", got.Status.Phase)
	}
	after := f.getNode(n)
	if after.Status.Phase != resource.NodeRejected || after.Spec.Role != "" {
		t.Errorf("node phase %q spec %+v; want Rejected, no role", after.Status.Phase, after.Spec)
	}
	ops, err := f.ns.Operations.List(context.Background(), store.ListOptions{})
	if err != nil || len(ops) != 0 {
		t.Errorf("operations %d (%v); want none", len(ops), err)
	}

	// A Node no longer waiting is left alone when its join expires.
	m := f.node("poc-3", resource.NodeJoined, false)
	b := f.approval(resource.ApprovalAction{Verb: resource.ApprovalVerbJoin, Target: nodeScope(m), Role: resource.NodeRoleWorker, Address: "10.10.0.5"},
		resource.ApprovalPending, 0, f.now.Add(-time.Second))
	if err := f.reconcile(b); err != nil {
		t.Fatal(err)
	}
	if f.getApproval(b).Status.Phase != resource.ApprovalExpired || f.getNode(m).Status.Phase != resource.NodeJoined {
		t.Error("an expired join changed a joined Node, or didn't expire")
	}
}

func TestNodeVerbs_FailClosed(t *testing.T) {
	// A server without the node verbs fails them, as before spec 031.
	f := newNodeVerbFixture(t, false)
	n := f.node("poc-2", resource.NodeJoined, false)
	a := f.approval(resource.ApprovalAction{Verb: resource.ApprovalVerbDrain, Target: nodeScope(n)}, resource.ApprovalApproved, n.Metadata.ResourceVersion, time.Time{})
	if err := f.reconcile(a); err != nil {
		t.Fatal(err)
	}
	if c := condition(f.getApproval(a), resource.ApprovalConditionExecuted); c.Reason != reconcile.ReasonNotExecuted || f.getNode(n).Spec.Drain {
		t.Errorf("Executed %+v; want NotExecuted and nothing written", c)
	}

	// Approved by the one who asked: refused under the API's check too.
	f = newNodeVerbFixture(t, true)
	n = f.node("poc-2", resource.NodeJoined, false)
	a = f.approval(resource.ApprovalAction{Verb: resource.ApprovalVerbDrain, Target: nodeScope(n)}, resource.ApprovalApproved, n.Metadata.ResourceVersion, time.Time{})
	a.Status.Decision.By = &a.Status.RequestedBy
	a, _ = f.approvals.Update(context.Background(), a)
	if err := f.reconcile(a); err != nil {
		t.Fatal(err)
	}
	if got := f.getApproval(a); got.Status.Phase != resource.ApprovalFailed || f.getNode(n).Spec.Drain {
		t.Errorf("phase %q; want Failed and nothing written", got.Status.Phase)
	}
}

// A remove may target a Failed Node (a join that stopped): Failed isn't
// its end, Removed is.
func TestNodeVerbs_RemoveAFailedNode(t *testing.T) {
	f := newNodeVerbFixture(t, true)
	n := f.node("poc-2", resource.NodeFailed, false)
	a := f.approval(resource.ApprovalAction{Verb: resource.ApprovalVerbRemove, Target: nodeScope(n)}, resource.ApprovalApproved, n.Metadata.ResourceVersion, time.Time{})
	got := f.mustExecute(a)
	var rq reconcile.RequeueAfter
	if err := f.reconcile(got); !errors.As(err, &rq) {
		t.Fatalf("a Failed Node being removed: %v, want waiting", err)
	}
	if got = f.getApproval(a); got.Status.Settled {
		t.Fatal("the remove of a Failed Node settled before it was removed")
	}
	f.setNode(n, func(n *resource.Node) { n.Status.Phase = resource.NodeRemoved })
	if err := f.reconcile(got); err != nil {
		t.Fatal(err)
	}
	if c := condition(f.getApproval(a), resource.ApprovalConditionVerified); c.Status != resource.ConditionTrue {
		t.Errorf("Verified %+v; want True once Removed", c)
	}
}

// A join whose Node failed ends there, unverified.
func TestNodeVerbs_JoinThatFailedSettles(t *testing.T) {
	f := newNodeVerbFixture(t, true)
	n := f.node("poc-2", resource.NodeRequested, false)
	a := f.approval(resource.ApprovalAction{Verb: resource.ApprovalVerbJoin, Target: nodeScope(n), Role: resource.NodeRoleWorker, Address: "10.10.0.4"},
		resource.ApprovalApproved, n.Metadata.ResourceVersion, time.Time{})
	got := f.mustExecute(a)
	f.setNode(n, func(n *resource.Node) { n.Status.Phase = resource.NodeFailed })
	if err := f.reconcile(got); err != nil {
		t.Fatal(err)
	}
	got = f.getApproval(a)
	if c := condition(got, resource.ApprovalConditionVerified); c.Status != resource.ConditionFalse || c.Reason != reconcile.ReasonNotReached || !got.Status.Settled {
		t.Errorf("Verified %+v settled %v; want False/NotReached, settled", c, got.Status.Settled)
	}
}

// volumeRefs are volumes known by name alone.
func volumeRefs(names ...string) []reconcile.VolumeRef {
	var out []reconcile.VolumeRef
	for _, n := range names {
		out = append(out, reconcile.VolumeRef{Volume: n})
	}
	return out
}
