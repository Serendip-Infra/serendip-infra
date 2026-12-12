package reconcile_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// migratedSettings is what a member's agent reports after turning the
// bundled ingress controller off (adoptPrimary's, plus the disable).
const migratedSettings = "cni=cilium disable=bundled secrets-encryption=true"

var bundledParts = []string{"Deployment kube-system/bundled", "InstallRecord kube-system/bundled"}

// newIngressFixture is the plan fixture without the third machine: the
// primary and one joined worker. The bundled ingress controller is
// present, and the Node reconciler has seen it.
func newIngressFixture(t *testing.T) *planFixture {
	t.Helper()
	f := newPlanFixture(t)
	f.setNode(f.w3, func(n *resource.Node) { n.Status.Phase = resource.NodeRejected })
	f.cluster.bundled = reconcile.BundledIngress{Present: true, Parts: bundledParts}
	f.beat()
	return f
}

// plansOf are the plans of one goal.
func (f *planFixture) plansOf(g resource.PlanGoal) []resource.TopologyPlan {
	return slices.DeleteFunc(f.plans(), func(p resource.TopologyPlan) bool { return p.Spec.Goal != g })
}

func (f *planFixture) proposedIngress() (resource.TopologyPlan, resource.Approval) {
	f.t.Helper()
	f.propose()
	ps := f.plansOf(resource.PlanGoalRemoveBundledIngress)
	if len(ps) != 1 || ps[0].Status.Phase != resource.PlanProposed {
		f.t.Fatalf("removal plans %+v", ps)
	}
	return ps[0], f.onlyApproval(resource.Node{Metadata: resource.Metadata{ID: ps[0].Metadata.ID}})
}

func stepsText(p resource.TopologyPlan, names map[string]string) string {
	var out []string
	for _, s := range p.Spec.Steps {
		out = append(out, strings.TrimSpace(string(s.Action)+" "+names[s.NodeID]))
	}
	return strings.Join(out, ", ")
}

func (f *planFixture) names() map[string]string {
	all, err := f.ns.Nodes.List(context.Background(), store.ListOptions{})
	if err != nil {
		f.t.Fatal(err)
	}
	out := map[string]string{}
	for _, n := range all {
		out[n.Metadata.ID] = n.Metadata.Name
	}
	return out
}

// Criteria 2-5 at unit level, on one machine: the primary's condition
// from the cluster, the plan proposed with its apply approval, run, and
// the controller gone; the primary's reported settings follow it.
func TestBundledIngress_RemovedOnOneMachine(t *testing.T) {
	f := newPlanFixture(t)
	f.setNode(f.w3, func(n *resource.Node) { n.Status.Phase = resource.NodeRejected })
	f.beat()
	// Absent: a False condition on the primary, and no plan.
	if c := condition2(f.node(f.primary).Status.Conditions, resource.NodeConditionBundledIngress); c.Status != resource.ConditionFalse ||
		c.Reason != reconcile.ReasonBundledIngressAbsent {
		t.Fatalf("absent: %+v", c)
	}
	f.propose()
	if ps := f.plans(); len(ps) != 0 {
		t.Fatalf("plans with no bundled controller: %+v", ps)
	}

	f.cluster.bundled = reconcile.BundledIngress{Present: true, Parts: bundledParts}
	f.beat()
	c := condition2(f.node(f.primary).Status.Conditions, resource.NodeConditionBundledIngress)
	if c.Status != resource.ConditionTrue || c.Reason != reconcile.ReasonBundledIngressPresent ||
		!strings.Contains(c.Message, "InstallRecord kube-system/bundled") || !strings.Contains(c.Message, "removeBundledIngress") {
		t.Fatalf("present: %+v", c)
	}
	if c := condition2(f.node(f.w2).Status.Conditions, resource.NodeConditionBundledIngress); c.Type != "" {
		t.Fatalf("a worker has the condition: %+v", c)
	}

	p, a := f.proposedIngress()
	if got, want := stepsText(p, f.names()), "snapshotObjects, claimDefinitions, disableBundledIngress cp-1, compareObjects, finalCheck"; got != want {
		t.Fatalf("steps\n got %s\nwant %s", got, want)
	}
	if a.Spec.Action.Verb != resource.ApprovalVerbApply || a.Status.Phase != resource.ApprovalPending || a.Status.Preview == nil ||
		a.Status.Preview.Steps != 5 || !strings.Contains(a.Status.Preview.Consequence, "takes no copy") {
		t.Fatalf("apply approval %+v %+v", a.Spec, a.Status.Preview)
	}
	// No count read (0): the definitions are named, not counted.
	if c := a.Status.Preview.Consequence; !strings.HasPrefix(c, "the cluster service restarts on cp-1 (the primary), one at a time") ||
		!strings.Contains(c, ". The gateway definitions and every gateway and route are kept") {
		t.Errorf("preview %q", c)
	}
	if c := condition2(f.node(f.primary).Status.Conditions, resource.NodeConditionBundledIngress); !strings.Contains(c.Message, "after a failure a new one is proposed") {
		t.Errorf("condition %q", c.Message)
	}
	f.propose()
	if ps := f.plans(); len(ps) != 1 || ps[0].Metadata.ResourceVersion != p.Metadata.ResourceVersion {
		t.Fatalf("a second planner pass changed the plans: %+v", ps)
	}

	f.decide(a, resource.ApprovalApproved)
	if p = f.drive(p.Metadata.ID); p.Status.Phase != resource.PlanSucceeded {
		t.Fatalf("plan %s: %+v", p.Status.Phase, p.Status.Steps)
	}
	msgs := []string{"objects counted", "0 gateway definitions changed", "cp-1 is Ready again; its settings: " + migratedSettings,
		"all 3 objects", "no part of the bundled ingress controller left"}
	for i, want := range msgs {
		if !strings.Contains(p.Status.Steps[i].Message, want) {
			t.Errorf("step %d: %q, want %q", i+1, p.Status.Steps[i].Message, want)
		}
	}
	if f.cluster.claims != 2 { // the step, then the final check's
		t.Errorf("claims %d, want 2", f.cluster.claims)
	}
	if ops := f.ops(f.w2); slices.ContainsFunc(ops, func(op resource.NodeOperation) bool { return op.Spec.Type == resource.OpDisableBundledIngress }) {
		t.Errorf("a worker was asked: %s", opTypes(ops))
	}
	if c := condition2(f.node(f.primary).Status.Conditions, resource.NodeConditionBundledIngress); c.Status != resource.ConditionFalse {
		t.Errorf("after the plan: %+v", c)
	}
	f.propose()
	if ps := f.plans(); len(ps) != 1 {
		t.Fatalf("proposed again after it succeeded: %d plans", len(ps))
	}
}

// Decision 3's guard, decision 6, then three members: the removal and an
// HA plan proposed together, both approved, run one at a time; the HA
// plan's server join carries the primary's migrated settings; later, with
// three members, each is a step, the primary last.
func TestBundledIngress_OnePlanAtATimeThenThreeMembers(t *testing.T) {
	f := newPlanFixture(t)
	f.cluster.bundled = reconcile.BundledIngress{Present: true, Parts: bundledParts}
	f.beat()
	ha, haApproval := f.proposedHA2()
	rm, rmApproval := f.proposedIngress()
	f.decide(rmApproval, resource.ApprovalApproved)
	f.decide(haApproval, resource.ApprovalApproved)
	if rm = f.drivePassOnly(rm.Metadata.ID); rm.Status.Phase != resource.PlanRunning {
		t.Fatalf("the removal didn't start: %s", rm.Status.Phase)
	}
	if ha = f.drivePassOnly(ha.Metadata.ID); ha.Status.Phase != resource.PlanApproved {
		t.Fatalf("the HA plan ran beside another: %s", ha.Status.Phase)
	}
	if rm = f.drive(rm.Metadata.ID); rm.Status.Phase != resource.PlanSucceeded {
		t.Fatalf("removal %s: %+v", rm.Status.Phase, rm.Status.Steps)
	}
	if ha = f.drive(ha.Metadata.ID); ha.Status.Phase != resource.PlanSucceeded {
		t.Fatalf("HA %s: %+v", ha.Status.Phase, ha.Status.Steps)
	}
	join, ok := lastOfType(f.ops(f.w3), resource.OpJoinServer)
	if !ok || join.Spec.Params["settings"] != migratedSettings {
		t.Fatalf("the server join's settings %q, want the migrated %q", join.Spec.Params["settings"], migratedSettings)
	}

	// The controller back (a person re-enabled it): three members now.
	f.cluster.bundled = reconcile.BundledIngress{Present: true, Parts: bundledParts, Definitions: 8}
	f.beat()
	p, a := f.proposedIngress2(2)
	// Criterion 4: the preview names each server in turn and counts
	// what's kept (T008's F2).
	if c := a.Status.Preview.Consequence; !strings.Contains(c, "restarts on w-2, then w-3, then cp-1 (the primary), one at a time") ||
		!strings.Contains(c, "The 8 gateway definitions and every gateway and route are kept") {
		t.Errorf("preview %q", c)
	}
	if got, want := stepsText(p, f.names()),
		"snapshotObjects, claimDefinitions, disableBundledIngress w-2, disableBundledIngress w-3, disableBundledIngress cp-1, compareObjects, finalCheck"; got != want {
		t.Fatalf("steps\n got %s\nwant %s", got, want)
	}
	f.decide(a, resource.ApprovalApproved)
	if p = f.drive(p.Metadata.ID); p.Status.Phase != resource.PlanSucceeded {
		t.Fatalf("plan %s: %+v", p.Status.Phase, p.Status.Steps)
	}
	if !strings.Contains(p.Status.Steps[6].Message, "3 members") || !strings.Contains(p.Status.Steps[6].Message, "settings the primary's") {
		t.Errorf("final check: %q", p.Status.Steps[6].Message)
	}
}

// proposedHA2 is w-3's HA plan beside other plans.
func (f *planFixture) proposedHA2() (resource.TopologyPlan, resource.Approval) {
	f.t.Helper()
	f.w3 = f.reconcile(f.w3)
	f.propose()
	ps := f.plansOf(resource.PlanGoalHA)
	if len(ps) != 1 || ps[0].Status.Phase != resource.PlanProposed {
		f.t.Fatalf("HA plans %+v", ps)
	}
	return ps[0], f.onlyApproval(resource.Node{Metadata: resource.Metadata{ID: ps[0].Metadata.ID}})
}

// proposedIngress2 is the proposed removal plan when earlier ones exist.
func (f *planFixture) proposedIngress2(earlier int) (resource.TopologyPlan, resource.Approval) {
	f.t.Helper()
	f.propose()
	ps := slices.DeleteFunc(f.plansOf(resource.PlanGoalRemoveBundledIngress), func(p resource.TopologyPlan) bool {
		return p.Status.Phase != resource.PlanProposed
	})
	if len(ps) != 1 || len(f.plansOf(resource.PlanGoalRemoveBundledIngress)) != earlier {
		f.t.Fatalf("removal plans %+v", f.plansOf(resource.PlanGoalRemoveBundledIngress))
	}
	return ps[0], f.onlyApproval(resource.Node{Metadata: resource.Metadata{ID: ps[0].Metadata.ID}})
}

func lastOfType(ops []resource.NodeOperation, t resource.NodeOperationType) (resource.NodeOperation, bool) {
	for _, op := range slices.Backward(ops) {
		if op.Spec.Type == t {
			return op, true
		}
	}
	return resource.NodeOperation{}, false
}

// A failure at each step stops the plan there, with the cluster's state;
// a new plan is proposed while the controller is still there (plan
// Amendment 1, T008's F1: the failure says to apply one), and it waits
// for a person like the first.
func TestBundledIngress_AFailureStopsThePlanAtItsStep(t *testing.T) {
	for _, tc := range []struct {
		step   int
		inject func(f *planFixture)
		want   string
		state  string
	}{
		{1, func(f *planFixture) {
			f.cluster.objectErr = errors.New("the cluster's API timed out")
			f.runnerPass()
			f.now = f.now.Add(reconcile.PlanStepTimeout + time.Second)
		}, "the cluster's API timed out", "nothing changed"},
		{2, func(f *planFixture) {
			f.cluster.claimErr = errors.New("forbidden")
			f.runnerPass()
			f.runnerPass()
			f.now = f.now.Add(reconcile.PlanStepTimeout + time.Second)
		}, "forbidden", "ownership marks"},
		{3, func(f *planFixture) {
			f.fail[resource.OpDisableBundledIngress] = "the cluster service didn't come back"
		}, "the cluster service didn't come back", "check that it's Ready"},
		{4, func(f *planFixture) { f.dropOnDisable = true }, "Namespace /shop", "made again by hand"},
		{5, func(f *planFixture) { f.ingressStays = true }, "uninstall hasn't finished", "final check"},
	} {
		t.Run(fmt.Sprintf("step %d", tc.step), func(t *testing.T) {
			f := newIngressFixture(t)
			p, a := f.proposedIngress()
			f.decide(a, resource.ApprovalApproved)
			if tc.step <= 2 {
				f.drivePassOnly(p.Metadata.ID) // Running, step 1
				if tc.step == 2 {
					f.runnerPass() // step 1 done
				}
				tc.inject(f)
			} else {
				tc.inject(f)
			}
			if tc.step == 5 {
				for range 80 {
					if p = f.drivePassOnly(p.Metadata.ID); p.Status.Current == 5 {
						break
					}
					f.agent(f.primary, f.outcome)
					f.beat()
				}
				if p = f.drivePassOnly(p.Metadata.ID); p.Status.Phase != resource.PlanRunning || !strings.Contains(p.Status.Steps[4].Message, "checking") {
					t.Fatalf("the final check didn't wait: %s %+v", p.Status.Phase, p.Status.Steps[4])
				}
				f.now = f.now.Add(reconcile.PlanStepTimeout + time.Second)
			}
			p = f.drive(p.Metadata.ID)
			if p.Status.Phase != resource.PlanFailed || p.Status.Current != tc.step {
				t.Fatalf("plan %s at step %d, want Failed at %d: %+v", p.Status.Phase, p.Status.Current, tc.step, p.Status.Steps)
			}
			if r := p.Status.Steps[tc.step-1]; r.Phase != resource.StepFailed || !strings.Contains(r.Message, tc.want) {
				t.Errorf("step %d: %+v, want %q", tc.step, r, tc.want)
			}
			if !strings.Contains(p.Status.ClusterState, tc.state) {
				t.Errorf("cluster state %q, want %q", p.Status.ClusterState, tc.state)
			}
			f.cluster.objectErr, f.cluster.claimErr = nil, nil
			f.cluster.bundled = reconcile.BundledIngress{Present: true, Parts: bundledParts}
			f.beat()
			f.propose()
			ps := f.plans()
			if len(ps) != 2 || ps[1].Status.Phase != resource.PlanProposed || ps[1].Metadata.ID == p.Metadata.ID {
				t.Fatalf("after the failure, plans %+v; want the failed one and a new proposed one", ps)
			}
			if a := f.onlyApproval(resource.Node{Metadata: resource.Metadata{ID: ps[1].Metadata.ID}}); a.Status.Phase != resource.ApprovalPending {
				t.Errorf("the new plan's approval is %s, want Pending", a.Status.Phase)
			}
		})
	}
}

// The runner checks the Node's role before asking: a plan naming a worker
// (not one the planner makes) stops without asking it.
func TestBundledIngress_RunnerRefusesAWorker(t *testing.T) {
	f := newIngressFixture(t)
	p, a := f.proposedIngress()
	p.Spec.Steps[2].NodeID = f.w2.Metadata.ID
	f.decide(a, resource.ApprovalRejected)
	p.Status.Phase = resource.PlanApproved
	if _, err := f.ns.Plans.Update(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	p = f.drive(p.Metadata.ID)
	if p.Status.Phase != resource.PlanFailed || p.Status.Current != 3 || !strings.Contains(p.Status.Steps[2].Message, "not a joined control-plane member") {
		t.Fatalf("plan %s at %d: %+v", p.Status.Phase, p.Status.Current, p.Status.Steps)
	}
	if ops := f.ops(f.w2); slices.ContainsFunc(ops, func(op resource.NodeOperation) bool { return op.Spec.Type == resource.OpDisableBundledIngress }) {
		t.Errorf("the worker was asked: %s", opTypes(ops))
	}
}
