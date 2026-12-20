package reconcile_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

var errKilled = errors.New("killed")

// fuse counts the process's side effects and kills it at one of them:
// before it happens, or after, when nobody learns that it did. A dead
// process does nothing more.
type fuse struct {
	n, at  int
	before bool
	dead   bool
}

func (f *fuse) do(op func() error) error {
	if f.dead {
		return errKilled
	}
	f.n++
	if f.n != f.at {
		return op()
	}
	f.dead = true
	if !f.before {
		_ = op()
	}
	return errKilled
}

type fusedStore[S, St any] struct {
	*sqlite.Store[S, St]
	f *fuse
}

func (s fusedStore[S, St]) Update(ctx context.Context, r resource.Resource[S, St]) (out resource.Resource[S, St], err error) {
	err = s.f.do(func() error { out, err = s.Store.Update(ctx, r); return err })
	return out, err
}

type fusedAtomic struct {
	store.Atomic
	f *fuse
}

func (a fusedAtomic) Atomically(ctx context.Context, fn func(store.Tx) error) error {
	return a.f.do(func() error { return a.Atomic.Atomically(ctx, fn) })
}

// stopPlatform runs one app. Like the real one, a Deploy doesn't undo a
// stop: only StartApp does, and a stopped app's pod takes a while to go.
type stopPlatform struct {
	fakeDeployments
	fakePlacer
	f        *fuse
	replicas int
	stops    int
	leaving  int // reads until the stopped pod is gone
}

// alive reports whether a pod of the app can still write.
func (p *stopPlatform) alive() bool { return p.replicas > 0 || p.leaving > 0 }

func (p *stopPlatform) StopApp(context.Context, resource.Component, resource.Environment) error {
	return p.f.do(func() error {
		if p.replicas > 0 {
			p.replicas, p.leaving = 0, 2
		}
		p.stops++
		return nil
	})
}
func (p *stopPlatform) StartApp(context.Context, resource.Component, resource.Environment) error {
	return p.f.do(func() error { p.replicas = 1; return nil })
}
func (p *stopPlatform) AppState(_ context.Context, comp resource.Component, _ resource.Environment) (reconcile.AppState, error) {
	if len(comp.Metadata.OwnerRefs) == 0 {
		return reconcile.AppState{}, errors.New("the Component has no owner to find its place by") // as the real one
	}
	st := reconcile.AppState{Stopped: !p.alive(), Ready: p.replicas > 0}
	p.leaving = max(p.leaving-1, 0)
	return st, nil
}

// fakeRunner is the cluster's Jobs: they outlive serendipd.
type fakeRunner struct {
	fakeBackups
	f        *fuse
	runs     map[string]int // reads left before the run ends
	lasts    int
	outcome  reconcile.BackupObservation
	started  int
	appAlive func() bool
	refuse   bool
	stuck    bool // the run never gets going
	wrote    bool // the app ran at a moment the copy did
	busy     bool // an old backup is being deleted
	forgot   []string
	forget   func() (bool, error)
	about    resource.BackupAbout
}

func (r *fakeRunner) VolumeBusy(context.Context, string) (bool, error) { return r.busy, nil }

func (r *fakeRunner) ForgetBackup(_ context.Context, a reconcile.BackupAccess, volumeID, id string) (bool, error) {
	if a.EncryptionKey == "" || volumeID == "" {
		return false, errors.New("a delete that can't work")
	}
	if r.forget != nil {
		if done, err := r.forget(); err != nil || !done {
			return done, err
		}
	}
	r.forgot = append(r.forgot, id)
	return true, nil
}

func (r *fakeRunner) StartBackup(_ context.Context, a reconcile.BackupAccess, run reconcile.BackupRun) error {
	return r.f.do(func() error {
		if r.refuse {
			return fmt.Errorf("no: %w", reconcile.ErrBackupRefused)
		}
		if a.EncryptionKey == "" || run.Claim != "vol-1-0" || run.Place != "dp-shop" || run.Limit <= 0 {
			return fmt.Errorf("a run that can't work: %+v", run)
		}
		if _, ok := r.runs[run.ID]; !ok {
			r.runs[run.ID] = r.lasts
			r.started++
			r.about = run.About
		}
		r.wrote = r.wrote || r.appAlive()
		return nil
	})
}

func (r *fakeRunner) ObserveBackup(_ context.Context, run reconcile.BackupRun) (reconcile.BackupObservation, error) {
	left, ok := r.runs[run.ID]
	if !ok {
		return reconcile.BackupObservation{}, nil
	}
	if left > 0 {
		r.wrote = r.wrote || r.appAlive()
		r.runs[run.ID]--
		return reconcile.BackupObservation{Found: true, Begun: !r.stuck}, nil
	}
	return r.outcome, nil
}

func (r *fakeRunner) RemoveBackup(_ context.Context, id string) (gone bool, err error) {
	err = r.f.do(func() error { _, left := r.runs[id]; gone = !left; delete(r.runs, id); return nil })
	return gone, err
}

type backupWorld struct {
	*deployStores
	points    *sqlite.Store[resource.RecoveryPointSpec, resource.RecoveryPointStatus]
	deploys   *sqlite.Store[resource.DeploymentSpec, resource.DeploymentStatus]
	approvals *sqlite.Store[resource.ApprovalSpec, resource.ApprovalStatus]
	volumes   *sqlite.Store[resource.VolumeSpec, resource.VolumeStatus]
	vaults    *sqlite.Store[resource.BackupVaultSpec, resource.BackupVaultStatus]
	secrets   *sqlite.Store[resource.SecretSpec, resource.SecretStatus]
	platform  *stopPlatform
	runner    *fakeRunner
	now       time.Time
	vol       resource.Volume
	vault     resource.BackupVault
	dep       resource.Deployment
	pr        *reconcile.RecoveryPointReconciler
	dr        *reconcile.DeploymentReconciler
}

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func newBackupWorld(t *testing.T) *backupWorld {
	t.Helper()
	ctx := context.Background()
	w := &backupWorld{deployStores: newDeployStores(t), now: time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)}
	w.points = sqlite.NewStore[resource.RecoveryPointSpec, resource.RecoveryPointStatus](w.db, resource.KindRecoveryPoint)
	w.deploys = sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](w.db, resource.KindDeployment)
	w.approvals = sqlite.NewStore[resource.ApprovalSpec, resource.ApprovalStatus](w.db, resource.KindApproval)
	w.volumes = sqlite.NewStore[resource.VolumeSpec, resource.VolumeStatus](w.db, resource.KindVolume)
	w.vaults = sqlite.NewStore[resource.BackupVaultSpec, resource.BackupVaultStatus](w.db, resource.KindBackupVault)
	w.secrets = sqlite.NewStore[resource.SecretSpec, resource.SecretStatus](w.db, resource.KindSecret)
	w.platform = &stopPlatform{replicas: 1, fakePlacer: fakePlacer{place: "dp-shop"}}
	w.platform.obs = reconcile.DeploymentObservation{Release: "r1", Ready: true, Reason: reconcile.ReasonDeployed}
	w.runner = &fakeRunner{runs: map[string]int{}, lasts: 2, appAlive: func() bool { return w.platform.alive() },
		outcome: reconcile.BackupObservation{Found: true, Done: true, Snapshot: "s1", SizeBytes: 42, Files: 3}}
	w.dep = w.deployment(t, w.env)
	v := resource.NewComponentVolume(w.comp.Metadata, w.env, resource.ComponentVolume{Name: "data", MountPath: "/data", SizeBytes: 1 << 30})
	v.Status = resource.VolumeStatus{Claim: "vol-1-0", AttachedTo: w.dep.Metadata.ID,
		Status: resource.Status{Conditions: []resource.Condition{{Type: "Bound", Status: resource.ConditionTrue, Reason: "Bound"}}}}
	w.vol = must[resource.Volume](t)(w.volumes.Create(ctx, v))
	secret := func(name string) string {
		return must[resource.Secret](t)(w.secrets.Create(ctx, resource.Secret{Metadata: resource.Metadata{Name: name},
			Spec: resource.SecretSpec{Path: name}, Status: resource.SecretStatus{LastSyncedAt: &w.now}})).Metadata.ID
	}
	w.vault = must[resource.BackupVault](t)(w.vaults.Create(ctx, resource.BackupVault{Metadata: resource.Metadata{Name: "nas"},
		Spec:   resource.BackupVaultSpec{Endpoint: "https://s3.example.com", Bucket: "b", AccessKeySecretID: secret("a"), SecretKeySecretID: secret("s"), EncryptionKeySecretID: secret("k")},
		Status: resource.BackupVaultStatus{KeyConfirmed: true, KeyConfirmation: &resource.KeyConfirmation{ValueWrittenAt: &w.now}}}))
	w.process(&fuse{})
	return w
}

// process is a new serendipd over the same store and cluster.
func (w *backupWorld) process(f *fuse) {
	w.platform.f, w.runner.f = f, f
	clock := func() time.Time { return w.now }
	points := fusedStore[resource.RecoveryPointSpec, resource.RecoveryPointStatus]{w.points, f}
	deploys := fusedStore[resource.DeploymentSpec, resource.DeploymentStatus]{w.deploys, f}
	w.pr = reconcile.NewRecoveryPointReconciler(reconcile.RecoveryPointStores{
		Points: points, Deployments: deploys, Approvals: w.approvals, Atomic: fusedAtomic{sqlite.NewDB(w.db), f},
		Volumes: fusedStore[resource.VolumeSpec, resource.VolumeStatus]{w.volumes, f},
		Vaults:  w.vaults, Components: w.components, Environments: w.envs, Applications: w.apps, Projects: w.projects, Secrets: w.secrets,
	}, func(context.Context, string) (string, error) { return "value", nil }, w.runner, w.platform, func(graph.ResourceRef) {}, clock)
	w.dr = reconcile.NewDeploymentReconciler(deploys, w.envs, w.components, w.apps, w.platform).UseBackups(points, clock)
}

func (w *backupWorld) ask(t *testing.T, c resource.BackupConsistency) string {
	t.Helper()
	p := resource.NewRecoveryPoint(w.vol, w.proj, w.vault.Metadata.ID, c, w.now)
	p.Status.RequestedBy, p.Status.StopDecision = &resource.ApprovalActor{Actor: "person:ann"}, "allow: Contributor"
	return must[resource.RecoveryPoint](t)(w.points.Create(context.Background(), p)).Metadata.ID
}

func (w *backupWorld) point(t *testing.T, id string) resource.RecoveryPoint {
	t.Helper()
	return must[resource.RecoveryPoint](t)(w.points.Get(context.Background(), id))
}

func (w *backupWorld) pass(id string, step time.Duration) {
	ctx := context.Background()
	_ = w.pr.Reconcile(ctx, graph.ResourceRef{Kind: resource.KindRecoveryPoint, ID: id})
	_ = w.dr.Reconcile(ctx, graph.ResourceRef{Kind: resource.KindDeployment, ID: w.dep.Metadata.ID})
	w.now = w.now.Add(step)
}

// settle runs passes until the backup is settled, starting a new process
// whenever the fuse killed one.
func (w *backupWorld) settle(t *testing.T, id string, step time.Duration) resource.RecoveryPoint {
	t.Helper()
	for range 60 {
		w.pass(id, step)
		if w.platform.f.dead {
			w.process(&fuse{})
		}
		if p := w.point(t, id); p.Status.Settled {
			w.pass(id, step)
			return p
		}
	}
	t.Fatalf("not settled: %+v", w.point(t, id).Status)
	return resource.RecoveryPoint{}
}

// running checks what must hold however a backup went: the app runs, and
// nothing still says it's stopped.
func (w *backupWorld) running(t *testing.T) {
	t.Helper()
	d := must[resource.Deployment](t)(w.deploys.Get(context.Background(), w.dep.Metadata.ID))
	if w.platform.replicas != 1 || d.Status.Stop != nil || d.Status.StartingSince != nil {
		t.Errorf("the app is left down: replicas %d, stop %+v", w.platform.replicas, d.Status.Stop)
	}
	for _, c := range d.Status.Conditions {
		if c.Type == "Ready" && c.Status != resource.ConditionTrue {
			t.Errorf("Ready = %s %s", c.Status, c.Reason)
		}
	}
	if len(w.runner.runs) != 0 {
		t.Error("a run is left on the cluster")
	}
}

func (w *backupWorld) stopApprovals(t *testing.T) []resource.Approval {
	t.Helper()
	return must[[]resource.Approval](t)(w.approvals.List(context.Background(), store.ListOptions{Kind: resource.KindApproval}))
}

func checkGoodStop(t *testing.T, w *backupWorld, p resource.RecoveryPoint) {
	t.Helper()
	s := p.Status
	if s.Phase != resource.RecoveryPointSucceeded || s.Consistent == nil || !*s.Consistent || s.Snapshot != "s1" {
		t.Errorf("backup = %+v", s)
	}
	if w.runner.started != 1 || w.runner.wrote {
		t.Errorf("%d copies made, the app ran during one: %v", w.runner.started, w.runner.wrote)
	}
	if s.StoppedAt == nil || s.StartedAgainAt == nil || !s.StartedAgainAt.After(*s.StoppedAt) {
		t.Errorf("outage = %v to %v", s.StoppedAt, s.StartedAgainAt)
	}
	as := w.stopApprovals(t)
	if len(as) != 1 || as[0].Metadata.ID != s.StopApproval || as[0].Spec.Action.Verb != resource.ApprovalVerbStop || !as[0].Status.Decision.ByPolicy || as[0].Status.RequestedBy.Actor != "person:ann" {
		t.Errorf("Approvals = %+v", as)
	}
	if v := must[resource.Volume](t)(w.volumes.Get(context.Background(), w.vol.Metadata.ID)); v.Status.LastBackup == nil || v.Status.Usage == nil || v.Status.Usage.Bytes != 42 {
		t.Errorf("Volume = %+v", v.Status)
	}
	w.running(t)
}

// Criterion 10: serendipd killed at each step, before it and after it.
func TestBackup_KilledAtEachStep(t *testing.T) {
	w := newBackupWorld(t)
	count := &fuse{}
	w.process(count)
	checkGoodStop(t, w, w.settle(t, w.ask(t, resource.BackupStop), time.Second))
	if count.n < 8 {
		t.Fatalf("only %d side effects counted: the fuse misses some", count.n)
	}
	for at := 1; at <= count.n; at++ {
		for _, before := range []bool{true, false} {
			t.Run(fmt.Sprintf("%d before=%v", at, before), func(t *testing.T) {
				w := newBackupWorld(t)
				f := &fuse{at: at, before: before}
				w.process(f)
				p := w.settle(t, w.ask(t, resource.BackupStop), time.Second)
				if !f.dead {
					t.Fatal("never killed")
				}
				checkGoodStop(t, w, p)
			})
		}
	}
}

func TestBackup_LiveIsMarked(t *testing.T) {
	w := newBackupWorld(t)
	p := w.settle(t, w.ask(t, resource.BackupLive), time.Second)
	if p.Status.Phase != resource.RecoveryPointSucceeded || p.Status.Consistent == nil || *p.Status.Consistent {
		t.Errorf("a live backup = %+v, want it marked as maybe inconsistent", p.Status)
	}
	if w.platform.stops != 0 || len(w.stopApprovals(t)) != 0 || p.Status.StoppedAt != nil {
		t.Error("a live backup stopped the app")
	}
	w.running(t)
}

func TestBackup_FailureStartsTheApp(t *testing.T) {
	w := newBackupWorld(t)
	w.runner.outcome = reconcile.BackupObservation{Found: true, Done: true, Reason: reconcile.ReasonFilesUnreadable, Message: "some"}
	p := w.settle(t, w.ask(t, resource.BackupStop), time.Second)
	if p.Status.Phase != resource.RecoveryPointFailed || p.Status.Snapshot != "" {
		t.Errorf("backup = %+v", p.Status)
	}
	if v := must[resource.Volume](t)(w.volumes.Get(context.Background(), w.vol.Metadata.ID)); v.Status.LastBackup != nil {
		t.Error("a failed backup counts as the last good one")
	}
	w.running(t)
}

// A copy that never ends is abandoned at the deadline.
func TestBackup_DeadlineStartsTheApp(t *testing.T) {
	w := newBackupWorld(t)
	w.runner.lasts = 1 << 20
	p := w.settle(t, w.ask(t, resource.BackupStop), time.Minute)
	if p.Status.Phase != resource.RecoveryPointFailed {
		t.Errorf("phase = %s", p.Status.Phase)
	}
	if out := p.Status.StartedAgainAt.Sub(*p.Status.StoppedAt); out > resource.MaxBackupStop+3*time.Minute {
		t.Errorf("the app was down for %s", out)
	}
	w.running(t)
}

// What can be known beforehand never stops the app.
func TestBackup_RefusedWithoutAStop(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		change func(*testing.T, *backupWorld)
		reason string
	}{
		"the vault can't be reached": {func(_ *testing.T, w *backupWorld) {
			w.runner.err = &reconcile.VaultError{Reason: reconcile.ReasonUnreachable, Message: "m"}
		}, reconcile.ReasonUnreachable},
		"the key isn't confirmed": {func(t *testing.T, w *backupWorld) {
			w.vault.Status.KeyConfirmed = false
			must[resource.BackupVault](t)(w.vaults.Update(ctx, w.vault))
		}, reconcile.ReasonVaultNotReady},
		"the key changed since": {func(t *testing.T, w *backupWorld) {
			s := must[resource.Secret](t)(w.secrets.Get(ctx, w.vault.Spec.EncryptionKeySecretID))
			later := w.now.Add(time.Hour)
			s.Status.LastSyncedAt = &later
			must[resource.Secret](t)(w.secrets.Update(ctx, s))
		}, reconcile.ReasonVaultNotReady},
		"the data is missing": {func(t *testing.T, w *backupWorld) {
			w.vol.Status.Conditions[0] = resource.Condition{Type: "Bound", Status: resource.ConditionFalse, Reason: reconcile.ReasonDataMissing}
			must[resource.Volume](t)(w.volumes.Update(ctx, w.vol))
		}, reconcile.ReasonNothingToBackUp},
	} {
		t.Run(name, func(t *testing.T) {
			w := newBackupWorld(t)
			tc.change(t, w)
			p := w.settle(t, w.ask(t, resource.BackupStop), time.Second)
			if p.Status.Phase != resource.RecoveryPointFailed || p.Status.Conditions[0].Reason != tc.reason {
				t.Errorf("backup = %+v", p.Status)
			}
			if w.platform.stops != 0 || w.runner.started != 0 {
				t.Error("the app was stopped, or a copy made")
			}
			w.running(t)
		})
	}
}

// The app stays stopped through an edit: a deploy would start it.
func TestBackup_HoldsDeploys(t *testing.T) {
	w := newBackupWorld(t)
	id := w.ask(t, resource.BackupStop)
	w.runner.lasts = 5
	for w.point(t, id).Status.Phase != resource.RecoveryPointRunning {
		w.pass(id, time.Second)
	}
	before := len(w.platform.deployed)
	w.pass(id, time.Second)
	d := must[resource.Deployment](t)(w.deploys.Get(context.Background(), w.dep.Metadata.ID))
	if len(w.platform.deployed) != before || w.platform.replicas != 0 || d.Status.Conditions[0].Reason != reconcile.ReasonStoppedForBackup {
		t.Errorf("deploys %d to %d, replicas %d, %+v", before, len(w.platform.deployed), w.platform.replicas, d.Status.Conditions)
	}
	w.settle(t, id, time.Second)
	w.running(t)
}

// A stop whose backup is gone doesn't hold the app.
func TestDeploymentStop_WithoutItsBackup(t *testing.T) {
	w := newBackupWorld(t)
	w.platform.replicas = 0
	w.dep.Status.Stop = &resource.DeploymentStop{RecoveryPoint: "gone", Deadline: w.now.Add(time.Hour)}
	must[resource.Deployment](t)(w.deploys.Update(context.Background(), w.dep))
	w.pass("gone", time.Second)
	w.running(t)
}

func TestBackup_OneAtATime(t *testing.T) {
	w := newBackupWorld(t)
	first, second := w.ask(t, resource.BackupStop), w.ask(t, resource.BackupStop)
	w.pass(second, time.Second)
	if p := w.point(t, second); p.Status.Phase != resource.RecoveryPointQueued || p.Status.Conditions[0].Reason != reconcile.ReasonWaitingForBackup {
		t.Errorf("the second = %+v", p.Status)
	}
	w.settle(t, first, time.Second)
	if p := w.settle(t, second, time.Second); p.Status.Phase != resource.RecoveryPointSucceeded {
		t.Errorf("the second = %+v", p.Status)
	}
	w.running(t)
}

// A run the platform won't start gives the app back long before the
// deadline.
func TestBackup_NotStarted(t *testing.T) {
	for name, set := range map[string]func(*fakeRunner){
		"refused": func(r *fakeRunner) { r.refuse = true },
		"stuck":   func(r *fakeRunner) { r.stuck, r.lasts = true, 1<<20 },
	} {
		t.Run(name, func(t *testing.T) {
			w := newBackupWorld(t)
			set(w.runner)
			p := w.settle(t, w.ask(t, resource.BackupStop), 20*time.Second)
			if p.Status.Phase != resource.RecoveryPointFailed || p.Status.Conditions[0].Reason != reconcile.ReasonBackupNotStarted {
				t.Errorf("backup = %+v", p.Status)
			}
			if out := p.Status.StartedAgainAt.Sub(*p.Status.StoppedAt); out > 8*time.Minute {
				t.Errorf("the app was down for %s", out)
			}
			w.running(t)
		})
	}
}

// An app a person had stopped isn't held: if it ran during the copy, the
// backup says so, even when it's stopped again before the end.
func TestBackup_AppAlreadyStopped(t *testing.T) {
	for _, ran := range []bool{false, true} {
		t.Run(fmt.Sprintf("ran=%v", ran), func(t *testing.T) {
			w := newBackupWorld(t)
			w.platform.replicas, w.runner.lasts = 0, 4
			id := w.ask(t, resource.BackupStop)
			w.pass(id, time.Second)
			if ran {
				w.platform.replicas = 1
				w.pass(id, time.Second)
				w.platform.replicas = 0
			}
			p := w.settle(t, id, time.Second)
			if p.Status.Phase != resource.RecoveryPointSucceeded || *p.Status.Consistent == ran {
				t.Errorf("backup = %+v, consistent %v", p.Status, *p.Status.Consistent)
			}
			if w.platform.replicas != 0 || w.platform.stops != 0 || len(w.stopApprovals(t)) != 0 {
				t.Error("the backup stopped or started an app it doesn't hold")
			}
		})
	}
}

// Just after a backup the platform can call the app failed while it
// starts. That isn't shown as a failed deploy, unless it lasts.
func TestDeploymentStop_StartingIsNoFailure(t *testing.T) {
	w := newBackupWorld(t)
	reason := func() string {
		t.Helper()
		return must[resource.Deployment](t)(w.deploys.Get(context.Background(), w.dep.Metadata.ID)).Status.Conditions[0].Reason
	}
	good := w.platform.obs
	w.platform.obs = reconcile.DeploymentObservation{Release: "r1", Reason: reconcile.ReasonDeployFailed, Message: "degraded"}
	w.settle(t, w.ask(t, resource.BackupStop), time.Second)
	if got := reason(); got != reconcile.ReasonStartingAfterBackup {
		t.Errorf("while starting: %s", got)
	}
	// Right after a restart the platform can't be asked yet: that shows,
	// and the start isn't forgotten.
	failed := w.platform.obs
	w.platform.obs = reconcile.DeploymentObservation{Reason: reconcile.ReasonWaitingForComponent}
	w.pass("none", time.Second)
	if got := reason(); got != reconcile.ReasonWaitingForComponent {
		t.Errorf("while the platform can't be asked: %s", got)
	}
	w.platform.obs = failed
	w.pass("none", time.Second)
	if got := reason(); got != reconcile.ReasonStartingAfterBackup {
		t.Errorf("and after that: %s", got)
	}
	w.now = w.now.Add(2 * time.Minute)
	w.pass("none", time.Second)
	if got := reason(); got != reconcile.ReasonDeployFailed {
		t.Errorf("still failing after 2 minutes: %s", got)
	}
	w.platform.obs = good
	w.pass("none", time.Second)
	w.running(t)
}

// The platform calls an app with no pods ready. Just started, that's still
// starting.
func TestDeploymentStop_NoPodYetIsNotReady(t *testing.T) {
	w := newBackupWorld(t)
	ctx := context.Background()
	started := w.now
	w.dep.Status.StartingSince = &started
	must[resource.Deployment](t)(w.deploys.Update(ctx, w.dep))
	w.platform.replicas = 0
	w.pass("none", time.Second)
	d := must[resource.Deployment](t)(w.deploys.Get(ctx, w.dep.Metadata.ID))
	if d.Status.StartingSince == nil || d.Status.Conditions[0].Reason != reconcile.ReasonStartingAfterBackup {
		t.Errorf("with no pod yet: %+v", d.Status)
	}
	w.platform.replicas = 1
	w.pass("none", time.Second)
	w.running(t)
}
