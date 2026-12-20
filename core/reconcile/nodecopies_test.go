package reconcile_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// fakeCopies is a storage package: what's left on the machine, and the calls.
type fakeCopies struct {
	move      reconcile.CopyMove
	moveErr   error
	last      []reconcile.VolumeRef
	forgotten bool
	forgetErr error
	calls     []string
}

func (c *fakeCopies) LastCopies(context.Context, string) ([]reconcile.VolumeRef, error) {
	return c.last, nil
}

func (c *fakeCopies) MoveCopies(_ context.Context, m string) (reconcile.CopyMove, error) {
	c.calls = append(c.calls, "move "+m)
	return c.move, c.moveErr
}

func (c *fakeCopies) KeepCopies(_ context.Context, m string) error {
	c.calls = append(c.calls, "keep "+m)
	return errors.New("the package is down") // never keeps a machine cordoned
}

func (c *fakeCopies) ForgetMachine(_ context.Context, m string, _ []string) (string, bool, error) {
	c.calls = append(c.calls, "forget "+m)
	return "copies are in /data", c.forgotten, c.forgetErr
}

func (c *fakeCopies) MoveHelpers(_ context.Context, m string) error {
	c.calls = append(c.calls, "helpers "+m)
	return nil
}

func (c *fakeCopies) Owns(p reconcile.PodRef) bool { return p.Namespace == "storage" }

func copyLeft(name string, last, noPlace bool) reconcile.CopyLeft {
	return reconcile.CopyLeft{VolumeRef: reconcile.VolumeRef{Volume: name, ClaimNamespace: "shop", Claim: "data", Replicated: true}, Last: last, NoPlace: noPlace}
}

func copiesFixture(t *testing.T) (*planFixture, *fakeCopies) {
	f := newPlanFixture(t)
	c := &fakeCopies{forgotten: true}
	f.withCopies(c)
	return f, c
}

func (f *planFixture) pass(n resource.Node, d time.Duration) resource.Node {
	f.t.Helper()
	f.now = f.now.Add(d)
	f.hb.Seen(n.Metadata.ID, f.now)
	f.hb.Seen(f.primary.Metadata.ID, f.now)
	return f.reconcile(n)
}

// Copies move before any pod is asked to leave, for as long as one is being
// made, and the pods then have their whole time.
func TestNodeCopies_DrainMovesThemFirst(t *testing.T) {
	f, c := copiesFixture(t)
	c.move = reconcile.CopyMove{Left: []reconcile.CopyLeft{copyLeft("pv-1", false, false)}, Moving: true}
	a := f.ask(f.w2, resource.ApprovalVerbDrain)
	n := f.reconcile(f.reconcile(f.w2))
	for range 20 { // 100 minutes
		n = f.pass(n, 5*time.Minute)
	}
	d := condition2(n.Status.Conditions, resource.NodeConditionDrained)
	if n.Status.Phase != resource.NodeDraining || d.Reason != reconcile.ReasonMovingCopies || !strings.Contains(d.Message, "pv-1 (claim shop/data)") {
		t.Fatalf("phase %s, Drained %+v", n.Status.Phase, d)
	}
	if len(f.cluster.evicted) != 0 {
		t.Fatalf("pods were asked to leave before the copies moved: %v", f.cluster.evicted)
	}
	f.wantVerified(a, resource.ConditionFalse, reconcile.ReasonWaiting)

	c.move = reconcile.CopyMove{}
	f.cluster.evictLeft = []reconcile.PodRef{{Namespace: "shop", Name: "web-1", Reason: reconcile.PodTerminating}}
	n = f.pass(n, time.Minute)
	if n.Status.Phase != resource.NodeDraining || len(f.cluster.evicted) != 1 {
		t.Fatalf("phase %s, evicted %v", n.Status.Phase, f.cluster.evicted)
	}
	f.cluster.evictLeft = nil
	n = f.pass(n, reconcile.NodeDrainTimeout-time.Minute)
	wantCond(t, n, resource.NodeConditionDrained, resource.ConditionTrue, reconcile.ReasonDrained)
	f.wantVerified(a, resource.ConditionTrue, reconcile.ReasonReached)

	// Uncordoned, it may hold copies again, and a failure of that doesn't
	// keep it cordoned.
	n = f.node(n)
	n.Spec.Schedulable = nil
	if _, err := f.ns.Nodes.Update(f.ctx, n); err != nil {
		t.Fatal(err)
	}
	f.reconcile(n)
	if m, _ := f.machine("w-2"); m.Unschedulable || c.calls[len(c.calls)-1] != "keep w-2" {
		t.Errorf("cordoned %t, calls end %v", m.Unschedulable, c.calls[len(c.calls)-1])
	}
}

// What stops a drain or lets it go on, by what's left on the machine.
func TestNodeCopies_WhatStopsADrain(t *testing.T) {
	for _, tc := range []struct {
		name string
		left []reconcile.CopyLeft
		err  error
		wait time.Duration
		want string // in the message; "" means it's drained
	}{
		{name: "the only copy, with nowhere to go", left: []reconcile.CopyLeft{copyLeft("pv-1", true, true)}, wait: 61 * time.Second, want: "that data has no other copy"},
		{name: "a copy with nowhere to go, whole elsewhere, stays", left: []reconcile.CopyLeft{copyLeft("pv-1", false, true)}},
		{name: "nothing being made for 10 minutes", left: []reconcile.CopyLeft{copyLeft("pv-1", false, false)}, wait: reconcile.CopyStallTimeout + time.Second, want: "no copy was being made"},
		{name: "the package never answers", err: errors.New("webhook down"), wait: reconcile.CopyStallTimeout + time.Second, want: "webhook down"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, c := copiesFixture(t)
			c.move.Left, c.moveErr = tc.left, tc.err
			a := f.ask(f.w2, resource.ApprovalVerbDrain)
			n := f.reconcile(f.w2)
			n = f.pass(n, tc.wait)
			d := condition2(n.Status.Conditions, resource.NodeConditionDrained)
			if n.Status.Phase != resource.NodeJoined || n.Spec.IsSchedulable() {
				t.Fatalf("phase %s, schedulable %t, Drained %+v", n.Status.Phase, n.Spec.IsSchedulable(), d)
			}
			if tc.want == "" {
				wantCond(t, n, resource.NodeConditionDrained, resource.ConditionTrue, reconcile.ReasonDrained)
				if !strings.Contains(d.Message, "pv-1 (claim shop/data): without this one they have fewer copies") {
					t.Errorf("Drained doesn't say which volume is short of a copy: %+v", d)
				}
				return
			}
			if d.Reason != reconcile.ReasonCopiesRemain || !strings.Contains(d.Message, tc.want) || len(f.cluster.evicted) != 0 {
				t.Errorf("Drained %+v, evicted %v", d, f.cluster.evicted)
			}
			f.wantVerified(a, resource.ConditionFalse, reconcile.ReasonNotReached)
		})
	}
}

// Pods the storage package's budgets hold back for a last copy are named as
// the data at risk, not as pods to delete (T002).
func TestNodeCopies_DrainStuckNamesTheData(t *testing.T) {
	f, c := copiesFixture(t)
	f.ask(f.w2, resource.ApprovalVerbDrain)
	n := f.reconcile(f.w2)
	c.last = []reconcile.VolumeRef{copyLeft("pv-1", true, true).VolumeRef}
	f.cluster.evictLeft = []reconcile.PodRef{{Namespace: "storage", Name: "manager-1", Reason: reconcile.PodDisruptionBudget}}
	n = f.reconcile(n)
	n = f.pass(n, reconcile.NodeDrainTimeout+time.Second)
	d := condition2(n.Status.Conditions, resource.NodeConditionDrained)
	if d.Reason != reconcile.ReasonCopiesRemain || !strings.Contains(d.Message, "pv-1") || strings.Contains(d.Message, "manager-1") || strings.Contains(d.Message, "delete") {
		t.Errorf("Drained %+v", d)
	}
}

// Pods held by the package's own budgets with no data at stake are the
// package's to move (T017, live: a node with its one attacher never drained).
// Another app's budget is respected.
func TestNodeCopies_HelpersAreMoved(t *testing.T) {
	f, c := copiesFixture(t)
	f.ask(f.w2, resource.ApprovalVerbDrain)
	f.cluster.evictLeft = []reconcile.PodRef{{Namespace: "shop", Name: "web-1", Reason: reconcile.PodDisruptionBudget}}
	n := f.reconcile(f.reconcile(f.w2))
	if slices.Contains(c.calls, "helpers w-2") {
		t.Error("an app's budget was taken for the package's")
	}
	f.cluster.evictLeft = []reconcile.PodRef{{Namespace: "storage", Name: "helper-1", Reason: reconcile.PodDisruptionBudget}}
	n = f.reconcile(n)
	if !slices.Contains(c.calls, "helpers w-2") {
		t.Errorf("calls %v", c.calls)
	}
	f.cluster.evictLeft = nil
	wantCond(t, f.reconcile(n), resource.NodeConditionDrained, resource.ConditionTrue, reconcile.ReasonDrained)
}

// A removal: copies, pods, uninstall, record, then the package forgets the
// machine, and the end says what's left on its disk.
func TestNodeCopies_Remove(t *testing.T) {
	f, c := copiesFixture(t)
	c.move = reconcile.CopyMove{Left: []reconcile.CopyLeft{copyLeft("pv-1", false, false)}, Moving: true}
	a := f.ask(f.w2, resource.ApprovalVerbRemove)
	n := f.reconcile(f.reconcile(f.w2))
	for range 10 { // past NodeRemoveTimeout, which doesn't count the move
		n = f.pass(n, 5*time.Minute)
	}
	if n.Status.Phase != resource.NodeRemoving || len(f.cluster.evicted) != 0 {
		t.Fatalf("phase %s, evicted %v", n.Status.Phase, f.cluster.evicted)
	}
	c.move, c.forgotten = reconcile.CopyMove{}, false
	n = f.pass(n, time.Minute) // drained, the uninstall asked for
	f.agent(n, f.outcome)
	n = f.reconcile(n) // the record goes
	if slices.Contains(c.calls, "forget w-2") {
		t.Error("forgotten while the cluster still had it")
	}
	n = f.reconcile(n)
	if r := condition2(n.Status.Conditions, resource.NodeConditionRemoved); n.Status.Phase != resource.NodeRemoving || !strings.Contains(r.Message, "forgetting") {
		t.Fatalf("phase %s, Removed %+v", n.Status.Phase, r)
	}
	c.forgotten = true
	n = f.reconcile(n)
	if r := condition2(n.Status.Conditions, resource.NodeConditionRemoved); n.Status.Phase != resource.NodeRemoved || !strings.Contains(r.Message, "copies are in /data") {
		t.Fatalf("phase %s, Removed %+v", n.Status.Phase, r)
	}
	f.wantVerified(a, resource.ConditionTrue, reconcile.ReasonReached)
}

// A package that won't forget the machine doesn't fail a removal that's
// done: the end says so.
func TestNodeCopies_ForgettingIsBounded(t *testing.T) {
	f, c := copiesFixture(t)
	c.forgotten, c.forgetErr = false, errors.New("webhook down")
	f.ask(f.w2, resource.ApprovalVerbRemove)
	n := f.reconcile(f.reconcile(f.w2))
	f.agent(n, f.outcome)
	n = f.reconcile(n) // the record goes
	n = f.pass(n, reconcile.NodeRemoveTimeout-5*time.Minute)
	if r := condition2(n.Status.Conditions, resource.NodeConditionRemoved); n.Status.Phase != resource.NodeRemoved || !strings.Contains(r.Message, "still lists it, and goes on trying to forget it (webhook down)") {
		t.Fatalf("phase %s, Removed %+v", n.Status.Phase, r)
	}
}

// A last copy blocks the removal until it's acknowledged; then the
// package's own held pods don't.
func TestNodeCopies_RemoveWithALastCopy(t *testing.T) {
	f, c := copiesFixture(t)
	c.move.Left = []reconcile.CopyLeft{copyLeft("pv-1", true, true)}
	c.last = []reconcile.VolumeRef{c.move.Left[0].VolumeRef}
	held := []reconcile.PodRef{{Namespace: "storage", Name: "manager-1", Reason: reconcile.PodDisruptionBudget}}
	f.cluster.evictLeft = held
	a := f.ask(f.w2, resource.ApprovalVerbRemove)
	n := f.reconcile(f.reconcile(f.w2))
	if n.Status.Phase != resource.NodeRemoving {
		t.Fatalf("stopped at once, when another machine may only be restarting: %s", n.Status.Phase)
	}
	n = f.pass(n, 61*time.Second)
	if r := condition2(n.Status.Conditions, resource.NodeConditionRemoved); n.Status.Phase != resource.NodeJoined || n.Spec.Remove ||
		r.Reason != reconcile.ReasonRemoveFailed || !strings.Contains(r.Message, "pv-1") || !strings.Contains(r.Message, "acknowledgeVolumes") {
		t.Fatalf("phase %s, Removed %+v", n.Status.Phase, r)
	}
	f.wantVerified(a, resource.ConditionFalse, reconcile.ReasonNotReached)

	f.now = f.now.Add(time.Minute)
	f.hb.Seen(n.Metadata.ID, f.now)
	f.ask(n, resource.ApprovalVerbRemove, "pv-1")
	n = f.reconcile(f.reconcile(n))
	if ops := f.ops(n); n.Status.Phase != resource.NodeRemoving || len(ops) == 0 || ops[len(ops)-1].Spec.Type != resource.OpLeave {
		t.Fatalf("an acknowledged removal: phase %s, ops %s, %+v", n.Status.Phase, opTypes(ops), n.Status.Conditions)
	}
}

// Another machine lost while the pods left makes this one's copy the last:
// the removal stops before the uninstall.
func TestNodeCopies_RecheckedBeforeTheUninstall(t *testing.T) {
	f, _ := copiesFixture(t)
	f.ask(f.w2, resource.ApprovalVerbRemove)
	n := f.reconcile(f.w2)
	f.volumes[n.Metadata.ID] = []string{"pv-1"}
	n = f.reconcile(n)
	if len(f.cluster.deleted) != 0 || n.Status.Phase != resource.NodeJoined {
		t.Fatalf("phase %s, deleted %v", n.Status.Phase, f.cluster.deleted)
	}
	for _, op := range f.ops(n) {
		if op.Spec.Type == resource.OpLeave {
			t.Error("the uninstall was asked for")
		}
	}
}

func TestCheckRemove_SaysWhichKind(t *testing.T) {
	n := resource.Node{Metadata: resource.Metadata{Name: "w"}}
	vols := func(context.Context, string) ([]reconcile.VolumeRef, error) {
		return []reconcile.VolumeRef{{Volume: "pv-local"}, {Volume: "pv-copy", Replicated: true}}, nil
	}
	err := reconcile.CheckRemove(t.Context(), n, []string{"pv-local"}, vols)
	if !errors.Is(err, reconcile.ErrRemoveRefused) || strings.Contains(err.Error(), "pv-local") || !strings.Contains(err.Error(), "only usable copy") {
		t.Errorf("%v", err)
	}
	if err := reconcile.CheckRemove(t.Context(), n, []string{"pv-local", "pv-copy"}, vols); err != nil {
		t.Errorf("both acknowledged: %v", err)
	}
}
