package reconcile_test

import (
	"context"
	"slices"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// After a platform restore the app's Volume names storage that stayed with
// the old cluster, and the app hasn't run on the new one. Each choice at
// the resume ends as chosen, and nothing empty is made but by "empty".
func TestResumeVolume_EachChoice(t *testing.T) {
	by := resource.ApprovalActor{Actor: "person:owner"}
	for _, choice := range []resource.VolumeChoice{resource.VolumeRestoreBackup, resource.VolumeStartEmpty, resource.VolumeDecideLater} {
		t.Run(string(choice), func(t *testing.T) {
			w := newRestoreWorld(t)
			// The new cluster: no storage, and no place for the app yet.
			clear(w.disks.holds)
			w.platform.on, w.platform.place = "", ""
			v := w.volume()
			if v.Status.Claim == "" {
				t.Fatal("the restored Volume names no storage")
			}
			v.Status.Nodes = []string{"old-node"}
			c := resource.RestoreVolumeChoice{Volume: v.Metadata.ID, Choice: choice}
			if choice == resource.VolumeRestoreBackup {
				c.RecoveryPoint = w.point.Metadata.ID
				// The old cluster's restore, ended but never settled,
				// doesn't stand in the way.
				v.Status.Restore = &resource.VolumeRestore{ID: "r0", Phase: resource.RestoreSucceeded, Claim: "vol-1-0", Replaced: []string{"vol-1-9"}}
			}
			if err := reconcile.NoteResumeChoice(&v, c, by, w.now); err != nil {
				t.Fatal(err)
			}
			must[resource.Volume](t)(w.volumes.Update(context.Background(), v))
			w.pass("")
			if w.volume().Status.Resume != nil {
				t.Fatal("the choice is still pending after a pass")
			}
			w.platform.place = "dp-shop"
			for range 20 {
				w.pass("")
			}
			got := w.volume()
			switch choice {
			case resource.VolumeRestoreBackup:
				w.wantRestored(resource.ConditionTrue, reconcile.ReasonRestored)
				w.wantCond("Bound", resource.ConditionTrue, "Bound")
				w.wantDisks("1=backup")
				if !slices.Equal(w.platform.ran, []string{"backup"}) {
					t.Errorf("the app ran on %v", w.platform.ran)
				}
				if r := got.Status.Restore; r == nil || r.RequestedBy == nil || r.RequestedBy.Actor != by.Actor || r.Approval != "" {
					t.Errorf("the restore = %+v, want one asked for by the resume", r)
				}
			case resource.VolumeStartEmpty:
				w.wantCond("Bound", resource.ConditionTrue, "Bound")
				w.wantDisks("0=empty")
				// Deployed before its storage was made, it starts once it is.
				if w.platform.on != got.Status.Claim || got.Status.Claim == "" {
					t.Errorf("the app is on %q, the Volume's storage %q", w.platform.on, got.Status.Claim)
				}
			case resource.VolumeDecideLater:
				w.wantCond("Bound", resource.ConditionFalse, reconcile.ReasonDataMissing)
				w.wantDisks()
				if w.platform.on != "" {
					t.Errorf("the app was deployed on %q with its data missing", w.platform.on)
				}
				// Later, a person restores a backup over it, with an Approval.
				approval := w.approve()
				w.settle(approval)
				for range 3 {
					w.pass(approval)
				}
				w.wantRestored(resource.ConditionTrue, reconcile.ReasonRestored)
				w.wantDisks("1=backup")
				if !slices.Equal(w.platform.ran, []string{"backup"}) {
					t.Errorf("after the later restore the app ran on %v", w.platform.ran)
				}
				return
			}
			if slices.Contains(got.Status.Nodes, "old-node") {
				t.Errorf("the old cluster's machines are kept: %v", got.Status.Nodes)
			}
		})
	}
}

// Storage that came back with the cluster keeps its data, whatever was
// chosen: only what's gone is replaced without an Approval.
func TestResumeVolume_StorageCameBack(t *testing.T) {
	for _, choice := range []resource.VolumeChoice{resource.VolumeRestoreBackup, resource.VolumeStartEmpty, resource.VolumeDecideLater} {
		t.Run(string(choice), func(t *testing.T) {
			w := newRestoreWorld(t)
			v := w.volume()
			c := resource.RestoreVolumeChoice{Volume: v.Metadata.ID, Choice: choice}
			if choice == resource.VolumeRestoreBackup {
				c.RecoveryPoint = w.point.Metadata.ID
			}
			if err := reconcile.NoteResumeChoice(&v, c, resource.ApprovalActor{Actor: "person:owner"}, w.now); err != nil {
				t.Fatal(err)
			}
			must[resource.Volume](t)(w.volumes.Update(context.Background(), v))
			w.pass("")
			got := w.volume()
			if got.Status.Resume != nil || got.Status.Restore != nil || got.Status.Claim != "vol-1-0" {
				t.Fatalf("after the pass: %+v", got.Status)
			}
			for range 5 {
				w.pass("")
			}
			w.wantCond("Bound", resource.ConditionTrue, "Bound")
			w.wantDisks("0=old")
			if w.platform.on != "vol-1-0" {
				t.Errorf("the app is on %q", w.platform.on)
			}
		})
	}
}

// A choice that isn't one is refused when noted; one that can't be carried
// out says why, and leaves the data missing.
func TestResumeVolume_Refused(t *testing.T) {
	w := newRestoreWorld(t)
	v := w.volume()
	by := resource.ApprovalActor{Actor: "person:owner"}
	if err := reconcile.NoteResumeChoice(&v, resource.RestoreVolumeChoice{Volume: v.Metadata.ID, Choice: "wipe"}, by, w.now); err == nil {
		t.Error("an unknown choice was noted")
	}
	clear(w.disks.holds)
	if err := reconcile.NoteResumeChoice(&v, resource.RestoreVolumeChoice{Volume: v.Metadata.ID, Choice: resource.VolumeRestoreBackup, RecoveryPoint: "01gone"}, by, w.now); err != nil {
		t.Fatal(err)
	}
	must[resource.Volume](t)(w.volumes.Update(context.Background(), v))
	for range 3 {
		w.pass("")
	}
	got := w.volume()
	if got.Status.Resume != nil || got.Status.Restore != nil {
		t.Fatalf("after a refused choice: %+v", got.Status)
	}
	w.wantCond("Bound", resource.ConditionFalse, reconcile.ReasonDataMissing)
	w.wantDisks()
	if w.platform.on != "vol-1-0" || len(w.platform.ran) != 0 {
		t.Errorf("the app ran on %v", w.platform.ran)
	}
}
