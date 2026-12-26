package reconcile_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// nodeAlerts is the alert fixture with Node records and a switchable
// observability package (spec 031 T022).
type nodeAlerts struct {
	*alertFixture
	nodes     store.Store[resource.NodeSpec, resource.NodeStatus]
	installed bool
}

func newNodeAlerts(t *testing.T, withNodes bool) *nodeAlerts {
	t.Helper()
	f := &nodeAlerts{alertFixture: newAlertFixture(t), installed: true}
	f.nodes = sqlite.NewNodeStores(f.db, nil).Nodes
	if withNodes {
		f.stores.Nodes = f.nodes
	}
	f.e, f.d = reconcile.NewAlertEvaluator(reconcile.AlertEvaluatorOptions{
		Stores: f.stores, Provider: f.provider,
		Installed: func(context.Context) (bool, error) { return f.installed, nil },
		Now:       func() time.Time { return f.now },
	}, reconcile.DeliveryOptions{Notifier: f.notifier, ConsoleURL: func() string { return "http://localhost:8080" }})
	return f
}

func (f *nodeAlerts) node(name string, phase resource.NodePhase) string {
	f.t.Helper()
	n := mustV(f.nodes.Create(f.ctx, resource.Node{Metadata: resource.Metadata{Name: name},
		Spec:   resource.NodeSpec{Role: resource.NodeRoleWorker, Address: "10.0.0.9"},
		Status: resource.NodeStatus{Phase: phase}}))
	f.health(n.Metadata.ID, resource.ConditionTrue)
	return n.Metadata.ID
}

// health sets the Node's Healthy condition, changed now.
func (f *nodeAlerts) health(id string, s resource.ConditionStatus) {
	f.t.Helper()
	f.edit(id, func(n *resource.Node) {
		n.Status.Conditions = []resource.Condition{{Type: resource.NodeConditionHealthy, Status: s, Reason: "Test", LastTransitionTime: f.now}}
	})
}

func (f *nodeAlerts) edit(id string, mutate func(*resource.Node)) {
	f.t.Helper()
	n := mustV(f.nodes.Get(f.ctx, id))
	mutate(&n)
	mustV(f.nodes.Update(f.ctx, n))
}

func (f *nodeAlerts) nodeRule(name, nodeID string, minutes int) resource.AlertRule {
	f.t.Helper()
	return mustV(f.rules.Create(f.ctx, resource.AlertRule{
		Metadata: resource.Metadata{Name: name},
		Spec: resource.AlertRuleSpec{Severity: resource.SeverityCritical, Summary: name + ": a machine is unhealthy", ChannelIDs: []string{f.channel},
			Condition: resource.AlertCondition{Type: resource.ConditionTypeNodeHealth, NodeHealth: &resource.NodeHealthCondition{NodeID: nodeID, ForMinutes: minutes}}},
	}))
}

func (f *nodeAlerts) evaluating(ruleID string) *resource.Condition {
	return findCond(f.ruleNow(ruleID).Status.Conditions, resource.AlertRuleConditionEvaluating)
}

func TestNodeHealth_FiresAfterDurationResolvesOnRecovery(t *testing.T) {
	f := newNodeAlerts(t, true)
	n1 := f.node("n1", resource.NodeJoined)
	r := f.nodeRule("machines", n1, 3)

	f.tick(0) // sees the rule; its first evaluation is spread by the jitter
	f.tick(time.Minute)
	if got := f.alertsOf(r.Metadata.ID); len(got) != 0 {
		t.Fatalf("healthy Node: %+v", got)
	}
	if c := f.evaluating(r.Metadata.ID); c == nil || c.Status != resource.ConditionTrue {
		t.Fatalf("Evaluating = %+v, want True", c)
	}

	f.health(n1, resource.ConditionFalse)
	f.tick(time.Minute)
	f.tick(time.Minute) // 2 min unhealthy: not yet
	if got := f.alertsOf(r.Metadata.ID); len(got) != 0 {
		t.Fatalf("fired before its 3 minutes: %+v", got)
	}
	f.tick(time.Minute) // 3 min
	got := f.alertsOf(r.Metadata.ID)
	if len(got) != 1 || got[0].Status.State != resource.AlertFiring || got[0].Status.Value != 3 || got[0].Status.Threshold != 3 {
		t.Fatalf("after 3 minutes: %+v", got)
	}
	a := got[0]
	if a.Spec.NodeID != n1 || a.Spec.ComponentID != "" || a.Spec.EnvironmentID != "" ||
		a.Spec.Fingerprint != resource.NodeAlertFingerprint(r.Metadata.ID, n1) {
		t.Fatalf("spec = %+v", a.Spec)
	}

	// The notification names the Node.
	f.d.Resume(f.ctx)
	f.d.Pass(f.ctx)
	if f.notifier.count() != 1 || !strings.HasPrefix(f.notifier.sent[0].Detail, "Node n1: Unhealthy for 3 min (alerts after 3 min)") {
		t.Fatalf("sent = %+v", f.notifier.sent)
	}

	f.health(n1, resource.ConditionTrue)
	f.tick(time.Minute)
	a = mustV(f.alerts.Get(f.ctx, a.Metadata.ID))
	if a.Status.State != resource.AlertResolved || a.Status.ResolvedReason != resource.ResolvedClear {
		t.Fatalf("after recovery: %+v", a.Status)
	}
	f.d.Pass(f.ctx)
	if f.notifier.count() != 2 || !strings.HasPrefix(f.notifier.sent[1].Detail, "Node n1: Healthy again after") {
		t.Fatalf("sent = %+v", f.notifier.sent)
	}
}

// Node rules read the Node records: they fire with the observability
// package removed, and never query it.
func TestNodeHealth_WorksWithObservabilityOff(t *testing.T) {
	f := newNodeAlerts(t, true)
	f.installed = false
	web := f.component("web")
	cpu := f.rule("cpu", web, f.channel)
	n1 := f.node("n1", resource.NodeJoined)
	r := f.nodeRule("machines", n1, 1)
	f.health(n1, resource.ConditionFalse)

	f.tick(0)
	f.tick(time.Minute)
	if got := f.alertsOf(r.Metadata.ID); len(got) != 1 || got[0].Status.State != resource.AlertFiring {
		t.Fatalf("node rule without observability: %+v", got)
	}
	if c := f.evaluating(cpu.Metadata.ID); c == nil || c.Reason != resource.ReasonPackageNotReady {
		t.Fatalf("metric rule Evaluating = %+v, want PackageNotReady", c)
	}
	if n := f.provider.calls.Load(); n != 0 {
		t.Fatalf("observability queried %d times", n)
	}
	// A tick later the Alert is still firing: the package's removal
	// resolves only the rules that read it.
	f.tick(time.Minute)
	if got := f.alertsOf(r.Metadata.ID); len(got) != 1 || got[0].Status.State != resource.AlertFiring {
		t.Fatalf("resolved by the package's removal: %+v", got)
	}
}

// With no Node named, every Node in the cluster is watched, one Alert
// each; a Node that leaves resolves its Alert as nodeGone.
func TestNodeHealth_AnyNode(t *testing.T) {
	f := newNodeAlerts(t, true)
	n1 := f.node("n1", resource.NodeJoined)
	n2 := f.node("n2", resource.NodeDraining)
	n3 := f.node("n3", resource.NodeRequested)
	r := f.nodeRule("machines", "", 2)
	for _, id := range []string{n1, n2, n3} {
		f.health(id, resource.ConditionFalse)
	}
	f.tick(0)
	f.tick(2 * time.Minute)
	got := f.alertsOf(r.Metadata.ID)
	firing := map[string]bool{}
	for _, a := range got {
		firing[a.Spec.NodeID] = a.Status.State == resource.AlertFiring
	}
	if len(got) != 2 || !firing[n1] || !firing[n2] {
		t.Fatalf("alerts = %+v, want n1 and n2 firing (n3 isn't joined)", got)
	}

	f.edit(n2, func(n *resource.Node) { n.Status.Phase = resource.NodeRemoving })
	f.tick(time.Minute)
	for _, a := range f.alertsOf(r.Metadata.ID) {
		switch a.Spec.NodeID {
		case n1:
			if a.Status.State != resource.AlertFiring {
				t.Errorf("n1: %+v", a.Status)
			}
		case n2:
			if a.Status.State != resource.AlertResolved || a.Status.ResolvedReason != resource.ResolvedNodeGone {
				t.Errorf("n2 leaving: %+v", a.Status)
			}
		}
	}
	// The rule's value is the longest-unhealthy Node's minutes.
	f.tick(time.Minute) // a flush is due
	if v := f.ruleNow(r.Metadata.ID).Status.LastValue; v == nil || *v != 4 {
		t.Errorf("lastValue = %v, want 4", v)
	}
}

func TestNodeHealth_NothingToWatch(t *testing.T) {
	f := newNodeAlerts(t, true)
	n1 := f.node("n1", resource.NodeJoined)
	named := f.nodeRule("one", n1, 1)
	joining := f.nodeRule("joining", f.node("n2", resource.NodeJoining), 1)
	f.health(n1, resource.ConditionFalse)
	f.tick(0)
	f.tick(time.Minute)
	if got := f.alertsOf(named.Metadata.ID); len(got) != 1 {
		t.Fatalf("alerts = %+v", got)
	}
	if c := f.evaluating(joining.Metadata.ID); c == nil || c.Reason != resource.ReasonNotJoined {
		t.Fatalf("joining Node: Evaluating = %+v, want NotJoined", c)
	}

	// The Node's record goes: the rule says so, and its Alert resolves.
	approved := store.WithApproval(f.ctx, store.ApprovalIntent{Approval: resource.Approval{
		Spec:   resource.ApprovalSpec{Action: resource.ApprovalAction{Verb: resource.ApprovalVerbDelete, Target: resource.Scope{Kind: resource.KindNode, ID: n1}}},
		Status: resource.ApprovalStatus{Phase: resource.ApprovalApproved},
	}})
	if err := f.nodes.Delete(approved, n1, false); err != nil {
		t.Fatal(err)
	}
	f.tick(time.Minute)
	if c := f.evaluating(named.Metadata.ID); c == nil || c.Reason != resource.ReasonNodeGone {
		t.Fatalf("Evaluating = %+v, want NodeGone", c)
	}
	if a := f.alertsOf(named.Metadata.ID)[0]; a.Status.State != resource.AlertResolved || a.Status.ResolvedReason != resource.ResolvedNodeGone {
		t.Fatalf("alert = %+v", a.Status)
	}

	// Any Node, with none in the cluster.
	anyRule := f.nodeRule("any", "", 1)
	f.tick(0)
	f.tick(time.Minute)
	if c := f.evaluating(anyRule.Metadata.ID); c == nil || c.Reason != resource.ReasonNotJoined {
		t.Fatalf("no Nodes: Evaluating = %+v, want NotJoined", c)
	}
}

func TestNodeHealth_RefusedWithoutNodeStore(t *testing.T) {
	f := newNodeAlerts(t, false)
	r := f.nodeRule("machines", "", 1)
	f.tick(0)
	f.tick(time.Minute)
	if c := f.evaluating(r.Metadata.ID); c == nil || c.Reason != resource.ReasonConditionRefused {
		t.Fatalf("Evaluating = %+v, want ConditionRefused", c)
	}
}

// Healthy Unknown is no data: a firing Alert stays firing, and the rule
// says NoData.
func TestNodeHealth_UnknownKeepsFiring(t *testing.T) {
	f := newNodeAlerts(t, true)
	n1 := f.node("n1", resource.NodeJoined)
	r := f.nodeRule("machines", n1, 1)
	f.health(n1, resource.ConditionFalse)
	f.tick(0)
	f.tick(time.Minute)
	if got := f.alertsOf(r.Metadata.ID); len(got) != 1 || got[0].Status.State != resource.AlertFiring {
		t.Fatalf("alerts = %+v", got)
	}
	f.health(n1, resource.ConditionUnknown)
	f.tick(time.Minute)
	if got := f.alertsOf(r.Metadata.ID); len(got) != 1 || got[0].Status.State != resource.AlertFiring {
		t.Fatalf("Unknown resolved it: %+v", got)
	}
	if c := f.evaluating(r.Metadata.ID); c == nil || c.Reason != resource.ReasonNoData {
		t.Fatalf("Evaluating = %+v, want NoData", c)
	}
}
