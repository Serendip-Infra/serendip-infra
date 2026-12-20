package reconcile_test

import (
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// storageReport is n's agent reporting whether it's set up.
func (f *planFixture) storageReport(n resource.Node, state string) {
	f.t.Helper()
	f.setNode(n, func(n *resource.Node) {
		rep := resource.NodeReport{}
		if n.Status.Report != nil {
			rep = *n.Status.Report
		}
		rep.ReplicatedStorage = state
		n.Status.Report = &rep
	})
}

// newStorageFixture is a primary and one worker, neither prepared.
func newStorageFixture(t *testing.T) *planFixture {
	t.Helper()
	f := newPlanFixture(t)
	f.setNode(f.w3, func(n *resource.Node) { n.Status.Phase = resource.NodeRejected })
	f.storageReport(f.primary, resource.ReplicatedStorageNotPrepared)
	f.storageReport(f.w2, resource.ReplicatedStorageNotPrepared)
	f.beat()
	return f
}

func (f *planFixture) proposedStorage() (resource.TopologyPlan, resource.Approval) {
	f.t.Helper()
	f.propose()
	for _, p := range f.plansOf(resource.PlanGoalReplicatedStorage) {
		if p.Status.Phase == resource.PlanProposed {
			return p, f.onlyApproval(resource.Node{Metadata: resource.Metadata{ID: p.Metadata.ID}})
		}
	}
	f.t.Fatalf("no proposed plan: %+v", f.plans())
	return resource.TopologyPlan{}, resource.Approval{}
}

func (f *planFixture) approvePlan(p resource.TopologyPlan) {
	f.t.Helper()
	p.Status.Phase = resource.PlanApproved
	if _, err := f.ns.Plans.Update(f.ctx, p); err != nil {
		f.t.Fatal(err)
	}
}

// Spec 032 T016: nothing without the package; with it, a plan for the
// machines that aren't prepared, which waits for a person, prepares each
// and isn't proposed again.
func TestReplicatedStorage_PreparesEachMachineOnce(t *testing.T) {
	f := newStorageFixture(t)
	f.propose()
	if ps := f.plans(); len(ps) != 0 {
		t.Fatalf("plans without the package: %+v", ps)
	}
	f.replicated = true
	p, a := f.proposedStorage()
	if got, want := stepsText(p, f.names()), "prepareReplicatedStorage cp-1, prepareReplicatedStorage w-2"; got != want {
		t.Fatalf("steps\n got %s\nwant %s", got, want)
	}
	if a.Status.Phase != resource.ApprovalPending || a.Status.Preview == nil || !strings.Contains(a.Status.Preview.Consequence, "No app") {
		t.Fatalf("approval %+v %+v", a.Status.Phase, a.Status.Preview)
	}
	f.propose()
	if ps := f.plans(); len(ps) != 1 {
		t.Fatalf("proposed twice: %d plans", len(ps))
	}
	if ops, _ := f.opsList(f.ctx, f.w2.Metadata.ID, resource.OpPending); len(ops) != 0 {
		t.Fatalf("an operation before a person applied the plan: %+v", ops)
	}
	f.approvePlan(p)
	if p = f.drive(p.Metadata.ID); p.Status.Phase != resource.PlanSucceeded || !strings.Contains(p.Status.Steps[1].Message, "started it") {
		t.Fatalf("plan %s: %+v", p.Status.Phase, p.Status.Steps)
	}
	f.propose()
	if ps := f.plans(); len(ps) != 1 {
		t.Fatalf("proposed again once prepared: %d plans", len(ps))
	}
	// A machine that loses its setup gets a plan of its own.
	f.storageReport(f.w2, resource.ReplicatedStorageNotPrepared)
	if p, _ = f.proposedStorage(); stepsText(p, f.names()) != "prepareReplicatedStorage w-2" {
		t.Errorf("steps %s", stepsText(p, f.names()))
	}
	// The package removed: nothing left to prepare for.
	f.replicated = false
	f.propose()
	if got := f.plan(p.Metadata.ID).Status.Phase; got != resource.PlanSuperseded {
		t.Errorf("the plan is %s after the package was removed", got)
	}
}

// An agent too old to say isn't asked: it doesn't know the operation.
func TestReplicatedStorage_OldAgentIsntAsked(t *testing.T) {
	f := newStorageFixture(t)
	f.replicated = true
	f.storageReport(f.w2, "")
	if p, _ := f.proposedStorage(); stepsText(p, f.names()) != "prepareReplicatedStorage cp-1" {
		t.Errorf("steps %s", stepsText(p, f.names()))
	}
}

// A failure stops the plan with what to do, and a new one is proposed.
func TestReplicatedStorage_FailureIsProposedAgain(t *testing.T) {
	f := newStorageFixture(t)
	f.replicated = true
	p, _ := f.proposedStorage()
	f.approvePlan(p)
	f.fail[resource.OpPrepareReplicatedStorage] = "iscsid isn't installed"
	failed := f.drive(p.Metadata.ID)
	if failed.Status.Phase != resource.PlanFailed || !strings.Contains(failed.Status.Steps[0].Message, "isn't installed") ||
		!strings.Contains(failed.Status.ClusterState, "apply a new plan") {
		t.Fatalf("plan %s: %+v, %s", failed.Status.Phase, failed.Status.Steps, failed.Status.ClusterState)
	}
	// The machine that failed goes last, so it can't block the other.
	again, _ := f.proposedStorage()
	if got, want := stepsText(again, f.names()), "prepareReplicatedStorage w-2, prepareReplicatedStorage cp-1"; again.Metadata.ID == p.Metadata.ID || got != want {
		t.Errorf("the next plan's steps\n got %s\nwant %s", got, want)
	}
}

// The step waits for the machine's own report, and gives up.
func TestReplicatedStorage_WaitsForTheReport(t *testing.T) {
	f := newStorageFixture(t)
	f.replicated, f.reportsLate, f.tick = true, true, time.Minute
	p, _ := f.proposedStorage()
	f.approvePlan(p)
	if p = f.drive(p.Metadata.ID); p.Status.Phase != resource.PlanFailed || !strings.Contains(p.Status.Steps[0].Message, "hasn't reported") {
		t.Fatalf("plan %s: %+v", p.Status.Phase, p.Status.Steps)
	}
}
