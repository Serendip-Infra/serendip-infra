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
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// disks is the cluster's storage: what each claim holds, "old", "partial"
// or "backup".
type disks struct {
	reconcile.StorageProvider
	f     *fuse
	holds map[string]string
	inUse func(name string) bool
}

func (c *disks) EnsureClaim(_ context.Context, q reconcile.Claim, create bool) (reconcile.ClaimState, error) {
	if _, ok := c.holds[q.Name]; !ok && create {
		if err := c.f.do(func() error { c.holds[q.Name] = "empty"; return nil }); err != nil {
			return reconcile.ClaimState{}, err
		}
	}
	_, ok := c.holds[q.Name]
	return reconcile.ClaimState{Exists: ok, Bound: ok, Nodes: []string{"n1"}, Copies: 1}, nil
}

func (c *disks) DeleteClaims(context.Context, string) (bool, error) { return true, nil }
func (c *disks) DeleteClaim(_ context.Context, _, name string) (bool, error) {
	if c.inUse(name) {
		return false, errors.New("a pod still has " + name)
	}
	_, was := c.holds[name]
	return !was, c.f.do(func() error { delete(c.holds, name); return nil })
}

// restorePlatform runs the app on the claim it was last deployed with, and
// is told of every claim it ran on.
type restorePlatform struct {
	stopPlatform
	claims *disks
	on     string
	ran    []string // what the app's storage held, each time it started
	broken bool     // the app doesn't become ready on a restored claim
	unseen bool     // the platform hasn't noticed the last deploy yet
}

func (p *restorePlatform) Deploy(_ context.Context, _ resource.Application, _ resource.Component, _ resource.Environment, _ resource.Deployment, x reconcile.DeployExtras) (reconcile.DeploymentObservation, error) {
	err := p.f.do(func() error {
		if c := x.Volumes[0].Claim; c != p.on {
			p.on, p.unseen = c, true
			if h, ok := p.claims.holds[c]; ok {
				p.ran = append(p.ran, h)
			}
			return nil
		}
		p.unseen = false
		return nil
	})
	obs := p.obs
	obs.RolloutPending = p.unseen
	if _, ok := p.claims.holds[p.on]; !ok || (p.broken && p.claims.holds[p.on] == "backup") {
		obs.Ready, obs.Reason = p.unseen, reconcile.ReasonProgressing // still the old rollout's Ready
	}
	for _, c := range x.DetachClaims {
		if c != p.on && !p.unseen {
			obs.DetachedClaims = append(obs.DetachedClaims, c)
		}
	}
	return obs, err
}

// restoreRunner is fakeRunner that restores too.
type restoreRunner struct {
	*fakeRunner
	claims *disks
	into   map[string]string // a restore's run, by its claim
	runs   []reconcile.RestoreRun
	passes int
	fail   reconcile.BackupObservation // how it ends instead of well
	hangs  bool
	held   bool // nothing ever schedules it
}

func (r *restoreRunner) StartRestore(_ context.Context, a reconcile.BackupAccess, run reconcile.RestoreRun) error {
	if r.busy {
		return reconcile.ErrVolumeBusy
	}
	return r.f.do(func() error {
		if a.EncryptionKey == "" || run.Snapshot != "s1" || run.Place == "" || run.Limit <= 0 || r.claims.holds[run.Claim] != "empty" && r.into[run.ID] == "" {
			return fmt.Errorf("a restore that can't work: %+v into %q", run, r.claims.holds[run.Claim])
		}
		if r.into[run.ID] == "" {
			r.into[run.ID], r.claims.holds[run.Claim] = run.Claim, "partial"
			r.runs, r.passes = append(r.runs, run), 2
		}
		return nil
	})
}

func (r *restoreRunner) ObserveRestore(_ context.Context, run reconcile.RestoreRun) (reconcile.BackupObservation, error) {
	claim, ok := r.into[run.ID]
	if !ok {
		return reconcile.BackupObservation{}, nil
	}
	if r.passes--; r.passes > 0 || r.hangs || r.held {
		return reconcile.BackupObservation{Found: true, Begun: !r.held}, nil
	}
	if r.fail.Reason != "" {
		return r.fail, nil
	}
	r.claims.holds[claim] = "backup"
	return reconcile.BackupObservation{Found: true, Done: true, SizeBytes: 42, Files: 3}, nil
}

func (r *restoreRunner) RemoveRestores(context.Context, string) (gone bool, err error) {
	err = r.f.do(func() error { gone = len(r.into) == 0; clear(r.into); return nil })
	return gone, err
}

type restoreWorld struct {
	*backupWorld
	t        *testing.T
	disks    *disks
	platform *restorePlatform
	runner   *restoreRunner
	point    resource.RecoveryPoint
	vr       *reconcile.VolumeReconciler
	ar       *reconcile.ApprovalReconciler
	guard    *reconcile.VaultGuard
}

func newRestoreWorld(t *testing.T) *restoreWorld {
	w := &restoreWorld{backupWorld: newBackupWorld(t), t: t}
	ctx := context.Background()
	w.comp = must[resource.Component](t)(w.components.Get(ctx, w.comp.Metadata.ID))
	w.comp.Spec.Volumes = []resource.ComponentVolume{{Name: "data", MountPath: "/data", SizeBytes: 1 << 30}}
	w.comp = must[resource.Component](t)(w.components.Update(ctx, w.comp))
	w.disks = &disks{holds: map[string]string{"vol-1-0": "old"}}
	w.platform = &restorePlatform{stopPlatform: stopPlatform{replicas: 1, fakePlacer: fakePlacer{place: "dp-shop"}}, claims: w.disks, on: "vol-1-0"}
	w.platform.obs = reconcile.DeploymentObservation{Release: "r1", Ready: true, Reason: reconcile.ReasonDeployed}
	w.disks.inUse = func(name string) bool { return name == w.platform.on }
	w.runner = &restoreRunner{fakeRunner: w.backupWorld.runner, claims: w.disks, into: map[string]string{}}
	p := resource.NewRecoveryPoint(w.vol, w.proj, w.vault.Metadata.ID, resource.BackupLive, w.now)
	p.Status = resource.RecoveryPointStatus{Phase: resource.RecoveryPointSucceeded, Snapshot: "s1", SizeBytes: 42, StartedAt: &w.now, Settled: true}
	w.point = must[resource.RecoveryPoint](t)(w.points.Create(ctx, p))
	w.process(&fuse{})
	return w
}

func (w *restoreWorld) process(f *fuse) {
	w.platform.f, w.runner.f, w.disks.f = f, f, f
	clock := func() time.Time { return w.now }
	read := func(context.Context, string) (string, error) { return "value", nil }
	volumes := fusedStore[resource.VolumeSpec, resource.VolumeStatus]{w.volumes, f}
	policies := sqlite.NewStore[resource.BackupPolicySpec, resource.BackupPolicyStatus](w.db, resource.KindBackupPolicy)
	w.vr = reconcile.NewVolumeReconciler(volumes, w.disks).UseApps(w.components, w.envs, w.platform).UseBackups(w.points, policies, clock).
		UseRestores(reconcile.VaultAccess{Vaults: w.vaults, Secrets: w.secrets, Read: read, Guard: w.guard}, w.runner, func(graph.ResourceRef) {})
	w.dr = reconcile.NewDeploymentReconciler(fusedStore[resource.DeploymentSpec, resource.DeploymentStatus]{w.deploys, f}, w.envs, w.components, w.apps, w.platform).
		UseVolumes(volumes).UseBackups(w.points, clock)
	w.ar = reconcile.NewApprovalReconciler(w.approvals, nil, nil, nil, clock).WithNodeVerbs(reconcile.NodeVerbs{
		Atomic: fusedAtomic{sqlite.NewDB(w.db), f}, Approvals: w.approvals, Volumes: w.volumes, Points: w.points})
}

// approve asks for the restore over the app's volume.
func (w *restoreWorld) approve() string {
	w.t.Helper()
	return must[resource.Approval](w.t)(w.approvals.Create(context.Background(), resource.Approval{Metadata: resource.Metadata{Name: "restore"},
		Spec: resource.ApprovalSpec{Action: resource.ApprovalAction{Verb: resource.ApprovalVerbRestore,
			Target: resource.Scope{Kind: resource.KindVolume, ID: w.vol.Metadata.ID}, RecoveryPoint: w.point.Metadata.ID}},
		Status: resource.ApprovalStatus{Phase: resource.ApprovalApproved, RequestedBy: resource.ApprovalActor{Actor: "person:ann"},
			Decision: &resource.ApprovalDecision{ByPolicy: true}}})).Metadata.ID
}

func (w *restoreWorld) pass(approval string) {
	ctx := context.Background()
	_ = w.ar.Reconcile(ctx, graph.ResourceRef{Kind: resource.KindApproval, ID: approval})
	_ = w.vr.Reconcile(ctx, graph.ResourceRef{Kind: resource.KindVolume, ID: w.vol.Metadata.ID})
	_ = w.dr.Reconcile(ctx, graph.ResourceRef{Kind: resource.KindDeployment, ID: w.dep.Metadata.ID})
	w.now = w.now.Add(10 * time.Second)
}

func (w *restoreWorld) volume() resource.Volume {
	w.t.Helper()
	return must[resource.Volume](w.t)(w.volumes.Get(context.Background(), w.vol.Metadata.ID))
}

// settle runs passes until the approval and the restore have settled.
func (w *restoreWorld) settle(approval string) resource.Volume {
	w.t.Helper()
	for range 150 {
		w.pass(approval)
		if w.platform.f.dead {
			w.process(&fuse{})
		}
		a, _ := w.approvals.Get(context.Background(), approval)
		if r := w.volume().Status.Restore; r != nil && r.Settled && (approval == "" || a.Status.Settled) {
			return w.volume()
		}
	}
	w.t.Fatalf("not settled: %+v", w.volume().Status)
	return resource.Volume{}
}

func (w *restoreWorld) wantRestored(status resource.ConditionStatus, reason string) {
	w.t.Helper()
	w.wantCond("Restored", status, reason)
}

func (w *restoreWorld) wantCond(kind string, status resource.ConditionStatus, reason string) {
	w.t.Helper()
	for _, c := range w.volume().Status.Conditions {
		if c.Type == kind {
			if c.Status != status || c.Reason != reason {
				w.t.Errorf("%s = %s %s (%s), want %s %s", kind, c.Status, c.Reason, c.Message, status, reason)
			}
			return
		}
	}
	w.t.Errorf("no %s Condition", kind)
}

// wantDisks checks what storage is left, as "claim=content".
func (w *restoreWorld) wantDisks(want ...string) {
	w.t.Helper()
	var got []string
	for c, h := range w.disks.holds {
		got = append(got, c[strings.LastIndex(c, "-")+1:]+"="+h)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		w.t.Errorf("storage = %v, want %v", got, want)
	}
	if len(w.runner.into) != 0 {
		w.t.Error("a run is left on the cluster")
	}
}

func TestRestore_KilledAtEachStep(t *testing.T) {
	steps := 0
	for _, before := range []bool{true, false} {
		for at := 1; ; at++ {
			w := newRestoreWorld(t)
			f := &fuse{at: at, before: before}
			w.process(f)
			id := w.approve()
			v := w.settle(id)
			w.wantRestored(resource.ConditionTrue, reconcile.ReasonRestored)
			w.wantDisks("1=backup")
			if v.Status.Claim != w.platform.on || !slices.Equal(w.platform.ran, []string{"backup"}) || len(w.runner.runs) != 1 {
				t.Errorf("killed at %d (before %t): on %s, started on %v, %d runs", at, before, w.platform.on, w.platform.ran, len(w.runner.runs))
			}
			if a, _ := w.approvals.Get(context.Background(), id); a.Status.Phase != resource.ApprovalExecuted {
				t.Errorf("approval = %s", a.Status.Phase)
			}
			if !f.dead {
				steps = max(steps, at)
				break
			}
		}
	}
	if steps < 8 {
		t.Errorf("only %d steps were tried", steps)
	}
}

// A run that ends badly, or is lost, leaves the app running on the data it
// had, and no half-filled storage.
func TestRestore_FailureKeepsTheOldData(t *testing.T) {
	for name, tc := range map[string]struct {
		do     func(*restoreWorld)
		reason string
	}{
		"fails": {func(w *restoreWorld) {
			w.runner.fail = reconcile.BackupObservation{Found: true, Done: true, Reason: reconcile.ReasonRestoreFailed, Message: "no"}
		}, reconcile.ReasonRestoreFailed},
		"killed":        {func(w *restoreWorld) { w.runner.hangs = true }, reconcile.ReasonBackupLost},
		"never starts":  {func(w *restoreWorld) { w.runner.held = true }, reconcile.ReasonBackupNotStarted},
		"backup gone":   {func(w *restoreWorld) { w.point.Metadata.ID = "" }, reconcile.ReasonBackupMissing},
		"vault unknown": {func(w *restoreWorld) { w.setVault(false) }, reconcile.ReasonVaultNotReady},
		// A restore locks the vault's repository: a write (spec 038 T015).
		"taken over": {func(w *restoreWorld) {
			var m *fakeMarker
			m, w.guard, _ = guard(w.t, w.backupWorld, true)
			m.mark = "another"
			w.process(&fuse{})
		}, reconcile.ReasonTakenOver},
	} {
		t.Run(name, func(t *testing.T) {
			w := newRestoreWorld(t)
			id := w.approve()
			tc.do(w)
			if w.point.Metadata.ID == "" {
				// Deleted after the request was carried out.
				_ = w.ar.Reconcile(context.Background(), graph.ResourceRef{Kind: resource.KindApproval, ID: id})
				if _, err := w.db.Exec(`DELETE FROM resources WHERE kind = 'RecoveryPoint'`); err != nil {
					t.Fatal(err)
				}
			}
			for range 4 {
				w.pass(id)
			}
			if name == "killed" {
				clear(w.runner.into)
			}
			v := w.settle(id)
			w.wantRestored(resource.ConditionFalse, tc.reason)
			w.wantDisks("0=old")
			if v.Status.Claim != "vol-1-0" || w.platform.on != "vol-1-0" || len(w.platform.ran) != 0 || v.Status.Restore.SwitchedAt != nil {
				t.Errorf("the app was touched: %+v, on %s", v.Status, w.platform.on)
			}
		})
	}
}

func (w *restoreWorld) setVault(confirmed bool) {
	w.t.Helper()
	v := must[resource.BackupVault](w.t)(w.vaults.Get(context.Background(), w.vault.Metadata.ID))
	v.Status.KeyConfirmed = confirmed
	must[resource.BackupVault](w.t)(w.vaults.Update(context.Background(), v))
}

// The data from before is kept until the app serves with what was restored,
// through another restore too.
func TestRestore_AppNotReadyKeepsTheOldData(t *testing.T) {
	w := newRestoreWorld(t)
	w.platform.broken = true
	w.settle(w.approve())
	w.wantRestored(resource.ConditionFalse, reconcile.ReasonAppNotReady)
	w.wantDisks("0=old", "1=backup")

	w.runner.fail = reconcile.BackupObservation{Found: true, Done: true, Reason: reconcile.ReasonRestoreFailed}
	w.settle(w.approve())
	w.wantDisks("0=old", "1=backup")
	w.runner.fail = reconcile.BackupObservation{}
	w.settle(w.approve())
	w.wantDisks("0=old", "1=backup", "3=backup")

	w.platform.broken = false
	for range 8 {
		w.pass("")
	}
	w.wantRestored(resource.ConditionTrue, reconcile.ReasonRestored)
	w.wantDisks("3=backup")
}

// A new Volume has no storage until its backup is whole, also when the app
// is deployed meanwhile or the restore fails.
func TestRestore_NewVolume(t *testing.T) {
	for _, fails := range []bool{false, true} {
		w := newRestoreWorld(t)
		v := w.volume()
		clear(w.disks.holds)
		w.platform.on, w.platform.place = "", ""
		v.Status = resource.VolumeStatus{}
		reconcile.BeginRestore(&v, w.point, "", resource.ApprovalActor{Actor: "person:ann"}, w.now)
		must[resource.Volume](t)(w.volumes.Update(context.Background(), v))
		if fails {
			w.runner.fail = reconcile.BackupObservation{Found: true, Done: true, Reason: reconcile.ReasonWrongKey}
		}
		w.pass("")
		if len(w.disks.holds) != 0 || w.volume().Status.Claim != "" || w.platform.on == "" {
			t.Fatalf("before the app has a place: %v, %+v", w.disks.holds, w.volume().Status)
		}
		w.platform.place = "dp-shop"
		w.settle("")
		for range 3 {
			w.pass("")
		}
		if fails {
			w.wantRestored(resource.ConditionFalse, reconcile.ReasonWrongKey)
			w.wantCond("Bound", resource.ConditionFalse, reconcile.ReasonRestoreFailed)
			w.wantDisks()
			if len(w.platform.ran) != 0 {
				t.Errorf("the app ran on %v", w.platform.ran)
			}
			continue
		}
		w.wantRestored(resource.ConditionTrue, reconcile.ReasonRestored)
		w.wantCond("Bound", resource.ConditionTrue, "Bound")
		w.wantDisks("1=backup")
		if !slices.Equal(w.platform.ran, []string{"backup"}) {
			t.Errorf("the app ran on %v", w.platform.ran)
		}
	}
}

// One thing at a time works on a Volume's backups.
func TestRestore_TakesTurnsWithBackups(t *testing.T) {
	w := newRestoreWorld(t)
	ctx := context.Background()
	busy := w.ask(t, resource.BackupLive)
	p := must[resource.RecoveryPoint](t)(w.points.Get(ctx, busy))
	p.Status.Phase = resource.RecoveryPointRunning
	p = must[resource.RecoveryPoint](t)(w.points.Update(ctx, p))
	id := w.approve()
	for range 3 {
		w.pass(id)
	}
	w.wantRestored(resource.ConditionUnknown, reconcile.ReasonRestoreWaiting)
	p.Status.Phase = resource.RecoveryPointFailed
	must[resource.RecoveryPoint](t)(w.points.Update(ctx, p))
	w.runner.busy = true // a delete's Job
	w.pass(id)
	w.wantRestored(resource.ConditionUnknown, reconcile.ReasonRestoreWaiting)
	w.runner.busy, w.runner.hangs = false, true
	w.pass(id)
	if got := w.volume().Status.Restore.Phase; got != resource.RestoreFilling {
		t.Fatalf("phase = %s", got)
	}
	// A backup asked for now waits, and the one being restored can't go.
	next := w.ask(t, resource.BackupStop)
	_ = w.pr.Reconcile(ctx, graph.ResourceRef{Kind: resource.KindRecoveryPoint, ID: next})
	if got := must[resource.RecoveryPoint](t)(w.points.Get(ctx, next)).Status; got.Phase != resource.RecoveryPointQueued || len(got.Conditions) != 1 {
		t.Errorf("the backup didn't wait: %+v", got)
	}
	if err := sqlite.RecoveryPointDeleteGuard(ctx, w.db, w.point.Metadata.ID, nil); err == nil {
		t.Error("the backup being restored could be deleted")
	}
	w.runner.hangs = false
	w.settle(id)
	if err := sqlite.RecoveryPointDeleteGuard(ctx, w.db, w.point.Metadata.ID, nil); err != nil {
		t.Error(err)
	}
}

// Another restore, or a backup that failed, is refused when the Approval
// runs, whatever was true when it was asked for.
func TestRestore_RefusedWhenItRuns(t *testing.T) {
	w := newRestoreWorld(t)
	ctx := context.Background()
	w.runner.hangs = true
	first := w.approve()
	w.pass(first)
	second := w.approve()
	w.pass(second)
	if a := must[resource.Approval](t)(w.approvals.Get(ctx, second)); a.Status.Phase != resource.ApprovalFailed {
		t.Errorf("a second restore at once: %s", a.Status.Phase)
	}
	if got := w.volume().Status.Restore.Approval; got != first {
		t.Errorf("the restore is %s's", got)
	}
}

// A replicated volume can be mounted on any node, so it ties a restore to
// none.
func TestRestore_ReplicatedVolumesPinNothing(t *testing.T) {
	w := newRestoreWorld(t)
	other := resource.NewComponentVolume(w.comp.Metadata, w.env, resource.ComponentVolume{Name: "logs", MountPath: "/logs", SizeBytes: 1 << 30, Storage: resource.StorageReplicated})
	other.Status = resource.VolumeStatus{Claim: "x-0", Nodes: []string{"n2", "n3"}, Status: resource.Status{Conditions: []resource.Condition{{Type: "Bound", Status: resource.ConditionTrue, Reason: "Bound"}}}}
	must[resource.Volume](t)(w.volumes.Create(context.Background(), other))
	w.settle(w.approve())
	if r := w.runner.runs[0]; slices.Contains(r.Nodes, "n2") || slices.Contains(r.Nodes, "n3") {
		t.Errorf("run = %+v", r)
	}
}

// The new storage goes where the app's other volumes are, and quiet passes
// write nothing.
func TestRestore_StaysWithTheOtherVolumes(t *testing.T) {
	w := newRestoreWorld(t)
	ctx := context.Background()
	other := resource.NewComponentVolume(w.comp.Metadata, w.env, resource.ComponentVolume{Name: "logs", MountPath: "/logs", SizeBytes: 1 << 30})
	other.Status = resource.VolumeStatus{Claim: "x-0", Nodes: []string{"n2"}, Status: resource.Status{Conditions: []resource.Condition{{Type: "Bound", Status: resource.ConditionTrue, Reason: "Bound"}}}}
	must[resource.Volume](t)(w.volumes.Create(ctx, other))
	w.settle(w.approve())
	if r := w.runner.runs[0]; !r.OnlyNodes || !slices.Equal(r.Nodes, []string{"n2"}) {
		t.Errorf("run = %+v", r)
	}
	for range 3 {
		w.pass("")
	}
	was := w.volume().Metadata.ResourceVersion
	for range 5 {
		w.pass("")
	}
	if now := w.volume().Metadata.ResourceVersion; now != was {
		t.Errorf("%d writes with nothing to do", now-was)
	}
}
