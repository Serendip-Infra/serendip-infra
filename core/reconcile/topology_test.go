package reconcile_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

const backupPath = "/var/lib/serendip-agent/backups/20261209T100000Z"

// planFixture is the join fixture with the planner and runner, a primary,
// a joined worker (w-2) and a third machine asking to join (w-3): the
// HA plan's starting point.
type planFixture struct {
	*joinFixture
	tr      *reconcile.TopologyReconciler
	primary resource.Node
	w2, w3  resource.Node
	// fail makes the fake agent fail an operation type, with the text.
	fail map[resource.NodeOperationType]string
	// dropOnConvert makes the conversion lose an object; dropOnFinal
	// loses a Deployment before the final check.
	dropOnConvert, dropOnFinal bool
	// Spec 037: dropOnDisable makes turning the bundled ingress
	// controller off lose an object; ingressStays keeps the controller
	// after the primary's turn (its uninstall never finishes).
	dropOnDisable, ingressStays bool
	// Spec 032 T016: replicated is whether that package is installed;
	// reportsLate keeps a prepared machine's report as it was.
	replicated, reportsLate bool
	// tick moves the clock on each of drive's rounds (a failed join's
	// grace only runs out as time passes).
	tick time.Duration
}

var baseline = []reconcile.ObjectRef{
	{Kind: "Deployment", Namespace: "shop", Name: "web", UID: "d1"},
	{Kind: "Namespace", Name: "shop", UID: "n1"},
	{Kind: "PersistentVolumeClaim", Namespace: "shop", Name: "data-db-0", UID: "c1"},
}

func newPlanFixture(t *testing.T) *planFixture {
	t.Helper()
	f := &planFixture{joinFixture: newJoinFixture(t), fail: map[resource.NodeOperationType]string{}}
	f.cluster.objects = slices.Clone(baseline)
	opsFor := func(ctx context.Context, id string, phases ...resource.NodeOperationPhase) ([]resource.NodeOperation, error) {
		return f.opsList(ctx, id, phases...)
	}
	f.tr = reconcile.NewTopologyReconciler(reconcile.TopologyConfig{
		Plans: f.ns.Plans, Nodes: f.ns.Nodes, Operations: f.ns.Operations, OpsFor: opsFor, Approvals: f.approvals,
		ApprovalsFor: func(ctx context.Context, id string) ([]resource.Approval, error) {
			return f.listApprovals(ctx, id)
		},
		Cluster: f.cluster, TokenHeld: func(n string, _ resource.NodeOperationType) bool { return f.tokens[n] }, ClusterAPIPort: "6443",
		ReplicatedStorage: func(context.Context) (bool, error) { return f.replicated, nil },
	}).WithClock(func() time.Time { return f.now }, f.now.Add(-time.Hour)).
		WithLogf(func(format string, args ...any) { f.logs = append(f.logs, format) })

	f.primary = f.adoptPrimary()
	w2 := machineReport("w-2", "10.0.0.2")
	f.w2 = f.reconcile(f.redeem("w-2", w2, 8<<30))
	f.setNode(f.w2, func(n *resource.Node) { n.Status.DiskType = "nvme" })
	f.decide(f.onlyApproval(f.w2), resource.ApprovalApproved)
	f.reconcile(f.w2)
	f.agent(f.primary, f.outcome)
	f.reconcile(f.w2)
	f.agent(f.w2, f.outcome)
	f.w2 = f.reconcile(f.w2)
	if f.w2.Status.Phase != resource.NodeJoined {
		t.Fatalf("w-2 didn't join: %s", f.w2.Status.Phase)
	}
	f.w3 = f.redeem("w-3", machineReport("w-3", "10.0.0.3"), 8<<30)
	f.beat()
	return f
}

func (f *planFixture) opsList(ctx context.Context, id string, phases ...resource.NodeOperationPhase) ([]resource.NodeOperation, error) {
	all := f.ops(resource.Node{Metadata: resource.Metadata{ID: id}})
	if len(phases) == 0 {
		return all, nil
	}
	return slices.DeleteFunc(all, func(op resource.NodeOperation) bool { return !slices.Contains(phases, op.Status.Phase) }), nil
}

func (f *planFixture) listApprovals(_ context.Context, id string) ([]resource.Approval, error) {
	return f.joinApprovals(resource.Node{Metadata: resource.Metadata{ID: id}}), nil
}

func (f *planFixture) setNode(n resource.Node, change func(*resource.Node)) {
	f.t.Helper()
	for range 3 {
		got := f.node(n)
		change(&got)
		_, err := f.ns.Nodes.Update(context.Background(), got)
		if !errors.Is(err, store.ErrConflict) {
			if err != nil {
				f.t.Fatal(err)
			}
			return
		}
	}
	f.t.Fatal("setNode: conflicts")
}

// beat is a heartbeat from every machine, and a pass of the Node
// reconciler over each: the cluster's view, health and joins.
func (f *planFixture) beat() {
	f.t.Helper()
	all, err := f.ns.Nodes.List(context.Background(), store.ListOptions{})
	if err != nil {
		f.t.Fatal(err)
	}
	for _, n := range all {
		f.hb.Seen(n.Metadata.ID, f.now)
		f.reconcile(n)
	}
}

// outcome is the fake agent: each operation as a real machine would end
// it, changing the fake cluster the way the real one would change.
func (f *planFixture) outcome(op resource.NodeOperation) agentOutcome {
	if why, ok := f.fail[op.Spec.Type]; ok {
		return agentOutcome{err: why}
	}
	owner, err := f.ns.Nodes.Get(context.Background(), op.Metadata.OwnerRefs[0].ID)
	if err != nil {
		f.t.Fatal(err)
	}
	switch op.Spec.Type {
	case resource.OpBackupDatastore:
		return agentOutcome{result: map[string]string{"backup": backupPath, "bytes": "1048576"}}
	case resource.OpConvertDatastore:
		if f.dropOnConvert {
			f.cluster.objects = slices.DeleteFunc(f.cluster.objects, func(o reconcile.ObjectRef) bool { return o.Kind == "Secret" })
		}
		for i := range f.cluster.machines {
			if f.cluster.machines[i].Name == "cp-1" {
				f.cluster.machines[i].DatastoreMember = true
			}
		}
		return agentOutcome{result: map[string]string{"datastore": resource.DatastoreReplicated}}
	case resource.OpJoinServer:
		if f.dropOnFinal && owner.Metadata.ID == f.w2.Metadata.ID {
			f.cluster.objects = slices.DeleteFunc(f.cluster.objects, func(o reconcile.ObjectRef) bool { return o.Kind == "Deployment" })
		}
		f.cluster.machines = slices.DeleteFunc(f.cluster.machines, func(m reconcile.ClusterNode) bool { return m.Name == owner.Metadata.Name })
		f.cluster.machines = append(f.cluster.machines, reconcile.ClusterNode{Name: owner.Metadata.Name, UID: "u-" + owner.Metadata.Name + "-cp",
			Ready: true, ControlPlane: true, DatastoreMember: true, Version: joinVersion, Addresses: []string{op.Spec.Params["address"]}})
		members := 0
		for _, m := range f.cluster.machines {
			if m.DatastoreMember {
				members++
			}
		}
		f.setNode(f.primary, func(n *resource.Node) {
			n.Status.Membership = &resource.NodeMembership{Member: true, ActivePeers: members - 1, HasLeader: true}
		})
		return agentOutcome{result: map[string]string{"clusterVersion": joinVersion, "clusterName": owner.Metadata.Name}}
	case resource.OpJoinWorker:
		f.cluster.machines = append(f.cluster.machines, reconcile.ClusterNode{Name: owner.Metadata.Name, UID: "u-" + owner.Metadata.Name,
			Ready: true, Version: joinVersion, Addresses: []string{op.Spec.Params["address"]}})
		return agentOutcome{result: map[string]string{"clusterVersion": joinVersion, "clusterName": owner.Metadata.Name}}
	case resource.OpPrepareReplicatedStorage:
		if !f.reportsLate {
			f.storageReport(owner, resource.ReplicatedStoragePrepared)
		}
		return agentOutcome{result: map[string]string{"changed": "started it"}}
	case resource.OpLeave:
		return agentOutcome{result: map[string]string{"leftovers": "none"}}
	case resource.OpDisableBundledIngress:
		if f.dropOnDisable {
			f.cluster.objects = slices.DeleteFunc(f.cluster.objects, func(o reconcile.ObjectRef) bool { return o.Kind == "Namespace" })
		}
		if owner.Status.Primary && !f.ingressStays {
			f.cluster.bundled = reconcile.BundledIngress{}
		}
		return agentOutcome{result: map[string]string{"settings": migratedSettings}}
	}
	return agentOutcome{}
}

func (f *planFixture) plans() []resource.TopologyPlan {
	f.t.Helper()
	ps, err := f.ns.Plans.List(context.Background(), store.ListOptions{})
	if err != nil {
		f.t.Fatal(err)
	}
	return ps
}

func (f *planFixture) plan(id string) resource.TopologyPlan {
	f.t.Helper()
	p, err := f.ns.Plans.Get(context.Background(), id)
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

// propose runs the planner once.
func (f *planFixture) propose() {
	f.t.Helper()
	err := f.tr.Reconcile(f.ctx, reconcile.PlannerRef)
	if _, ok := errors.AsType[reconcile.RequeueAfter](err); err != nil && !ok {
		f.t.Fatalf("planner: %v", err)
	}
}

// proposedHA is w-3's HA plan, proposed, with its apply approval.
func (f *planFixture) proposedHA() (resource.TopologyPlan, resource.Approval) {
	f.t.Helper()
	f.w3 = f.reconcile(f.w3)
	f.propose()
	ps := f.plans()
	if len(ps) != 1 || ps[0].Status.Phase != resource.PlanProposed {
		f.t.Fatalf("plans %+v", ps)
	}
	return ps[0], f.onlyApproval(resource.Node{Metadata: resource.Metadata{ID: ps[0].Metadata.ID}})
}

// drive runs the plan, the Node reconciler and the agents until the plan
// finishes, and answers it.
func (f *planFixture) drive(id string) resource.TopologyPlan {
	f.t.Helper()
	for range 80 {
		err := f.tr.Reconcile(f.ctx, graph.ResourceRef{Kind: resource.KindTopologyPlan, ID: id})
		if _, ok := errors.AsType[reconcile.RequeueAfter](err); err != nil && !ok {
			f.t.Fatalf("runner: %v", err)
		}
		p := f.plan(id)
		if p.Status.Phase == resource.PlanSucceeded || p.Status.Phase == resource.PlanFailed || p.Status.Phase == resource.PlanSuperseded {
			return p
		}
		all, _ := f.ns.Nodes.List(context.Background(), store.ListOptions{})
		for _, n := range all {
			f.agent(n, f.outcome)
		}
		f.now = f.now.Add(f.tick)
		f.beat()
	}
	f.t.Fatalf("plan %s didn't finish: %+v", id, f.plan(id).Status)
	return resource.TopologyPlan{}
}

// Criterion 10-12 at unit level: the third machine's HA plan is proposed
// with its apply approval, waits for a person, then runs its 8 steps in
// order, each checked, ending with three control-plane members.
func TestTopology_HAPlanRunsToThreeMembers(t *testing.T) {
	f := newPlanFixture(t)
	p, a := f.proposedHA()
	want := []resource.PlanAction{resource.PlanSnapshotObjects, resource.PlanBackupDatastore, resource.PlanConvertDatastore,
		resource.PlanCompareObjects, resource.PlanRefreshWatchers, resource.PlanJoinControlPlane, resource.PlanPromote, resource.PlanFinalCheck}
	var got []resource.PlanAction
	for _, s := range p.Spec.Steps {
		got = append(got, s.Action)
	}
	if !slices.Equal(got, want) || p.Spec.Steps[5].NodeID != f.w3.Metadata.ID || p.Spec.Steps[6].NodeID != f.w2.Metadata.ID ||
		p.Spec.Steps[1].NodeID != f.primary.Metadata.ID {
		t.Fatalf("steps %+v", p.Spec.Steps)
	}
	if a.Spec.Action.Verb != resource.ApprovalVerbApply || a.Status.Phase != resource.ApprovalPending || a.Status.RequestedBy.Actor != reconcile.ActorName ||
		a.Status.TargetVersion != p.Metadata.ResourceVersion || a.Status.Preview == nil || a.Status.Preview.Steps != 8 {
		t.Fatalf("apply approval %+v %+v", a.Spec, a.Status)
	}
	if rec := f.node(f.w3).Status.Recommendation; rec == nil || rec.PlanID != p.Metadata.ID || rec.Role != resource.NodeRoleControlPlane {
		t.Fatalf("w-3's recommendation %+v", rec)
	}
	// The planner again: nothing new, nothing written.
	f.propose()
	if ps := f.plans(); len(ps) != 1 || ps[0].Metadata.ResourceVersion != p.Metadata.ResourceVersion ||
		len(f.joinApprovals(resource.Node{Metadata: resource.Metadata{ID: p.Metadata.ID}})) != 1 {
		t.Fatalf("a second planner pass changed the plans: %d", len(ps))
	}
	// Nothing runs before the approval.
	if p = f.drivePassOnly(p.Metadata.ID); p.Status.Phase != resource.PlanProposed || len(f.cluster.deleted) != 0 {
		t.Fatalf("an unapproved plan ran: %s", p.Status.Phase)
	}

	f.decide(a, resource.ApprovalApproved)
	if p = f.plan(p.Metadata.ID); p.Status.Phase != resource.PlanApproved {
		t.Fatalf("after the approval: %s", p.Status.Phase)
	}
	if p = f.drivePassOnly(p.Metadata.ID); p.Status.Phase != resource.PlanRunning {
		t.Fatalf("after the first pass: %s", p.Status.Phase)
	}
	// T026 live: while it runs, its steps change the inventory and w-3
	// still waits, but the planner proposes nothing.
	f.setNode(f.primary, func(n *resource.Node) { n.Status.Datastore = resource.DatastoreReplicated })
	f.propose()
	if ps := f.plans(); len(ps) != 1 {
		t.Fatalf("the planner proposed while a plan ran: %d plans", len(ps))
	}
	f.setNode(f.primary, func(n *resource.Node) { n.Status.Datastore = resource.DatastoreEmbedded })
	f.cluster.refreshWaits = 2 // the workloads take two passes to come back
	p = f.drive(p.Metadata.ID)
	if p.Status.Phase != resource.PlanSucceeded || len(p.Status.Steps) != 8 || p.Status.Backup != backupPath || len(p.Status.Baseline) != 3 {
		t.Fatalf("plan %s, %d step results, backup %q, %d baseline objects: %+v", p.Status.Phase, len(p.Status.Steps), p.Status.Backup,
			len(p.Status.Baseline), p.Status.Steps)
	}
	for i, s := range p.Status.Steps {
		if s.N != i+1 || s.Phase != resource.StepSucceeded || s.Message == "" || s.FinishedAt.IsZero() {
			t.Errorf("step %d: %+v", i+1, s)
		}
	}
	if !strings.Contains(p.Status.Steps[7].Message, "3 members") {
		t.Errorf("final check: %q", p.Status.Steps[7].Message)
	}
	// Amendment 2 (T026 F11): the refresh asked from the conversion's
	// start until nothing waited, restarted w-2's cluster service (w-3
	// wasn't joined yet), and named the pod nothing would restart.
	if r := p.Status.Steps[4]; !strings.Contains(r.Message, "2 workloads restarted (Deployment kube-system/dns, Deployment shop/web), 1 other machines") ||
		!strings.Contains(r.Message, "resolved") || !strings.Contains(r.Message, "shop/loose") ||
		!strings.Contains(r.Message, "not waited for, as none of their replicas was available before (check them): Deployment shop/broken") {
		t.Errorf("refresh: %q", r.Message)
	}
	if len(f.cluster.refreshSince) != 3 || !f.cluster.refreshSince[0].Equal(p.Status.Steps[2].StartedAt) {
		t.Errorf("refresh asked %v, want 3 times from the conversion's start %v", f.cluster.refreshSince, p.Status.Steps[2].StartedAt)
	}
	restarts := 0
	for _, n := range []resource.Node{f.primary, f.w2, f.w3} {
		for _, op := range f.ops(n) {
			if op.Spec.Type == resource.OpRestartCluster {
				restarts++
				if n.Metadata.ID != f.w2.Metadata.ID || op.Spec.PlanStep != 5 {
					t.Errorf("restartCluster on %s at step %d", n.Metadata.Name, op.Spec.PlanStep)
				}
			}
		}
	}
	if restarts != 1 {
		t.Errorf("%d cluster restarts, want 1 (w-2)", restarts)
	}
	for _, n := range []resource.Node{f.primary, f.w2, f.w3} {
		got := f.node(n)
		if got.Status.Phase != resource.NodeJoined || got.Spec.Role != resource.NodeRoleControlPlane || got.Status.Datastore != resource.DatastoreReplicated ||
			got.Status.PlanID != "" || !got.Spec.IsSchedulable() {
			t.Errorf("%s: %s as %s, datastore %q, plan %q, schedulable %t", got.Metadata.Name, got.Status.Phase, got.Spec.Role,
				got.Status.Datastore, got.Status.PlanID, got.Spec.IsSchedulable())
		}
	}
	// The promotion drained w-2 and deleted its old record, as the engine.
	if !slices.Equal(f.cluster.deleted, []string{"w-2 by " + reconcile.ActorName}) || len(f.cluster.evicted) == 0 ||
		f.cluster.evicted[0] != "w-2 by "+reconcile.ActorName {
		t.Errorf("deleted %v, evicted %v", f.cluster.deleted, f.cluster.evicted)
	}
	// Each operation belongs to the plan's step.
	for _, n := range []resource.Node{f.primary, f.w2, f.w3} {
		for _, op := range f.ops(n) {
			if op.Spec.PlanID != "" && (op.Spec.PlanID != p.Metadata.ID || op.Spec.PlanStep < 2 || op.Spec.PlanStep > 7) {
				t.Errorf("operation %s %+v", op.Spec.Type, op.Spec)
			}
		}
	}
	joinServer := f.ops(f.w3)
	if j := joinServer[len(joinServer)-1]; j.Spec.Type != resource.OpJoinServer || j.Spec.Params["settings"] != "cni=cilium secrets-encryption=true" ||
		j.Spec.Params["server"] != "https://10.0.0.1:6443" || j.Spec.Params["address"] != "10.0.0.3" {
		t.Errorf("w-3's join %+v", j.Spec)
	}
	if a = f.approve(a); !a.Status.Settled || condition(a, resource.ApprovalConditionVerified).Status != resource.ConditionTrue {
		t.Errorf("apply approval: %+v", a.Status.Conditions)
	}
	// T026 live: w-3's join approval (as a worker) was left pending after
	// the plan joined it. It's settled when the plan takes the machine.
	joins := 0
	for _, j := range f.joinApprovals(f.w3) {
		if j.Spec.Action.Verb != resource.ApprovalVerbJoin {
			continue
		}
		joins++
		if c := condition(j, resource.ApprovalConditionDecided); j.Status.Phase != resource.ApprovalExpired || !j.Status.Settled || c.Reason != reconcile.ReasonOvertaken {
			t.Errorf("w-3's join approval: %s, settled %t, %+v", j.Status.Phase, j.Status.Settled, c)
		}
	}
	if joins != 1 {
		t.Errorf("w-3 has %d join approvals, want 1", joins)
	}
}

// T028 live: the plan was approved, and during step 3 the third machine's
// join approval (as a worker) was approved too, joining it as a worker
// under the running plan. Starting the plan settles that approval; a join
// approved anyway while the plan holds the machine isn't executed.
func TestTopology_StartingThePlanSettlesTheMachinesJoin(t *testing.T) {
	f := newPlanFixture(t)
	p, a := f.proposedHA()
	var join resource.Approval
	for _, j := range f.joinApprovals(f.w3) {
		if j.Spec.Action.Verb == resource.ApprovalVerbJoin {
			join = j
		}
	}
	if join.Status.Phase != resource.ApprovalPending {
		t.Fatalf("w-3's join approval before the plan: %s", join.Status.Phase)
	}
	f.decide(a, resource.ApprovalApproved)
	if p = f.drivePassOnly(p.Metadata.ID); p.Status.Phase != resource.PlanRunning {
		t.Fatalf("after the first pass: %s", p.Status.Phase)
	}
	got, err := f.approvals.Get(f.ctx, join.Metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	if c := condition(got, resource.ApprovalConditionDecided); got.Status.Phase != resource.ApprovalExpired || c.Reason != reconcile.ReasonOvertaken {
		t.Fatalf("w-3's join approval once the plan runs: %s %+v", got.Status.Phase, c)
	}

	// One decided anyway (a request filed by hand, approved at once).
	late, err := f.approvals.Create(f.ctx, resource.Approval{
		Metadata: resource.Metadata{Name: "join w-3 by hand"},
		Spec: resource.ApprovalSpec{Action: resource.ApprovalAction{Verb: resource.ApprovalVerbJoin,
			Target: resource.Scope{Kind: resource.KindNode, ID: f.w3.Metadata.ID}, Role: resource.NodeRoleWorker, Address: "10.0.0.3"}},
		Status: resource.ApprovalStatus{Phase: resource.ApprovalPending},
	})
	if err != nil {
		t.Fatal(err)
	}
	late = f.decide(late, resource.ApprovalApproved)
	if late.Status.Phase == resource.ApprovalExecuted || !strings.Contains(condition(late, resource.ApprovalConditionExecuted).Message, "joins w-3 as a control-plane member") {
		t.Fatalf("a join approved while the plan holds w-3: %s %+v", late.Status.Phase, late.Status.Conditions)
	}
	if n := f.node(f.w3); n.Status.Phase != resource.NodeRequested || n.Spec.Role == resource.NodeRoleWorker {
		t.Fatalf("w-3 after the late join: %s as %q", n.Status.Phase, n.Spec.Role)
	}
}

// runnerPass runs the runner once over the only plan, an error allowed.
func (f *planFixture) runnerPass() {
	ps := f.plans()
	_ = f.tr.Reconcile(f.ctx, graph.ResourceRef{Kind: resource.KindTopologyPlan, ID: ps[0].Metadata.ID})
}

// drivePassOnly runs the runner once.
func (f *planFixture) drivePassOnly(id string) resource.TopologyPlan {
	f.t.Helper()
	if err := f.tr.Reconcile(f.ctx, graph.ResourceRef{Kind: resource.KindTopologyPlan, ID: id}); err != nil {
		if _, ok := errors.AsType[reconcile.RequeueAfter](err); !ok {
			f.t.Fatal(err)
		}
	}
	return f.plan(id)
}

// Criterion 11 (unit): a failure injected at each of the 8 steps stops the
// plan there, with its message and what state the cluster is in; later
// steps never start. A missing object after the conversion stops at step
// 4, naming it and the backup.
func TestTopology_AFailureStopsThePlanAtItsStep(t *testing.T) {
	for _, tc := range []struct {
		step   int
		inject func(f *planFixture)
		want   string
		state  string
	}{
		{1, func(f *planFixture) {
			// Reads keep failing: the plan stops once they have failed
			// for the step timeout, counted from the first failure.
			f.cluster.objectErr = errors.New("the cluster's API timed out")
			f.now = f.now.Add(time.Hour) // a long wait before doesn't count
			f.runnerPass()
			f.now = f.now.Add(reconcile.PlanStepTimeout + time.Second)
		},
			"the cluster's API timed out", "nothing changed"},
		{2, func(f *planFixture) { f.fail[resource.OpBackupDatastore] = "no space left on device" }, "no space left on device", "datastore is unchanged"},
		{3, func(f *planFixture) { f.fail[resource.OpConvertDatastore] = "K3s didn't come back" }, "K3s didn't come back", backupPath},
		{4, nil, "Secret shop/db-password", backupPath},
		{5, func(f *planFixture) { f.fail[resource.OpRestartCluster] = "k3s-agent didn't start" }, "didn't start", "restart it by hand"},
		{6, func(f *planFixture) {
			f.fail[resource.OpJoinServer] = "the install script exited 1"
			f.tick = time.Minute // the failed join's grace runs out
		}, "exited 1", "two"},
		{7, func(f *planFixture) { f.fail[resource.OpLeave] = "the uninstall script is missing" }, "uninstall script is missing", "Past the drain"},
		{8, nil, "Deployment shop/web", "final check"},
	} {
		t.Run(fmt.Sprintf("step %d", tc.step), func(t *testing.T) {
			f := newPlanFixture(t)
			p, a := f.proposedHA()
			f.decide(a, resource.ApprovalApproved)
			switch tc.step {
			case 4:
				// The conversion loses an object it should have kept.
				f.cluster.objects = append(f.cluster.objects, reconcile.ObjectRef{Kind: "Secret", Namespace: "shop", Name: "db-password", UID: "s1"})
				f.dropOnConvert = true
			case 8:
				f.dropOnFinal = true
			}
			if tc.step == 1 {
				f.drivePassOnly(p.Metadata.ID) // Running, step 1
			}
			if tc.inject != nil {
				tc.inject(f)
			}
			p = f.drive(p.Metadata.ID)
			if p.Status.Phase != resource.PlanFailed || p.Status.Current != tc.step || len(p.Status.Steps) != tc.step {
				t.Fatalf("plan %s at step %d with %d results, want Failed at %d: %+v", p.Status.Phase, p.Status.Current, len(p.Status.Steps), tc.step, p.Status.Steps)
			}
			got := p.Status.Steps[tc.step-1]
			if got.Phase != resource.StepFailed || !strings.Contains(got.Message, tc.want) {
				t.Errorf("step %d: %s %q, want it to name %q", tc.step, got.Phase, got.Message, tc.want)
			}
			if !strings.Contains(p.Status.ClusterState, tc.state) {
				t.Errorf("cluster state %q, want it to say %q", p.Status.ClusterState, tc.state)
			}
			for _, s := range p.Status.Steps[:tc.step-1] {
				if s.Phase != resource.StepSucceeded {
					t.Errorf("an earlier step %d is %s", s.N, s.Phase)
				}
			}
			if a = f.approve(a); !a.Status.Settled || condition(a, resource.ApprovalConditionVerified).Reason != reconcile.ReasonNotReached {
				t.Errorf("apply approval: %+v", a.Status.Conditions)
			}
			if c := planCondition(p); c.Status != resource.ConditionFalse || c.Reason != reconcile.ReasonPlanStopped {
				t.Errorf("plan condition %+v", c)
			}
			// The Node the plan took is handed back, Failed, not left
			// Joining under a plan that's over.
			if taken := map[int]resource.Node{6: f.w3, 7: f.w2}[tc.step]; taken.Metadata.ID != "" {
				if n := f.node(taken); n.Status.Phase != resource.NodeFailed || n.Status.PlanID != "" ||
					condition2(n.Status.Conditions, resource.NodeConditionJoined).Reason != reconcile.ReasonJoinFailed {
					t.Errorf("%s: %s, plan %q", n.Metadata.Name, n.Status.Phase, n.Status.PlanID)
				}
			}
			// The same plan isn't proposed again. (After step 4 or 5 the
			// datastore is converted: a changed cluster, so a new plan
			// without the conversion is proposed, for a person to weigh;
			// after step 5, its cluster state says what to restart by
			// hand first.)
			f.beat()
			f.propose()
			for _, q := range f.plans() {
				if tc.step != 4 && tc.step != 5 && q.Metadata.ID != p.Metadata.ID && q.Status.Phase == resource.PlanProposed {
					t.Errorf("a failed plan was proposed again: %s", q.Metadata.Name)
				}
			}
		})
	}
}

// A plan made from an inventory that has moved on is superseded, and
// can't be applied: one still proposed is superseded by the planner (its
// apply approval then fails), one approved before it started by the
// runner.
func TestTopology_SupersededPlanCantBeApplied(t *testing.T) {
	t.Run("proposed", func(t *testing.T) {
		f := newPlanFixture(t)
		p, a := f.proposedHA()
		// w-2 gets more memory: a new inventory, a new plan.
		f.setNode(f.w2, func(n *resource.Node) { n.Status.MemoryBytes = 16 << 30 })
		f.propose()
		if got := f.plan(p.Metadata.ID); got.Status.Phase != resource.PlanSuperseded {
			t.Fatalf("old plan %s", got.Status.Phase)
		}
		var fresh resource.TopologyPlan
		for _, q := range f.plans() {
			if q.Metadata.ID != p.Metadata.ID {
				fresh = q
			}
		}
		if fresh.Status.Phase != resource.PlanProposed || f.node(f.w3).Status.Recommendation.PlanID != fresh.Metadata.ID {
			t.Fatalf("new plan %+v", fresh.Status)
		}
		// T026 live: its pending apply approval is settled with it, so
		// nobody is asked to decide a plan that can't run.
		a = f.onlyApproval(resource.Node{Metadata: resource.Metadata{ID: p.Metadata.ID}})
		if c := condition(a, resource.ApprovalConditionDecided); a.Status.Phase != resource.ApprovalExpired || !a.Status.Settled || c.Reason != reconcile.ReasonOvertaken {
			t.Fatalf("a superseded plan's apply approval: %s %+v", a.Status.Phase, c)
		}
		if got := f.plan(p.Metadata.ID); got.Status.Phase != resource.PlanSuperseded {
			t.Fatalf("the superseded plan moved: %s", got.Status.Phase)
		}
	})
	t.Run("approved", func(t *testing.T) {
		f := newPlanFixture(t)
		p, a := f.proposedHA()
		f.decide(a, resource.ApprovalApproved)
		f.setNode(f.w2, func(n *resource.Node) { n.Status.MemoryBytes = 16 << 30 })
		if got := f.drivePassOnly(p.Metadata.ID); got.Status.Phase != resource.PlanSuperseded || len(got.Status.Steps) != 0 {
			t.Fatalf("a stale approved plan: %s, %d steps", got.Status.Phase, len(got.Status.Steps))
		}
		if len(f.ops(f.primary)) != 2 { // adopt and w-2's token, nothing of the plan's
			t.Fatalf("primary's operations %s", opTypes(f.ops(f.primary)))
		}
	})
}

// With two machines nothing is proposed (criterion 8 is the planner's,
// tested in core/topology); with no primary, nothing either.
func TestTopology_NoPlanWithoutAThirdMachine(t *testing.T) {
	f := newPlanFixture(t)
	f.setNode(f.w3, func(n *resource.Node) { n.Status.Phase = resource.NodeRejected }) // only two machines left
	f.propose()
	if ps := f.plans(); len(ps) != 0 {
		t.Fatalf("plans with two machines: %+v", ps)
	}
}

func planCondition(p resource.TopologyPlan) resource.Condition {
	return condition2(p.Status.Conditions, reconcile.PlanConditionApplied)
}

func condition2(cs []resource.Condition, typ string) resource.Condition {
	for _, c := range cs {
		if c.Type == typ {
			return c
		}
	}
	return resource.Condition{}
}

// A pass whose plan write was lost after the member joined (a conflict,
// a restart) finds the member joined, and the step done, not failed.
func TestTopology_LostWriteAfterAJoinDoesntFailThePlan(t *testing.T) {
	f := newPlanFixture(t)
	p, a := f.proposedHA()
	f.decide(a, resource.ApprovalApproved)
	for range 80 {
		if p = f.drivePassOnly(p.Metadata.ID); p.Status.Current == 7 {
			break
		}
		all, _ := f.ns.Nodes.List(context.Background(), store.ListOptions{})
		for _, n := range all {
			f.agent(n, f.outcome)
		}
		f.beat()
	}
	if p.Status.Current != 7 || f.node(f.w3).Status.Phase != resource.NodeJoined {
		t.Fatalf("plan at %d, w-3 %s", p.Status.Current, f.node(f.w3).Status.Phase)
	}
	// Back to step 6 Running, as if its success was never written.
	p.Status.Current, p.Status.Steps = 6, p.Status.Steps[:6]
	p.Status.Steps[5].Phase, p.Status.Steps[5].FinishedAt = resource.StepRunning, time.Time{}
	if _, err := f.ns.Plans.Update(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	if p = f.drivePassOnly(p.Metadata.ID); p.Status.Phase != resource.PlanRunning || p.Status.Current != 7 ||
		p.Status.Steps[5].Phase != resource.StepSucceeded {
		t.Fatalf("after the lost write: %s at %d, step 6 %+v", p.Status.Phase, p.Status.Current, p.Status.Steps[5])
	}
}

// Amendment 2 (T026 F11): a refresh whose new Service never resolves
// keeps waiting, then stops the plan after RefreshTimeout, with what to
// do by hand; an unreachable DNS passes, saying the check was skipped.
func TestTopology_RefreshWaitsForDNSThenStops(t *testing.T) {
	for _, tc := range []struct {
		dns  reconcile.DNSCheck
		want resource.PlanPhase
	}{{reconcile.DNSNotResolved, resource.PlanFailed}, {reconcile.DNSUnreachable, resource.PlanSucceeded}} {
		t.Run(string(tc.dns), func(t *testing.T) {
			f := newPlanFixture(t)
			p, a := f.proposedHA()
			f.decide(a, resource.ApprovalApproved)
			f.cluster.refreshDNS = tc.dns
			for range 80 {
				if p = f.drivePassOnly(p.Metadata.ID); p.Status.Current == 5 && len(f.cluster.refreshSince) > 2 {
					break
				}
				all, _ := f.ns.Nodes.List(context.Background(), store.ListOptions{})
				for _, n := range all {
					f.agent(n, f.outcome)
				}
				f.beat()
			}
			if tc.want == resource.PlanSucceeded {
				if p = f.drive(p.Metadata.ID); p.Status.Phase != tc.want || !strings.Contains(p.Status.Steps[4].Message, "unreachable") {
					t.Fatalf("plan %s, step 5 %+v", p.Status.Phase, p.Status.Steps[4])
				}
				return
			}
			if p.Status.Phase != resource.PlanRunning || p.Status.Current != 5 || !strings.Contains(p.Status.Steps[4].Message, "every workload is back") {
				t.Fatalf("plan %s at %d: %+v", p.Status.Phase, p.Status.Current, p.Status.Steps)
			}
			f.now = f.now.Add(reconcile.RefreshTimeout + time.Second)
			p = f.drivePassOnly(p.Metadata.ID)
			if p.Status.Phase != resource.PlanFailed || p.Status.Steps[4].Phase != resource.StepFailed ||
				!strings.Contains(p.Status.ClusterState, "restart it by hand") {
				t.Fatalf("plan %s, step 5 %+v, state %q", p.Status.Phase, p.Status.Steps[4], p.Status.ClusterState)
			}
		})
	}
}
