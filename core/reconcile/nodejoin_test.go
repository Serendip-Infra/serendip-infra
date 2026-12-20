package reconcile_test

import (
	"context"
	"database/sql"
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
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/core/topology"
)

const (
	joinVersion  = "v1.36.4+k3s1"
	joinInstance = "inst-1"
)

// joinFixture runs the join flow end to end over one database: the
// approval executor and the Node reconciler as serendipd wires them, a
// fake cluster, and a fake agent per machine that runs what it's given.
type joinFixture struct {
	t         *testing.T
	ctx       context.Context
	db        *sql.DB
	ns        sqlite.NodeStores
	approvals *sqlite.Store[resource.ApprovalSpec, resource.ApprovalStatus]
	ar        *reconcile.ApprovalReconciler
	nr        *reconcile.NodeReconciler
	cluster   *fakeNodeCluster
	hb        *reconcile.NodeHeartbeats
	now       time.Time
	// tokens are the join tokens serendipd holds in memory, by the Node
	// that will claim them.
	tokens  map[string]bool
	revoked []string
	logs    []string
	// volumes are the bound local volumes on each Node, by Node ID.
	volumes map[string][]string
	join    reconcile.NodeJoin
}

func newJoinFixture(t *testing.T) *joinFixture {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "join.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	f := &joinFixture{t: t, ctx: audit.WithActor(ctx, reconcile.ActorName), db: db, ns: sqlite.NewNodeStores(db, nil),
		cluster: &fakeNodeCluster{}, hb: reconcile.NewNodeHeartbeats(), now: time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC),
		tokens: map[string]bool{}, volumes: map[string][]string{}}
	localVolumes := func(_ context.Context, id string) ([]reconcile.VolumeRef, error) {
		return volumeRefs(f.volumes[id]...), nil
	}
	f.approvals = sqlite.NewStore[resource.ApprovalSpec, resource.ApprovalStatus](db, resource.KindApproval)
	clock := func() time.Time { return f.now }
	exists := func(ctx context.Context, kind resource.Kind, id string) (bool, error) {
		return sqlite.ResourceExists(ctx, db, kind, id)
	}
	del := func(context.Context, resource.Kind, string, bool) error {
		t.Error("a join called the delete")
		return nil
	}
	f.ar = reconcile.NewApprovalReconciler(f.approvals, del, nil, exists, clock).WithNodeVerbs(reconcile.NodeVerbs{
		Atomic: sqlite.NewDB(db), Approvals: f.approvals, Nodes: f.ns.Nodes, Plans: f.ns.Plans, LocalVolumes: localVolumes})
	opsFor := func(ctx context.Context, id string, phases ...resource.NodeOperationPhase) ([]resource.NodeOperation, error) {
		return sqlite.NodeOperationsFor(ctx, db, id, phases...)
	}
	f.join = reconcile.NodeJoin{
		Approvals: f.approvals,
		ApprovalsFor: func(ctx context.Context, id string) ([]resource.Approval, error) {
			return sqlite.ListApprovals(ctx, db, sqlite.ApprovalQuery{TargetID: id})
		},
		RevokeCredential: func(_ context.Context, id string) (bool, error) {
			if slices.Contains(f.revoked, id) {
				return false, nil
			}
			f.revoked = append(f.revoked, id)
			return true, nil
		},
		InstanceID:     joinInstance,
		Requirements:   topology.Requirements{MinKernel: "5.10"},
		TokenHeld:      func(forNode string, _ resource.NodeOperationType) bool { return f.tokens[forNode] },
		ClusterAPIPort: "6443",
		LocalVolumes:   localVolumes,
	}
	f.nr = reconcile.NewNodeReconciler(f.ns.Nodes, f.ns.Operations, opsFor, f.cluster, f.hb).
		WithClock(clock, f.now.Add(-time.Hour)).
		WithLogf(func(format string, args ...any) { f.logs = append(f.logs, fmt.Sprintf(format, args...)) }).
		WithJoin(f.join)
	return f
}

// withCopies gives the fixture a storage package that keeps copies.
func (f *joinFixture) withCopies(c reconcile.VolumeCopies) {
	f.join.Copies = c
	f.nr.WithJoin(f.join)
}

// machineReport is a fresh Ubuntu machine on 10.0.0.0/24 that reaches the
// primary.
func machineReport(name, addr string) *resource.NodeReport {
	return &resource.NodeReport{OS: "linux", Kernel: "6.8.0-49-generic", Arch: "amd64", InitSystem: "systemd", Hostname: name,
		Addresses: []string{addr + "/24"}, FreeDiskBytes: 100 << 30, ReachesPrimary: map[string]bool{addr: true}, AgentVersion: "v0.31.0"}
}

// redeem is what the agent channel's redemption leaves: a Requested Node
// with its report.
func (f *joinFixture) redeem(name string, rep *resource.NodeReport, memory int64) resource.Node {
	f.t.Helper()
	n, err := f.ns.Nodes.Create(context.Background(), resource.Node{Metadata: resource.Metadata{Name: name},
		Status: resource.NodeStatus{Phase: resource.NodeRequested, Report: rep, MemoryBytes: memory, LastHeartbeat: f.now}})
	if err != nil {
		f.t.Fatal(err)
	}
	f.hb.Seen(n.Metadata.ID, f.now)
	return n
}

// reconcile runs the Node reconciler once; a requeue is no failure.
func (f *joinFixture) reconcile(n resource.Node) resource.Node {
	f.t.Helper()
	err := f.nr.Reconcile(f.ctx, graph.ResourceRef{Kind: resource.KindNode, ID: n.Metadata.ID})
	if _, ok := errors.AsType[reconcile.RequeueAfter](err); err != nil && !ok {
		f.t.Fatalf("Reconcile %s: %v", n.Metadata.Name, err)
	}
	return f.node(n)
}

func (f *joinFixture) node(n resource.Node) resource.Node {
	f.t.Helper()
	got, err := f.ns.Nodes.Get(context.Background(), n.Metadata.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return got
}

func (f *joinFixture) joinApprovals(n resource.Node) []resource.Approval {
	f.t.Helper()
	as, err := sqlite.ListApprovals(context.Background(), f.db, sqlite.ApprovalQuery{TargetID: n.Metadata.ID})
	if err != nil {
		f.t.Fatal(err)
	}
	return as
}

// onlyApproval is the Node's one approval.
func (f *joinFixture) onlyApproval(n resource.Node) resource.Approval {
	f.t.Helper()
	as := f.joinApprovals(n)
	if len(as) != 1 {
		f.t.Fatalf("%s has %d approvals, want 1", n.Metadata.Name, len(as))
	}
	return as[0]
}

// decide is a person's decision, then the approval reconciler's pass.
func (f *joinFixture) decide(a resource.Approval, to resource.ApprovalPhase) resource.Approval {
	f.t.Helper()
	a.Status.Phase, a.Status.ExpiresAt = to, time.Time{}
	a.Status.Decision = &resource.ApprovalDecision{By: &resource.ApprovalActor{Actor: "person:alice",
		Principal: &resource.PrincipalRef{Type: resource.PrincipalPerson, ID: "alice"}}, At: f.now}
	if to == resource.ApprovalRejected {
		a.Status.Settled = true
	}
	if _, err := f.approvals.Update(context.Background(), a); err != nil {
		f.t.Fatal(err)
	}
	return f.approve(a)
}

// approve runs the approval reconciler once on a.
func (f *joinFixture) approve(a resource.Approval) resource.Approval {
	f.t.Helper()
	err := f.ar.Reconcile(f.ctx, graph.ResourceRef{Kind: resource.KindApproval, ID: a.Metadata.ID})
	if _, ok := errors.AsType[reconcile.RequeueAfter](err); err != nil && !ok {
		f.t.Fatalf("approval reconcile: %v", err)
	}
	got, err := f.approvals.Get(context.Background(), a.Metadata.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return got
}

func (f *joinFixture) ops(n resource.Node) []resource.NodeOperation {
	f.t.Helper()
	ops, err := sqlite.NodeOperationsFor(context.Background(), f.db, n.Metadata.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return ops
}

func opTypes(ops []resource.NodeOperation) string {
	var out []string
	for _, op := range ops {
		out = append(out, fmt.Sprintf("%s:%s", op.Spec.Type, op.Status.Phase))
	}
	return strings.Join(out, ",")
}

// agentOutcome is how the fake agent ends one operation.
type agentOutcome struct {
	result map[string]string
	err    string
}

// agent runs n's Pending operations as its agent would: claim (a join
// claim takes the held token, and waits without one), then the result.
func (f *joinFixture) agent(n resource.Node, run func(op resource.NodeOperation) agentOutcome) {
	f.t.Helper()
	for _, op := range f.ops(n) {
		if op.Status.Phase != resource.OpPending {
			continue
		}
		if op.Spec.Type == resource.OpJoinWorker || op.Spec.Type == resource.OpJoinServer {
			if !f.tokens[n.Metadata.ID] {
				continue // the claim is refused until a token is held
			}
			delete(f.tokens, n.Metadata.ID) // handed over in the claim, once
		}
		op.Status.Phase, op.Status.ClaimedAt = resource.OpClaimed, f.now
		out := run(op)
		op.Status.Phase, op.Status.FinishedAt, op.Status.Result, op.Status.Error = resource.OpSucceeded, f.now, out.result, out.err
		if out.err != "" {
			op.Status.Phase = resource.OpFailed
		}
		if _, err := f.ns.Operations.Update(context.Background(), op); err != nil {
			f.t.Fatal(err)
		}
		if (op.Spec.Type == resource.OpIssueJoinToken || op.Spec.Type == resource.OpReadServerToken) && out.err == "" {
			f.tokens[op.Spec.Params["forNode"]] = true
		}
	}
}

func (f *joinFixture) wantJoined(n resource.Node, status resource.ConditionStatus, reason string) {
	f.t.Helper()
	c := nodeCond(n, resource.NodeConditionJoined)
	if c == nil || c.Status != status || c.Reason != reason {
		f.t.Fatalf("%s: Joined %+v, want %s/%s (phase %s)", n.Metadata.Name, c, status, reason, n.Status.Phase)
	}
}

// adoptPrimary takes cp-1 (the machine serendipd runs on) through its
// adoption, as T019's first live step does on the L480.
func (f *joinFixture) adoptPrimary() resource.Node {
	f.t.Helper()
	f.cluster.machines = append(f.cluster.machines, reconcile.ClusterNode{Name: "cp-1", UID: "u1", Ready: true, ControlPlane: true,
		Version: joinVersion, Addresses: []string{"10.0.0.1"}})
	rep := machineReport("cp-1", "10.0.0.1")
	rep.ClusterInstalled, rep.ControlPlaneInstance, rep.ReachesPrimary = true, joinInstance, nil
	n := f.reconcile(f.redeem("cp-1", rep, 8<<30))
	a := f.onlyApproval(n)
	if n.Status.Recommendation == nil || !n.Status.Recommendation.Adopt || a.Spec.Action.Role != resource.NodeRoleControlPlane ||
		a.Spec.Action.Address != "10.0.0.1" {
		f.t.Fatalf("adopt: recommendation %+v, approval %+v", n.Status.Recommendation, a.Spec.Action)
	}
	if a = f.decide(a, resource.ApprovalApproved); a.Status.Phase != resource.ApprovalExecuted {
		f.t.Fatalf("adopt approval %s: %+v", a.Status.Phase, a.Status.Conditions)
	}
	n = f.reconcile(n)
	if got := opTypes(f.ops(n)); got != "adopt:Pending" {
		f.t.Fatalf("adopt operations %s", got)
	}
	f.agent(n, func(resource.NodeOperation) agentOutcome {
		return agentOutcome{result: map[string]string{"clusterVersion": joinVersion, "datastore": resource.DatastoreEmbedded,
			"settings": "cni=cilium secrets-encryption=true"}}
	})
	n = f.reconcile(n)
	if n.Status.Phase != resource.NodeJoined || !n.Status.Primary || n.Status.Datastore != resource.DatastoreEmbedded ||
		n.Status.ClusterName != "cp-1" || n.Spec.Role != resource.NodeRoleControlPlane {
		f.t.Fatalf("adopted primary: phase %s, primary %t, datastore %q, cluster name %q, role %s",
			n.Status.Phase, n.Status.Primary, n.Status.Datastore, n.Status.ClusterName, n.Spec.Role)
	}
	f.wantJoined(n, resource.ConditionTrue, reconcile.ReasonJoined)
	// The reconciler judges it from the next pass: Healthy with the
	// cluster's ClusterVersion.
	return f.reconcile(n)
}

// The whole flow (criteria 1 and 5, unit): the primary adopted, then a
// second machine joined as a worker. Nothing touches a machine before its
// approval; operations run in order; the join ends Joined only when the
// cluster shows it.
func TestNodeJoin_AdoptThePrimaryThenJoinAWorker(t *testing.T) {
	f := newJoinFixture(t)
	primary := f.adoptPrimary()
	if primary.Status.ClusterVersion != joinVersion {
		t.Fatalf("primary's cluster version %q", primary.Status.ClusterVersion)
	}

	w := f.redeem("w-2", machineReport("w-2", "10.0.0.2"), 4<<30)
	w = f.reconcile(w)
	if !topology.Compatible(w.Status.Compatibility) {
		t.Fatalf("w-2 compatibility %+v", w.Status.Compatibility)
	}
	rec := w.Status.Recommendation
	if rec == nil || rec.Role != resource.NodeRoleWorker || rec.Adopt || rec.Address != "10.0.0.2" || len(rec.Reasons) == 0 {
		t.Fatalf("w-2 recommendation %+v", rec)
	}
	a := f.onlyApproval(w)
	if a.Status.Phase != resource.ApprovalPending || a.Status.RequestedBy.Actor != reconcile.ActorName ||
		a.Status.RequestedBy.Principal != nil || !strings.Contains(a.Status.RequestDecision, "node:w-2") ||
		a.Spec.Action.Role != resource.NodeRoleWorker || a.Spec.Action.Address != "10.0.0.2" || a.Status.ExpiresAt.IsZero() ||
		a.Status.Preview == nil || *a.Status.Preview.ControlPlaneMembers != 1 || !strings.Contains(a.Spec.Reason, "Recommended: a worker") {
		t.Fatalf("w-2's join approval: %+v %+v", a.Spec, a.Status)
	}
	// Nothing happens before a person decides (criterion 1), and the
	// machine doesn't ask twice.
	again := f.reconcile(w)
	if again.Metadata.ResourceVersion != w.Metadata.ResourceVersion || len(f.joinApprovals(w)) != 1 || len(f.ops(w)) != 0 || len(f.ops(primary)) != 1 {
		t.Fatalf("an undecided join wrote or asked: version %d→%d, %d approvals, ops %s / %s", w.Metadata.ResourceVersion,
			again.Metadata.ResourceVersion, len(f.joinApprovals(w)), opTypes(f.ops(w)), opTypes(f.ops(primary)))
	}

	a = f.decide(a, resource.ApprovalApproved)
	if a.Status.Phase != resource.ApprovalExecuted {
		t.Fatalf("join approval %s", a.Status.Phase)
	}
	w = f.reconcile(w)
	if w.Status.Phase != resource.NodeJoining || w.Spec.Role != resource.NodeRoleWorker || w.Spec.Address != "10.0.0.2" {
		t.Fatalf("w-2 after approval: %s, %+v", w.Status.Phase, w.Spec)
	}
	f.wantJoined(w, resource.ConditionFalse, reconcile.ReasonJoinInProgress)
	// First a token, made on the primary for w-2; no join yet.
	if got := opTypes(f.ops(primary)); got != "adopt:Succeeded,issueJoinToken:Pending" {
		t.Fatalf("primary's operations %s", got)
	}
	tok := f.ops(primary)[1]
	if tok.Spec.Params["forNode"] != w.Metadata.ID || tok.Spec.ApprovalID != a.Metadata.ID {
		t.Fatalf("token operation %+v", tok.Spec)
	}
	if len(f.ops(w)) != 0 {
		t.Fatalf("w-2 got %s before its token", opTypes(f.ops(w)))
	}
	f.reconcile(w)
	if got := opTypes(f.ops(primary)); got != "adopt:Succeeded,issueJoinToken:Pending" {
		t.Fatalf("a second pass asked again: %s", got)
	}

	f.agent(primary, func(resource.NodeOperation) agentOutcome { return agentOutcome{} })
	w = f.reconcile(w)
	ops := f.ops(w)
	if got := opTypes(ops); got != "joinWorker:Pending" {
		t.Fatalf("w-2's operations %s", got)
	}
	// The primary's settings go along: the worker needs its network's host
	// settings from them (bug #527).
	want := map[string]string{"version": joinVersion, "server": "https://10.0.0.1:6443", "address": "10.0.0.2",
		"settings": "cni=cilium secrets-encryption=true"}
	if fmt.Sprint(ops[0].Spec.Params) != fmt.Sprint(want) {
		t.Fatalf("joinWorker params %v, want %v", ops[0].Spec.Params, want)
	}

	// The agent joins; the cluster shows the machine a moment later.
	f.agent(w, func(resource.NodeOperation) agentOutcome {
		return agentOutcome{result: map[string]string{"clusterVersion": joinVersion, "clusterName": "w-2"}}
	})
	if f.tokens[w.Metadata.ID] {
		t.Fatal("the token is still held after the claim")
	}
	w = f.reconcile(w)
	if w.Status.Phase != resource.NodeJoining {
		t.Fatalf("joined before the cluster showed it: %s", w.Status.Phase)
	}
	f.cluster.machines = append(f.cluster.machines, reconcile.ClusterNode{Name: "w-2", UID: "u2", Ready: true, Version: joinVersion,
		Addresses: []string{"10.0.0.2"}})
	w = f.reconcile(w)
	if w.Status.Phase != resource.NodeJoined || w.Status.ClusterName != "w-2" || w.Status.ClusterUID != "u2" || w.Status.Primary {
		t.Fatalf("w-2: %s, cluster name %q, primary %t", w.Status.Phase, w.Status.ClusterName, w.Status.Primary)
	}
	f.wantJoined(w, resource.ConditionTrue, reconcile.ReasonJoined)
	w = f.reconcile(w)
	wantCond(t, w, resource.NodeConditionHealthy, resource.ConditionTrue, reconcile.ReasonHealthy)
	if a = f.approve(a); !a.Status.Settled {
		t.Fatalf("join approval not settled: %+v", a.Status.Conditions)
	}
	if c := condition(a, resource.ApprovalConditionVerified); c.Status != resource.ConditionTrue {
		t.Fatalf("join approval Verified %+v", c)
	}
}

// Criterion 3 (unit): an incompatible machine is reported with each
// reason and offered no approval; a person's join is refused.
func TestNodeJoin_IncompatibleMachineIsOfferedNoApproval(t *testing.T) {
	f := newJoinFixture(t)
	f.adoptPrimary()
	rep := machineReport("old", "10.0.0.9")
	rep.Kernel, rep.InitSystem, rep.ClusterInstalled = "4.15.0-20-generic", "openrc", true
	n := f.reconcile(f.redeem("old", rep, 1<<30))
	var blocking []string
	for _, c := range n.Status.Compatibility {
		if c.Blocking {
			blocking = append(blocking, c.Code)
		}
	}
	slices.Sort(blocking)
	if want := []string{topology.CodeClusterInstalled, topology.CodeInitSystem, topology.CodeKernel, topology.CodeMemory}; !slices.Equal(blocking, want) {
		t.Fatalf("blocking findings %v, want %v", blocking, want)
	}
	if as := f.joinApprovals(n); len(as) != 0 {
		t.Fatalf("an incompatible machine was offered %d approvals", len(as))
	}

	// An Owner asks anyway: refused when it executes, nothing written.
	a, err := f.approvals.Create(context.Background(), resource.Approval{Metadata: resource.Metadata{Name: "join Node/old"},
		Spec: resource.ApprovalSpec{Action: resource.ApprovalAction{Verb: resource.ApprovalVerbJoin, Target: resource.Scope{Kind: resource.KindNode, ID: n.Metadata.ID},
			Role: resource.NodeRoleWorker, Address: "10.0.0.9"}},
		Status: resource.ApprovalStatus{Phase: resource.ApprovalApproved, RequestedAt: f.now, Decision: &resource.ApprovalDecision{ByPolicy: true, At: f.now}}})
	if err != nil {
		t.Fatal(err)
	}
	a = f.approve(a)
	if c := condition(a, resource.ApprovalConditionExecuted); a.Status.Phase != resource.ApprovalFailed || c.Reason != reconcile.ReasonRefused ||
		!strings.Contains(c.Message, "openrc") {
		t.Fatalf("phase %s, Executed %+v", a.Status.Phase, c)
	}
	if got := f.node(n); got.Status.Phase != resource.NodeRequested || len(f.ops(got)) != 0 {
		t.Fatalf("an incompatible join changed the Node: %s, ops %s", got.Status.Phase, opTypes(f.ops(got)))
	}
}

// Criterion 4 (unit): rejecting the join approval rejects the request; the
// credential is revoked, nothing is asked of any machine, the heartbeat is
// forgotten. A later pass writes nothing.
func TestNodeJoin_RejectedApprovalRejectsTheRequest(t *testing.T) {
	f := newJoinFixture(t)
	primary := f.adoptPrimary()
	n := f.reconcile(f.redeem("w-2", machineReport("w-2", "10.0.0.2"), 4<<30))
	f.decide(f.onlyApproval(n), resource.ApprovalRejected)
	n = f.reconcile(n)
	if n.Status.Phase != resource.NodeRejected {
		t.Fatalf("phase %s", n.Status.Phase)
	}
	f.wantJoined(n, resource.ConditionFalse, "Rejected")
	if !slices.Equal(f.revoked, []string{n.Metadata.ID}) {
		t.Fatalf("revoked %v", f.revoked)
	}
	if _, ok := f.hb.Last(n.Metadata.ID); ok {
		t.Fatal("the rejected Node's heartbeat is still remembered")
	}
	if len(f.ops(n)) != 0 || len(f.ops(primary)) != 1 {
		t.Fatalf("operations after a rejection: %s / %s", opTypes(f.ops(n)), opTypes(f.ops(primary)))
	}
	if again := f.reconcile(n); again.Metadata.ResourceVersion != n.Metadata.ResourceVersion || len(f.revoked) != 1 {
		t.Fatalf("a rejected Node was written again, or revoked twice: %v", f.revoked)
	}
}

// An expired join (the approval reconciler's expiry) is Rejected too, and
// its credential revoked.
func TestNodeJoin_ExpiredApprovalRejectsAndRevokes(t *testing.T) {
	f := newJoinFixture(t)
	f.adoptPrimary()
	n := f.reconcile(f.redeem("w-2", machineReport("w-2", "10.0.0.2"), 4<<30))
	a := f.onlyApproval(n)
	f.now = f.now.Add(resource.ApprovalTTL + time.Minute)
	if a = f.approve(a); a.Status.Phase != resource.ApprovalExpired {
		t.Fatalf("approval %s", a.Status.Phase)
	}
	if n = f.reconcile(n); n.Status.Phase != resource.NodeRejected || !slices.Equal(f.revoked, []string{n.Metadata.ID}) {
		t.Fatalf("phase %s, revoked %v", n.Status.Phase, f.revoked)
	}
}

// approvedWorker is w-2 approved to join, with its token made and its
// joinWorker Pending.
func (f *joinFixture) approvedWorker() (primary, w resource.Node, a resource.Approval) {
	f.t.Helper()
	primary = f.adoptPrimary()
	w = f.reconcile(f.redeem("w-2", machineReport("w-2", "10.0.0.2"), 4<<30))
	a = f.decide(f.onlyApproval(w), resource.ApprovalApproved)
	f.reconcile(w)
	f.agent(primary, func(resource.NodeOperation) agentOutcome { return agentOutcome{} })
	return primary, f.reconcile(w), a
}

// A failed join operation fails the Node, says why, and settles the
// approval as not reached.
func TestNodeJoin_FailedOperationFailsTheNode(t *testing.T) {
	f := newJoinFixture(t)
	_, w, a := f.approvedWorker()
	f.agent(w, func(resource.NodeOperation) agentOutcome { return agentOutcome{err: "the K3s install script exited 1"} })
	w = f.reconcile(w)
	if w.Status.Phase != resource.NodeFailed {
		t.Fatalf("phase %s", w.Status.Phase)
	}
	f.wantJoined(w, resource.ConditionFalse, reconcile.ReasonJoinFailed)
	if c := nodeCond(w, resource.NodeConditionJoined); !strings.Contains(c.Message, "exited 1") {
		t.Fatalf("Joined message %q", c.Message)
	}
	if a = f.approve(a); !a.Status.Settled || condition(a, resource.ApprovalConditionVerified).Reason != reconcile.ReasonNotReached {
		t.Fatalf("approval %+v", a.Status.Conditions)
	}
}

// A token lost before the claim (serendipd restarted) is asked for again,
// up to three times; then the join fails, and its Pending join with it.
func TestNodeJoin_LostTokenIsAskedForAgain(t *testing.T) {
	f := newJoinFixture(t)
	primary, w, _ := f.approvedWorker()
	delete(f.tokens, w.Metadata.ID) // the restart
	// Within the grace the token may still be on its way: no new ask.
	f.reconcile(w)
	if got := opTypes(f.ops(primary)); got != "adopt:Succeeded,issueJoinToken:Succeeded" {
		t.Fatalf("asked within the grace: %s", got)
	}
	for ask := 2; ask <= 3; ask++ {
		f.now = f.now.Add(2 * time.Minute)
		f.reconcile(w)
		if n := strings.Count(opTypes(f.ops(primary)), "issueJoinToken"); n != ask {
			t.Fatalf("token asks %d, want %d (%s)", n, ask, opTypes(f.ops(primary)))
		}
		f.agent(primary, func(resource.NodeOperation) agentOutcome { return agentOutcome{} })
		delete(f.tokens, w.Metadata.ID)
	}
	f.now = f.now.Add(2 * time.Minute)
	w = f.reconcile(w)
	if w.Status.Phase != resource.NodeFailed || opTypes(f.ops(w)) != "joinWorker:Failed" {
		t.Fatalf("after three lost tokens: %s, ops %s", w.Status.Phase, opTypes(f.ops(w)))
	}
}

// The join is verified from the cluster's side (Amendment 1): a machine
// that never shows up, or shows the wrong version, fails the join.
func TestNodeJoin_VerifiedFromTheCluster(t *testing.T) {
	for _, tc := range []struct {
		name    string
		machine *reconcile.ClusterNode
		wait    time.Duration
		want    string
	}{
		{"never shows up", nil, reconcile.JoinVerifyTimeout + time.Second, "doesn't list the machine"},
		{"not Ready", &reconcile.ClusterNode{Name: "w-2", Version: joinVersion, Addresses: []string{"10.0.0.2"}}, reconcile.JoinVerifyTimeout + time.Second, "not Ready"},
		{"another version", &reconcile.ClusterNode{Name: "w-2", Ready: true, Version: "v1.35.0+k3s1", Addresses: []string{"10.0.0.2"}}, 0, "v1.35.0+k3s1"},
		{"a control-plane member", &reconcile.ClusterNode{Name: "w-2", Ready: true, ControlPlane: true, Version: joinVersion, Addresses: []string{"10.0.0.2"}}, 0, "a control-plane member"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newJoinFixture(t)
			_, w, _ := f.approvedWorker()
			f.agent(w, func(resource.NodeOperation) agentOutcome {
				return agentOutcome{result: map[string]string{"clusterVersion": joinVersion, "clusterName": "w-2"}}
			})
			if tc.machine != nil {
				f.cluster.machines = append(f.cluster.machines, *tc.machine)
			}
			if tc.wait > 0 {
				if w = f.reconcile(w); w.Status.Phase != resource.NodeJoining {
					t.Fatalf("before the timeout: %s", w.Status.Phase)
				}
				f.now = f.now.Add(tc.wait)
			}
			w = f.reconcile(w)
			f.wantJoined(w, resource.ConditionFalse, reconcile.ReasonJoinFailed)
			if c := nodeCond(w, resource.NodeConditionJoined); w.Status.Phase != resource.NodeFailed || !strings.Contains(c.Message, tc.want) {
				t.Fatalf("phase %s, Joined %q, want it to name %q", w.Status.Phase, c.Message, tc.want)
			}
		})
	}
}

// Before the primary is adopted, a new machine can't join: it's told why
// and offered no approval yet; once the primary joins, it is.
func TestNodeJoin_WaitsForThePrimary(t *testing.T) {
	f := newJoinFixture(t)
	n := f.reconcile(f.redeem("w-2", machineReport("w-2", "10.0.0.2"), 4<<30))
	if rec := n.Status.Recommendation; rec == nil || !strings.Contains(strings.Join(rec.Reasons, " "), "no primary") || len(f.joinApprovals(n)) != 0 {
		t.Fatalf("recommendation %+v, %d approvals", rec, len(f.joinApprovals(n)))
	}
	f.adoptPrimary()
	if n = f.reconcile(n); len(f.joinApprovals(n)) != 1 {
		t.Fatalf("no approval once the primary joined: %+v", n.Status.Recommendation)
	}
}

// CheckJoin: what a plain join may and may not do.
func TestCheckJoin(t *testing.T) {
	ok := []resource.CompatibilityFinding{{Code: "os", OK: true}}
	blocked := []resource.CompatibilityFinding{{Code: "os", Blocking: true, Message: "operating system: windows"}}
	node := func(compat []resource.CompatibilityFinding, rec *resource.NodeRecommendation) resource.Node {
		return resource.Node{Metadata: resource.Metadata{Name: "m"}, Status: resource.NodeStatus{Compatibility: compat, Recommendation: rec}}
	}
	worker := &resource.NodeRecommendation{Role: resource.NodeRoleWorker}
	adoptCP := &resource.NodeRecommendation{Role: resource.NodeRoleControlPlane, Adopt: true}
	for _, tc := range []struct {
		name string
		n    resource.Node
		role resource.NodeRole
		want string // "" allowed
	}{
		{"unchecked", node(nil, nil), resource.NodeRoleWorker, "hasn't been checked"},
		{"blocking", node(blocked, worker), resource.NodeRoleWorker, "windows"},
		{"worker", node(ok, worker), resource.NodeRoleWorker, ""},
		{"control plane outside a plan", node(ok, worker), resource.NodeRoleControlPlane, "topology plan"},
		{"adopted in its role", node(ok, adoptCP), resource.NodeRoleControlPlane, ""},
		{"adopted in another role", node(ok, adoptCP), resource.NodeRoleWorker, "doesn't change its role"},
	} {
		err := reconcile.CheckJoin(tc.n, tc.role)
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: %v", tc.name, err)
		case tc.want != "" && (!errors.Is(err, reconcile.ErrJoinRefused) || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: %v, want ErrJoinRefused naming %q", tc.name, err, tc.want)
		}
	}
}

// A join that stops while its token is still to be made fails that token
// operation on the primary too, so no token is minted for it later.
func TestNodeJoin_FailingFailsThePrimarysPendingTokenOperation(t *testing.T) {
	f := newJoinFixture(t)
	primary := f.adoptPrimary()
	w := f.reconcile(f.redeem("w-2", machineReport("w-2", "10.0.0.2"), 4<<30))
	f.decide(f.onlyApproval(w), resource.ApprovalApproved)
	w = f.reconcile(w)
	// While it waits for the token, a pass writes nothing.
	if again := f.reconcile(w); again.Metadata.ResourceVersion != w.Metadata.ResourceVersion {
		t.Fatalf("a waiting join was written again: %d → %d", w.Metadata.ResourceVersion, again.Metadata.ResourceVersion)
	}
	// Its compatibility changes under it (a new report): the join stops.
	w.Status.Compatibility = []resource.CompatibilityFinding{{Code: topology.CodeDisk, Blocking: true, Message: "free disk: 1.0 GB"}}
	if _, err := f.ns.Nodes.Update(context.Background(), w); err != nil {
		t.Fatal(err)
	}
	if w = f.reconcile(w); w.Status.Phase != resource.NodeFailed {
		t.Fatalf("phase %s", w.Status.Phase)
	}
	if got := opTypes(f.ops(primary)); got != "adopt:Succeeded,issueJoinToken:Failed" {
		t.Fatalf("primary's operations %s", got)
	}
	if e := f.ops(primary)[1].Status.Error; !strings.Contains(e, "the join stopped") || !strings.Contains(e, "1.0 GB") {
		t.Fatalf("token operation's error %q", e)
	}
}

// An adoption that fails leaves no primary behind; an adopt operation
// that fails fails the join with its error.
func TestNodeJoin_FailedAdoption(t *testing.T) {
	for _, tc := range []struct {
		name    string
		machine reconcile.ClusterNode
		outcome agentOutcome
		want    string
	}{
		{"the adopt operation fails", reconcile.ClusterNode{Name: "cp-1", Ready: true, ControlPlane: true, Version: joinVersion, Addresses: []string{"10.0.0.1"}},
			agentOutcome{err: "K3s isn't installed here"}, "adopt failed: K3s isn't installed here"},
		{"the cluster shows another role", reconcile.ClusterNode{Name: "cp-1", Ready: true, ControlPlane: true, Version: joinVersion, Addresses: []string{"10.0.0.1"}},
			agentOutcome{result: map[string]string{"clusterVersion": joinVersion}}, "not a worker"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newJoinFixture(t)
			f.cluster.machines = []reconcile.ClusterNode{tc.machine}
			rep := machineReport("cp-1", "10.0.0.1")
			rep.ClusterInstalled, rep.ControlPlaneInstance, rep.ReachesPrimary = true, joinInstance, nil
			n := f.reconcile(f.redeem("cp-1", rep, 8<<30))
			a := f.onlyApproval(n)
			if tc.name == "the cluster shows another role" {
				// The cluster's role changes between the request and the
				// check (a demote by hand): asked as a worker, it's a member.
				n.Status.Recommendation.Role = resource.NodeRoleWorker
				if n, _ = f.ns.Nodes.Update(context.Background(), n); n.Metadata.ID == "" {
					t.Fatal("update")
				}
				a.Spec.Action.Role = resource.NodeRoleWorker
				if _, err := f.approvals.Update(context.Background(), a); err != nil {
					t.Fatal(err)
				}
				a = f.onlyApproval(n)
			}
			f.decide(a, resource.ApprovalApproved)
			n = f.reconcile(n)
			f.agent(n, func(resource.NodeOperation) agentOutcome { return tc.outcome })
			n = f.reconcile(n)
			f.wantJoined(n, resource.ConditionFalse, reconcile.ReasonJoinFailed)
			if c := nodeCond(n, resource.NodeConditionJoined); n.Status.Primary || !strings.Contains(c.Message, tc.want) {
				t.Fatalf("primary %t, Joined %q, want it to name %q", n.Status.Primary, c.Message, tc.want)
			}
		})
	}
}
