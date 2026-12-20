package reconcile_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// ask files a node verb's approval as a person would, and approves it:
// the approval reconciler executes it in the same call.
func (f *joinFixture) ask(n resource.Node, verb resource.ApprovalVerb, ack ...string) resource.Approval {
	f.t.Helper()
	a, err := f.approvals.Create(context.Background(), resource.Approval{
		Metadata: resource.Metadata{Name: string(verb) + " Node/" + n.Metadata.Name},
		Spec: resource.ApprovalSpec{Action: resource.ApprovalAction{Verb: verb,
			Target: resource.Scope{Kind: resource.KindNode, ID: n.Metadata.ID}, AcknowledgeVolumes: ack}, Reason: "T021"},
		Status: resource.ApprovalStatus{Phase: resource.ApprovalPending, RequestedAt: f.now, ExpiresAt: f.now.Add(time.Hour),
			RequestedBy: resource.ApprovalActor{Actor: "person:bob"}},
	})
	if err != nil {
		f.t.Fatal(err)
	}
	a = f.decide(a, resource.ApprovalApproved)
	if a.Status.Phase != resource.ApprovalExecuted {
		f.t.Fatalf("%s approval: %s %+v", verb, a.Status.Phase, a.Status.Conditions)
	}
	return a
}

func (f *joinFixture) wantVerified(a resource.Approval, status resource.ConditionStatus, reason string) {
	f.t.Helper()
	a = f.approve(a)
	if c := condition(a, resource.ApprovalConditionVerified); c.Status != status || c.Reason != reason || a.Status.Settled != (reason != reconcile.ReasonWaiting) {
		f.t.Fatalf("%s approval: Verified %+v, settled %t; want %s/%s", a.Spec.Action.Verb, c, a.Status.Settled, status, reason)
	}
}

func (f *joinFixture) machine(name string) (reconcile.ClusterNode, bool) {
	i := slices.IndexFunc(f.cluster.machines, func(m reconcile.ClusterNode) bool { return m.Name == name })
	if i < 0 {
		return reconcile.ClusterNode{}, false
	}
	return f.cluster.machines[i], true
}

var engine = " by " + reconcile.ActorName

// A drain (decision 12): cordoned, evicted pass by pass under the engine's
// identity, and ended Joined and still cordoned, Drained True; its
// approval reaches its end. A pod still leaving is named on the way.
func TestNodeLeave_DrainEndsCordonedAndDrained(t *testing.T) {
	f := newPlanFixture(t)
	a := f.ask(f.w2, resource.ApprovalVerbDrain)
	if n := f.node(f.w2); !n.Spec.Drain {
		t.Fatalf("the drain wasn't written: %+v", n.Spec)
	}
	f.cluster.evictLeft = []reconcile.PodRef{{Namespace: "shop", Name: "web-1", Reason: reconcile.PodTerminating}}
	n := f.reconcile(f.w2) // Draining
	n = f.reconcile(n)     // the first eviction pass
	if n.Status.Phase != resource.NodeDraining {
		t.Fatalf("phase %s", n.Status.Phase)
	}
	if m, _ := f.machine("w-2"); !m.Unschedulable {
		t.Error("w-2 isn't cordoned while draining")
	}
	if c := condition2(n.Status.Conditions, resource.NodeConditionDrained); c.Status != resource.ConditionFalse ||
		c.Reason != reconcile.ReasonLeaveInProgress || !strings.Contains(c.Message, "shop/web-1 (Terminating)") {
		t.Errorf("Drained while draining: %+v", c)
	}
	f.wantVerified(a, resource.ConditionFalse, reconcile.ReasonWaiting)

	f.cluster.evictLeft = nil
	n = f.reconcile(n)
	if n.Status.Phase != resource.NodeJoined || n.Spec.Drain || n.Spec.IsSchedulable() {
		t.Fatalf("after the drain: %s, drain %t, schedulable %t", n.Status.Phase, n.Spec.Drain, n.Spec.IsSchedulable())
	}
	wantCond(t, n, resource.NodeConditionDrained, resource.ConditionTrue, reconcile.ReasonDrained)
	if len(f.cluster.evicted) != 2 || f.cluster.evicted[0] != "w-2"+engine {
		t.Errorf("evictions %v", f.cluster.evicted)
	}
	if m, _ := f.machine("w-2"); !m.Unschedulable {
		t.Error("w-2 was uncordoned when its drain ended")
	}
	f.wantVerified(a, resource.ConditionTrue, reconcile.ReasonReached)
	// Settled: another pass writes nothing.
	if again := f.reconcile(n); again.Metadata.ResourceVersion != n.Metadata.ResourceVersion {
		t.Errorf("an idle pass wrote the Node")
	}
}

// A drain whose pods won't leave stops after 10 minutes, names them, and
// ends its approval NotReached; the Node stays cordoned.
func TestNodeLeave_DrainTimeoutNamesThePods(t *testing.T) {
	f := newPlanFixture(t)
	a := f.ask(f.w2, resource.ApprovalVerbDrain)
	f.cluster.evictLeft = []reconcile.PodRef{{Namespace: "shop", Name: "db-0", Reason: reconcile.PodDisruptionBudget, Message: "0 disruptions allowed"}}
	n := f.reconcile(f.reconcile(f.w2))
	f.now = f.now.Add(reconcile.NodeDrainTimeout + time.Second)
	f.hb.Seen(n.Metadata.ID, f.now)
	n = f.reconcile(n)
	if n.Status.Phase != resource.NodeJoined || n.Spec.Drain || n.Spec.IsSchedulable() {
		t.Fatalf("after the timeout: %s, drain %t, schedulable %t", n.Status.Phase, n.Spec.Drain, n.Spec.IsSchedulable())
	}
	c := condition2(n.Status.Conditions, resource.NodeConditionDrained)
	if c.Status != resource.ConditionFalse || c.Reason != reconcile.ReasonPodsRemain || !strings.Contains(c.Message, "shop/db-0 (DisruptionBudget: 0 disruptions allowed)") {
		t.Errorf("Drained %+v", c)
	}
	f.wantVerified(a, resource.ConditionFalse, reconcile.ReasonNotReached)
}

// Criterion 22 (unit), a worker: drained, then its agent uninstalls, then
// its record goes (after the uninstall, so its kubelet can't register it
// again), then the credential is revoked, the heartbeats forgotten, and
// the record stays Removed.
func TestNodeLeave_RemoveAWorker(t *testing.T) {
	f := newPlanFixture(t)
	a := f.ask(f.w2, resource.ApprovalVerbRemove)
	n := f.reconcile(f.w2)
	if n.Status.Phase != resource.NodeRemoving {
		t.Fatalf("phase %s", n.Status.Phase)
	}
	n = f.reconcile(n) // drained; the uninstall asked for
	if len(f.cluster.evicted) != 1 || len(f.cluster.deleted) != 0 {
		t.Fatalf("evicted %v, deleted %v", f.cluster.evicted, f.cluster.deleted)
	}
	ops := f.ops(n)
	leave := ops[len(ops)-1]
	if leave.Spec.Type != resource.OpLeave || leave.Spec.Params["role"] != "worker" || leave.Spec.ApprovalID != a.Metadata.ID {
		t.Fatalf("operations %s, last %+v", opTypes(ops), leave.Spec)
	}
	n = f.reconcile(n) // waits for the agent
	if len(f.cluster.deleted) != 0 {
		t.Fatal("the record went before the uninstall")
	}
	f.agent(n, f.outcome)
	n = f.reconcile(n) // the record goes
	if !slices.Equal(f.cluster.deleted, []string{"w-2" + engine}) || n.Status.Phase != resource.NodeRemoving {
		t.Fatalf("deleted %v, phase %s", f.cluster.deleted, n.Status.Phase)
	}
	if c := condition2(n.Status.Conditions, resource.NodeConditionHealthy); c.Status == resource.ConditionFalse {
		t.Errorf("a machine removed on purpose was called unhealthy: %+v", c)
	}
	n = f.reconcile(n)
	if n.Status.Phase != resource.NodeRemoved || !slices.Contains(f.revoked, n.Metadata.ID) {
		t.Fatalf("phase %s, revoked %v", n.Status.Phase, f.revoked)
	}
	wantCond(t, n, resource.NodeConditionRemoved, resource.ConditionTrue, reconcile.ReasonRemoved)
	// T028 F8: nothing watches it now, so its last health isn't shown.
	for _, typ := range []string{resource.NodeConditionHealthy, resource.NodeConditionAgentConnected, resource.NodeConditionSchedulable} {
		if c := condition2(n.Status.Conditions, typ); c.Type != "" {
			t.Errorf("a Removed Node keeps %s: %+v", typ, c)
		}
	}
	if _, ok := f.hb.Last(n.Metadata.ID); ok {
		t.Error("a removed Node's heartbeats are still held")
	}
	f.wantVerified(a, resource.ConditionTrue, reconcile.ReasonReached)
	// A heartbeat that raced the revocation is forgotten again; nothing
	// is written.
	f.hb.Seen(n.Metadata.ID, f.now)
	if again := f.reconcile(n); again.Metadata.ResourceVersion != n.Metadata.ResourceVersion {
		t.Error("a pass over a Removed Node wrote it")
	}
	if _, ok := f.hb.Last(n.Metadata.ID); ok {
		t.Error("a removed Node's late heartbeat is held")
	}
}

// CheckRemove runs again when the removal starts (T008 review finding 4):
// a volume that appeared after the approval refuses it before anything is
// touched, and the approval stops waiting.
func TestNodeLeave_RemoveRecheckedBeforeTheDrain(t *testing.T) {
	f := newPlanFixture(t)
	a := f.ask(f.w2, resource.ApprovalVerbRemove)
	f.volumes[f.w2.Metadata.ID] = []string{"pvc-data-db-0"}
	n := f.reconcile(f.w2)
	if n.Status.Phase != resource.NodeJoined || n.Spec.Remove || len(f.cluster.evicted) != 0 {
		t.Fatalf("phase %s, remove %t, evicted %v", n.Status.Phase, n.Spec.Remove, f.cluster.evicted)
	}
	c := condition2(n.Status.Conditions, resource.NodeConditionRemoved)
	if c.Reason != reconcile.ReasonRemoveRefused || !strings.Contains(c.Message, "pvc-data-db-0") {
		t.Errorf("Removed %+v", c)
	}
	f.wantVerified(a, resource.ConditionFalse, reconcile.ReasonNotReached)

	// Acknowledged, the next removal goes ahead.
	f.ask(n, resource.ApprovalVerbRemove, "pvc-data-db-0")
	if n = f.reconcile(n); n.Status.Phase != resource.NodeRemoving {
		t.Fatalf("an acknowledged removal: %s", n.Status.Phase)
	}
}

// A removal that fails is recorded on the Node, which is Failed (it may
// be partly out of the cluster), and its approval stops waiting.
func TestNodeLeave_FailedUninstallFailsTheRemoval(t *testing.T) {
	f := newPlanFixture(t)
	f.fail[resource.OpLeave] = "uninstall K3s: exit status 1"
	a := f.ask(f.w2, resource.ApprovalVerbRemove)
	n := f.reconcile(f.reconcile(f.w2))
	f.agent(n, f.outcome)
	n = f.reconcile(n)
	if n.Status.Phase != resource.NodeFailed || n.Spec.Remove || len(f.cluster.deleted) != 0 {
		t.Fatalf("phase %s, remove %t, deleted %v", n.Status.Phase, n.Spec.Remove, f.cluster.deleted)
	}
	c := condition2(n.Status.Conditions, resource.NodeConditionRemoved)
	if c.Reason != reconcile.ReasonRemoveFailed || !strings.Contains(c.Message, "exit status 1") {
		t.Errorf("Removed %+v", c)
	}
	f.wantVerified(a, resource.ConditionFalse, reconcile.ReasonNotReached)
	if len(f.revoked) != 0 {
		t.Errorf("a failed removal revoked %v", f.revoked)
	}
	// It can be removed again once fixed.
	delete(f.fail, resource.OpLeave)
	f.ask(n, resource.ApprovalVerbRemove)
	if n = f.reconcile(n); n.Status.Phase != resource.NodeRemoving {
		t.Fatalf("removed again: %s", n.Status.Phase)
	}
}

// A dead machine (not Ready, agent silent) is removed without a drain or
// its uninstall, and the Removed condition says what's left to do.
func TestNodeLeave_RemoveADeadMachine(t *testing.T) {
	f := newPlanFixture(t)
	for i := range f.cluster.machines {
		if f.cluster.machines[i].Name == "w-2" {
			f.cluster.machines[i].Ready = false
		}
	}
	f.now = f.now.Add(2 * reconcile.NodeHeartbeatTimeout)
	f.hb.Seen(f.primary.Metadata.ID, f.now)
	a := f.ask(f.w2, resource.ApprovalVerbRemove)
	n := f.reconcile(f.w2)
	wantCond(t, n, resource.NodeConditionDrained, resource.ConditionFalse, reconcile.ReasonNotDrained)
	n = f.reconcile(f.reconcile(n))
	if n.Status.Phase != resource.NodeRemoved || len(f.cluster.evicted) != 0 || len(f.cluster.deleted) != 1 {
		t.Fatalf("phase %s, evicted %v, deleted %v, ops %s", n.Status.Phase, f.cluster.evicted, f.cluster.deleted, opTypes(f.ops(n)))
	}
	if c := condition2(n.Status.Conditions, resource.NodeConditionRemoved); !strings.Contains(c.Message, "uninstall it by hand") {
		t.Errorf("Removed %+v", c)
	}
	f.wantVerified(a, resource.ConditionTrue, reconcile.ReasonReached)
}

// removeAMemberToTwo runs the HA plan, removes w-3 (a member) and checks
// the planner then proposes PlanDown's demotion of w-2, which it returns
// approved, not yet run.
func removeAMemberToTwo(t *testing.T) (*planFixture, resource.TopologyPlan) {
	t.Helper()
	f := newPlanFixture(t)
	p, apply := f.proposedHA()
	f.decide(apply, resource.ApprovalApproved)
	if p = f.drive(p.Metadata.ID); p.Status.Phase != resource.PlanSucceeded {
		t.Fatalf("HA plan %s", p.Status.Phase)
	}
	f.cluster.evicted, f.cluster.deleted = nil, nil

	a := f.ask(f.w3, resource.ApprovalVerbRemove)
	n := f.reconcile(f.w3)
	f.propose() // mid-removal: no plan yet
	if got := len(f.plans()); got != 1 {
		t.Fatalf("%d plans while a member is being removed", got)
	}
	n = f.reconcile(n) // drained, record deleted
	if !slices.Equal(f.cluster.deleted, []string{"w-3" + engine}) || slices.ContainsFunc(f.ops(n), func(op resource.NodeOperation) bool {
		return op.Spec.Type == resource.OpLeave
	}) {
		t.Fatalf("deleted %v, ops %s", f.cluster.deleted, opTypes(f.ops(n)))
	}
	n = f.reconcile(n) // two members shown: the uninstall
	ops := f.ops(n)
	if leave := ops[len(ops)-1]; leave.Spec.Type != resource.OpLeave || leave.Spec.Params["role"] != "controlPlane" {
		t.Fatalf("ops %s", opTypes(ops))
	}
	f.agent(n, f.outcome)
	if n = f.reconcile(n); n.Status.Phase != resource.NodeRemoved {
		t.Fatalf("phase %s: %+v", n.Status.Phase, condition2(n.Status.Conditions, resource.NodeConditionRemoved))
	}
	f.wantVerified(a, resource.ConditionTrue, reconcile.ReasonReached)

	f.beat()
	f.propose()
	var down resource.TopologyPlan
	for _, q := range f.plans() {
		if q.Status.Phase == resource.PlanProposed {
			down = q
		}
	}
	if down.Spec.Goal != resource.PlanGoalOddMembers || len(down.Spec.Steps) != 2 || down.Spec.Steps[0].Action != resource.PlanDemote ||
		down.Spec.Steps[0].NodeID != f.w2.Metadata.ID {
		t.Fatalf("PlanDown %q %+v", down.Metadata.Name, down.Spec)
	}
	f.decide(f.onlyApproval(resource.Node{Metadata: resource.Metadata{ID: down.Metadata.ID}}), resource.ApprovalApproved)
	f.cluster.evicted, f.cluster.deleted = nil, nil
	return f, down
}

// Criterion 22 (unit), a control-plane member, then PlanDown: the member's
// record goes first, while it's up, and the members left must show it
// before it uninstalls. The two members left are an even count, so the
// planner proposes demoting the one that isn't the primary, and the
// demotion (drain, record, uninstall, worker join) ends at one member.
func TestNodeLeave_RemoveAMemberThenDemoteToOne(t *testing.T) {
	f, down := removeAMemberToTwo(t)
	if down = f.drive(down.Metadata.ID); down.Status.Phase != resource.PlanSucceeded {
		t.Fatalf("PlanDown %s: %+v", down.Status.Phase, down.Status.Steps)
	}
	w2 := f.node(f.w2)
	if w2.Status.Phase != resource.NodeJoined || w2.Spec.Role != resource.NodeRoleWorker || w2.Status.Datastore != "" ||
		w2.Status.PlanID != "" || !w2.Spec.IsSchedulable() {
		t.Errorf("w-2: %s as %s, datastore %q, plan %q, schedulable %t", w2.Status.Phase, w2.Spec.Role, w2.Status.Datastore, w2.Status.PlanID, w2.Spec.IsSchedulable())
	}
	if !slices.Equal(f.cluster.deleted, []string{"w-2" + engine}) || len(f.cluster.evicted) == 0 {
		t.Errorf("deleted %v, evicted %v", f.cluster.deleted, f.cluster.evicted)
	}
	var types []string
	for _, op := range f.ops(f.w2) {
		if op.Spec.PlanID == down.Metadata.ID {
			types = append(types, string(op.Spec.Type))
		}
	}
	if !slices.Equal(types, []string{"leave", "joinWorker"}) {
		t.Errorf("w-2's demotion operations %v", types)
	}
	if m, ok := f.machine("w-2"); !ok || m.ControlPlane {
		t.Errorf("w-2 in the cluster: %+v", m)
	}
	if !strings.Contains(down.Status.Steps[1].Message, "1 member,") {
		t.Errorf("final check %q", down.Status.Steps[1].Message)
	}
	// One member: nothing more to plan.
	f.propose()
	for _, q := range f.plans() {
		if q.Status.Phase == resource.PlanProposed {
			t.Errorf("proposed after the demotion: %s", q.Metadata.Name)
		}
	}
}

// T028's F11 (the L480): the demotion left the control plane, then its
// worker join failed (the primary lost power while the worker waited for
// Ready), and the machine came up a worker anyway. The Node is Failed and
// says worker, and its removal asks the agent to leave as a worker before
// its record goes, as for any worker.
func TestNodeLeave_DemotionStoppedAtTheWorkerJoin(t *testing.T) {
	f, down := removeAMemberToTwo(t)
	f.fail[resource.OpJoinWorker] = "the worker wasn't Ready within 15m0s"
	f.tick = time.Minute // the machine never shows up: the grace runs out
	if down = f.drive(down.Metadata.ID); down.Status.Phase != resource.PlanFailed {
		t.Fatalf("PlanDown %s: %+v", down.Status.Phase, down.Status.Steps)
	}
	w2 := f.node(f.w2)
	if w2.Status.Phase != resource.NodeFailed || w2.Spec.Role != resource.NodeRoleWorker || w2.Status.Datastore != "" || w2.Status.Membership != nil {
		t.Fatalf("w-2: %s as %s, datastore %q, membership %+v", w2.Status.Phase, w2.Spec.Role, w2.Status.Datastore, w2.Status.Membership)
	}
	if msg := down.Status.Steps[0].Message; !strings.Contains(msg, "wasn't Ready within 15m0s") || !strings.Contains(msg, "doesn't list w-2") {
		t.Errorf("step 1: %q", msg)
	}
	// The machine's kubelet registered after all.
	f.tick = 0
	delete(f.fail, resource.OpJoinWorker)
	f.cluster.machines = append(f.cluster.machines, reconcile.ClusterNode{Name: "w-2", UID: "u-w-2", Ready: true, Version: joinVersion,
		Addresses: []string{"10.0.0.2"}})
	f.cluster.evicted, f.cluster.deleted = nil, nil

	f.ask(w2, resource.ApprovalVerbRemove)
	n := f.reconcile(f.reconcile(w2)) // Removing, drained, the uninstall asked for
	ops := f.ops(n)
	if leave := ops[len(ops)-1]; leave.Spec.Type != resource.OpLeave || leave.Spec.Params["role"] != "worker" {
		t.Fatalf("ops %s, last %+v", opTypes(ops), leave.Spec.Params)
	}
	if len(f.cluster.deleted) != 0 {
		t.Fatalf("a worker's record went before its uninstall: %v", f.cluster.deleted)
	}
	f.agent(n, f.outcome)
	n = f.reconcile(f.reconcile(n))
	if n.Status.Phase != resource.NodeRemoved || !slices.Equal(f.cluster.deleted, []string{"w-2" + engine}) {
		t.Fatalf("phase %s, deleted %v: %+v", n.Status.Phase, f.cluster.deleted, condition2(n.Status.Conditions, resource.NodeConditionRemoved))
	}
}

// T028's F10 (the L480): the worker join's own Ready wait ran out while
// the primary was down, and serendipd came back after the operation had
// failed. The machine shows up Ready as a worker within JoinFailedGrace of
// serendipd's start, so the step succeeds and the Node ends Joined.
func TestNodeLeave_FailedWorkerJoinFoundInTheCluster(t *testing.T) {
	f, down := removeAMemberToTwo(t)
	f.fail[resource.OpJoinWorker] = "the worker wasn't Ready within 15m0s"
	var p resource.TopologyPlan
	for range 40 { // up to the join's failure
		p = f.drivePassOnly(down.Metadata.ID)
		if ops := f.ops(f.w2); len(ops) > 0 && ops[len(ops)-1].Spec.Type == resource.OpJoinWorker &&
			ops[len(ops)-1].Status.Phase == resource.OpFailed {
			break
		}
		all, _ := f.ns.Nodes.List(context.Background(), store.ListOptions{})
		for _, n := range all {
			f.agent(n, f.outcome)
		}
		f.beat()
	}
	// The primary (and serendipd on it) was down for 20 minutes; it
	// comes back to a failed join.
	f.now = f.now.Add(20 * time.Minute)
	f.tr.WithClock(func() time.Time { return f.now }, f.now) // serendipd starts
	f.beat()
	if p = f.drivePassOnly(down.Metadata.ID); p.Status.Phase != resource.PlanRunning ||
		!strings.Contains(p.Status.Steps[0].Message, "looking for it in the cluster") {
		t.Fatalf("plan %s: %+v", p.Status.Phase, p.Status.Steps)
	}
	f.now = f.now.Add(time.Minute)
	f.cluster.machines = append(f.cluster.machines, reconcile.ClusterNode{Name: "w-2", UID: "u-w-2", Ready: true, Version: joinVersion,
		Addresses: []string{"10.0.0.2"}})
	if p = f.drive(down.Metadata.ID); p.Status.Phase != resource.PlanSucceeded {
		t.Fatalf("plan %s: %+v", p.Status.Phase, p.Status.Steps)
	}
	w2 := f.node(f.w2)
	if w2.Status.Phase != resource.NodeJoined || w2.Spec.Role != resource.NodeRoleWorker || !w2.Spec.IsSchedulable() {
		t.Errorf("w-2: %s as %s, schedulable %t", w2.Status.Phase, w2.Spec.Role, w2.Spec.IsSchedulable())
	}
}

// A record that still says controlPlane while the cluster shows a worker
// (a plan stopped before it could write the role): the removal follows
// the cluster, so the leave isn't refused on the machine.
func TestNodeLeave_RemoveFollowsTheClustersRole(t *testing.T) {
	f := newPlanFixture(t)
	f.setNode(f.w2, func(n *resource.Node) { n.Spec.Role = resource.NodeRoleControlPlane })
	f.ask(f.node(f.w2), resource.ApprovalVerbRemove)
	n := f.reconcile(f.reconcile(f.w2))
	ops := f.ops(n)
	if leave := ops[len(ops)-1]; leave.Spec.Type != resource.OpLeave || leave.Spec.Params["role"] != "worker" || len(f.cluster.deleted) != 0 {
		t.Fatalf("ops %s, last %+v, deleted %v", opTypes(ops), leave.Spec.Params, f.cluster.deleted)
	}
}

// A plan's remove step hands the Node to its removal, with the plan's
// apply approval as the authority, and ends with it.
func TestNodeLeave_PlanRemoveStep(t *testing.T) {
	f := newPlanFixture(t)
	p, err := f.ns.Plans.Create(context.Background(), resource.TopologyPlan{Metadata: resource.Metadata{Name: "remove w-2"},
		Spec: resource.TopologyPlanSpec{Goal: resource.PlanGoalOddMembers, InventoryVersion: "x", Steps: []resource.PlanStep{
			{N: 1, Action: resource.PlanRemove, NodeID: f.w2.Metadata.ID, Why: "test", Check: "Removed"}}},
		Status: resource.TopologyPlanStatus{Phase: resource.PlanRunning, Current: 1,
			Steps: []resource.StepResult{{N: 1, Phase: resource.StepRunning, StartedAt: f.now}}}})
	if err != nil {
		t.Fatal(err)
	}
	apply, err := f.approvals.Create(context.Background(), resource.Approval{Metadata: resource.Metadata{Name: "apply"},
		Spec: resource.ApprovalSpec{Action: resource.ApprovalAction{Verb: resource.ApprovalVerbApply,
			Target: resource.Scope{Kind: resource.KindTopologyPlan, ID: p.Metadata.ID}}, Reason: "test"},
		Status: resource.ApprovalStatus{Phase: resource.ApprovalExecuted, ExecutedAt: f.now, Settled: false}})
	if err != nil {
		t.Fatal(err)
	}
	if p = f.drive(p.Metadata.ID); p.Status.Phase != resource.PlanSucceeded {
		t.Fatalf("plan %s: %+v", p.Status.Phase, p.Status.Steps)
	}
	n := f.node(f.w2)
	if n.Status.Phase != resource.NodeRemoved || n.Status.PlanID != "" {
		t.Fatalf("w-2 %s, plan %q", n.Status.Phase, n.Status.PlanID)
	}
	for _, op := range f.ops(n) {
		if op.Spec.Type == resource.OpLeave && op.Spec.ApprovalID != apply.Metadata.ID {
			t.Errorf("leave under %q, want the plan's apply approval", op.Spec.ApprovalID)
		}
	}
}

// Review findings, go-reviewer T021.

// A drain whose evictions the cluster keeps refusing still ends after 10
// minutes, saying so (finding 1); each pass asks the cluster once.
func TestNodeLeave_DrainEndsWhenEvictionsKeepFailing(t *testing.T) {
	f := newPlanFixture(t)
	a := f.ask(f.w2, resource.ApprovalVerbDrain)
	f.cluster.evictErr = errors.New("the API server is unreachable")
	n := f.reconcile(f.w2)
	if err := f.nr.Reconcile(f.ctx, graph.ResourceRef{Kind: resource.KindNode, ID: n.Metadata.ID}); err == nil {
		t.Fatal("a failed eviction pass returned no error")
	}
	if len(f.cluster.evicted) != 1 {
		t.Errorf("one pass asked the cluster %d times", len(f.cluster.evicted))
	}
	f.now = f.now.Add(reconcile.NodeDrainTimeout + time.Second)
	f.hb.Seen(n.Metadata.ID, f.now)
	n = f.reconcile(n)
	c := condition2(n.Status.Conditions, resource.NodeConditionDrained)
	if n.Status.Phase != resource.NodeJoined || n.Spec.IsSchedulable() || c.Reason != reconcile.ReasonPodsRemain ||
		!strings.Contains(c.Message, "unreachable") {
		t.Fatalf("phase %s, schedulable %t, Drained %+v", n.Status.Phase, n.Spec.IsSchedulable(), c)
	}
	f.wantVerified(a, resource.ConditionFalse, reconcile.ReasonNotReached)
}

// Evictions that use all the time they're given leave enough of the pass to
// write the drain's end (spec 032 T002: it never ended).
func TestNodeLeave_DrainEndsWhenEvictionsUseTheWholePass(t *testing.T) {
	f := newPlanFixture(t)
	f.ask(f.w2, resource.ApprovalVerbDrain)
	n := f.reconcile(f.w2)
	f.cluster.evictHang = true
	f.now = f.now.Add(reconcile.NodeDrainTimeout + time.Second)
	f.hb.Seen(n.Metadata.ID, f.now)
	ctx, cancel := context.WithTimeout(f.ctx, 3500*time.Millisecond)
	defer cancel()
	if err := f.nr.Reconcile(ctx, graph.ResourceRef{Kind: resource.KindNode, ID: n.Metadata.ID}); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	n = f.node(n)
	if c := condition2(n.Status.Conditions, resource.NodeConditionDrained); n.Status.Phase != resource.NodeJoined || c.Reason != reconcile.ReasonPodsRemain {
		t.Errorf("phase %s, Drained %+v", n.Status.Phase, c)
	}
}

// A second drain asked while one runs fails at once (finding 6): its end
// couldn't be told from the first's.
func TestNodeLeave_SecondDrainWhileDraining(t *testing.T) {
	f := newPlanFixture(t)
	f.ask(f.w2, resource.ApprovalVerbDrain)
	f.cluster.evictLeft = []reconcile.PodRef{{Namespace: "shop", Name: "web-1", Reason: reconcile.PodTerminating}}
	n := f.reconcile(f.w2)
	b, err := f.approvals.Create(context.Background(), resource.Approval{Metadata: resource.Metadata{Name: "drain again"},
		Spec: resource.ApprovalSpec{Action: resource.ApprovalAction{Verb: resource.ApprovalVerbDrain,
			Target: resource.Scope{Kind: resource.KindNode, ID: n.Metadata.ID}}, Reason: "again"},
		Status: resource.ApprovalStatus{Phase: resource.ApprovalPending, RequestedAt: f.now, ExpiresAt: f.now.Add(time.Hour),
			RequestedBy: resource.ApprovalActor{Actor: "person:bob"}}})
	if err != nil {
		t.Fatal(err)
	}
	if b = f.decide(b, resource.ApprovalApproved); b.Status.Phase != resource.ApprovalFailed {
		t.Fatalf("a second drain: %s", b.Status.Phase)
	}
}

// A removal whose drain doesn't finish stops with nothing else touched:
// the Node is Joined again and cordoned, and the approval ends (finding
// 12). Downtime of serendipd isn't counted against the drain (finding 2).
func TestNodeLeave_RemovalDrainTimeout(t *testing.T) {
	f := newPlanFixture(t)
	a := f.ask(f.w2, resource.ApprovalVerbRemove)
	f.cluster.evictLeft = []reconcile.PodRef{{Namespace: "shop", Name: "db-0", Reason: reconcile.PodUnmanaged}}
	n := f.reconcile(f.reconcile(f.w2))

	// serendipd was down 20 minutes: the drain gets its time again.
	f.now = f.now.Add(20 * time.Minute)
	f.nr.WithClock(func() time.Time { return f.now }, f.now)
	f.hb.Seen(n.Metadata.ID, f.now)
	f.hb.Seen(f.primary.Metadata.ID, f.now)
	if n = f.reconcile(n); n.Status.Phase != resource.NodeRemoving {
		t.Fatalf("after a restart: %s", n.Status.Phase)
	}

	f.now = f.now.Add(reconcile.NodeDrainTimeout + time.Second)
	f.hb.Seen(n.Metadata.ID, f.now)
	n = f.reconcile(n)
	if n.Status.Phase != resource.NodeJoined || n.Spec.Remove || n.Spec.IsSchedulable() || len(f.cluster.deleted) != 0 {
		t.Fatalf("phase %s, remove %t, schedulable %t, deleted %v", n.Status.Phase, n.Spec.Remove, n.Spec.IsSchedulable(), f.cluster.deleted)
	}
	if c := condition2(n.Status.Conditions, resource.NodeConditionRemoved); c.Reason != reconcile.ReasonRemoveFailed || !strings.Contains(c.Message, "shop/db-0") {
		t.Errorf("Removed %+v", c)
	}
	f.wantVerified(a, resource.ConditionFalse, reconcile.ReasonNotReached)
}

// An uninstall skipped because the agent went silent stays skipped when
// the agent comes back (finding 4): the removal finishes, it doesn't fail.
func TestNodeLeave_SkippedUninstallStaysSkipped(t *testing.T) {
	f := newPlanFixture(t)
	f.ask(f.w2, resource.ApprovalVerbRemove)
	n := f.reconcile(f.reconcile(f.w2)) // drained; leave asked
	f.now = f.now.Add(2 * reconcile.NodeHeartbeatTimeout)
	f.hb.Seen(f.primary.Metadata.ID, f.now)
	n = f.reconcile(n) // the agent is silent: its leave is failed, the record deleted
	if len(f.cluster.deleted) != 1 {
		t.Fatalf("deleted %v, ops %s", f.cluster.deleted, opTypes(f.ops(n)))
	}
	f.hb.Seen(n.Metadata.ID, f.now) // the agent is back
	if n = f.reconcile(n); n.Status.Phase != resource.NodeRemoved {
		t.Fatalf("phase %s: %+v", n.Status.Phase, condition2(n.Status.Conditions, resource.NodeConditionRemoved))
	}
	if c := condition2(n.Status.Conditions, resource.NodeConditionRemoved); !strings.Contains(c.Message, "uninstall it by hand") {
		t.Errorf("Removed %+v", c)
	}
}

// An approval settles only on an end recorded since it executed: a
// refusal from an earlier removal doesn't end a new one (finding 12).
func TestNodeLeave_OldEndsDontSettleANewApproval(t *testing.T) {
	f := newPlanFixture(t)
	f.volumes[f.w2.Metadata.ID] = []string{"pvc-1"}
	f.ask(f.w2, resource.ApprovalVerbRemove, "pvc-1")
	f.volumes[f.w2.Metadata.ID] = []string{"pvc-1", "pvc-2"}
	n := f.reconcile(f.w2) // refused: pvc-2 is new
	if c := condition2(n.Status.Conditions, resource.NodeConditionRemoved); c.Reason != reconcile.ReasonRemoveRefused {
		t.Fatalf("Removed %+v", c)
	}
	f.now = f.now.Add(time.Minute)
	f.hb.Seen(n.Metadata.ID, f.now)
	b := f.ask(n, resource.ApprovalVerbRemove, "pvc-1", "pvc-2")
	f.wantVerified(b, resource.ConditionFalse, reconcile.ReasonWaiting) // the old refusal is before it
	if n = f.reconcile(n); n.Status.Phase != resource.NodeRemoving {
		t.Fatalf("phase %s", n.Status.Phase)
	}
}
