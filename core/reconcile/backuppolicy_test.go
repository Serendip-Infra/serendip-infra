package reconcile_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// policyWorld is backupWorld with a policy, the approvals' clean-up and the
// Volume's own reconciler. Its clock starts at 12:00, and the policy runs
// at 02:00.
type policyWorld struct {
	*backupWorld
	t        *testing.T
	policies *sqlite.Store[resource.BackupPolicySpec, resource.BackupPolicyStatus]
	policy   string
	f        *fuse
	br       *reconcile.BackupPolicyReconciler
	ar       *reconcile.ApprovalReconciler
	vr       *reconcile.VolumeReconciler
}

func newPolicyWorld(t *testing.T, c resource.BackupConsistency, keep int) *policyWorld {
	t.Helper()
	w := &policyWorld{backupWorld: newBackupWorld(t), t: t, f: &fuse{}}
	w.policies = sqlite.NewStore[resource.BackupPolicySpec, resource.BackupPolicyStatus](w.db, resource.KindBackupPolicy)
	clock := func() time.Time { return w.now }
	w.br = reconcile.NewBackupPolicyReconciler(reconcile.BackupPolicyStores{
		Policies: w.policies, Points: w.points, NewPoints: w.points, Atomic: sqlite.NewDB(w.db), Volumes: w.volumes, Environments: w.envs}, clock)
	del := func(ctx context.Context, _ resource.Kind, id string, cascade bool) error {
		return w.points.Delete(ctx, id, cascade)
	}
	exists := func(ctx context.Context, k resource.Kind, id string) (bool, error) {
		return sqlite.ResourceExists(ctx, w.db, k, id)
	}
	w.ar = reconcile.NewApprovalReconciler(w.approvals, del, map[resource.Kind]reconcile.CleanupFunc{resource.KindRecoveryPoint: reconcile.BackupCleanup(w.runner)}, exists, clock).
		UseTargetCleanup(resource.KindRecoveryPoint, reconcile.BackupForget(reconcile.VaultAccess{Vaults: w.vaults, Secrets: w.secrets,
			Read: func(context.Context, string) (string, error) { return "value", nil }}, w.points, w.runner))
	w.vr = reconcile.NewVolumeReconciler(w.volumes, &claimStorage{}).UseApps(w.components, w.envs, w.platform).UseBackups(w.points, w.policies, clock)
	w.policy = must[resource.BackupPolicy](t)(w.policies.Create(context.Background(), resource.BackupPolicy{
		Metadata: resource.Metadata{Name: "nightly", OwnerRefs: []resource.OwnerRef{{Kind: resource.KindVolume, ID: w.vol.Metadata.ID}}},
		Spec: resource.BackupPolicySpec{Vault: w.vault.Metadata.ID, Keep: keep, Consistency: c,
			Schedule: resource.BackupSchedule{Frequency: resource.BackupDaily, At: "02:00", TimeZone: "UTC"}},
		Status: resource.BackupPolicyStatus{Since: w.now, SavedBy: &resource.ApprovalActor{Actor: "person:ann"}, StopDecision: "allow: Contributor"},
	})).Metadata.ID
	return w
}

// claimStorage answers that every volume is there.
type claimStorage struct{ reconcile.StorageProvider }

func (claimStorage) EnsureClaim(context.Context, reconcile.Claim, bool) (reconcile.ClaimState, error) {
	return reconcile.ClaimState{Exists: true, Bound: true, Copies: 1}, nil
}
func (claimStorage) Delete(context.Context, resource.Volume) error      { return nil }
func (claimStorage) DeleteClaims(context.Context, string) (bool, error) { return true, nil }
func (claimStorage) DeleteClaim(context.Context, string, string) (bool, error) {
	return true, nil
}

func (w *policyWorld) all() []resource.RecoveryPoint {
	w.t.Helper()
	all := must[[]resource.RecoveryPoint](w.t)(w.points.List(context.Background(), store.ListOptions{}))
	slices.SortFunc(all, func(a, b resource.RecoveryPoint) int { return strings.Compare(a.Metadata.ID, b.Metadata.ID) })
	return all
}

// resync is what the engine does every 30 seconds, for every resource.
func (w *policyWorld) resync() {
	w.t.Helper()
	ctx := context.Background()
	if err := w.br.Reconcile(ctx, graph.ResourceRef{Kind: resource.KindBackupPolicy, ID: w.policy}); err != nil {
		if _, again := errors.AsType[reconcile.RequeueAfter](err); !again {
			w.t.Fatal(err)
		}
	}
	for _, p := range w.all() {
		_ = w.pr.Reconcile(ctx, graph.ResourceRef{Kind: resource.KindRecoveryPoint, ID: p.Metadata.ID})
	}
	_ = w.dr.Reconcile(ctx, graph.ResourceRef{Kind: resource.KindDeployment, ID: w.dep.Metadata.ID})
	_ = w.vr.Reconcile(ctx, graph.ResourceRef{Kind: resource.KindVolume, ID: w.vol.Metadata.ID})
	for _, a := range w.stopApprovals(w.t) {
		_ = w.ar.Reconcile(ctx, graph.ResourceRef{Kind: resource.KindApproval, ID: a.Metadata.ID})
	}
	w.now = w.now.Add(30 * time.Second)
}

// until runs resyncs, jumping to a little before t first.
func (w *policyWorld) until(at string, then time.Duration) {
	w.t.Helper()
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		w.t.Fatal(err)
	}
	w.now = t.Add(-time.Minute)
	for end := t.Add(then); w.now.Before(end); {
		w.resync()
	}
}

func (w *policyWorld) backedUp() resource.Condition {
	w.t.Helper()
	v := must[resource.Volume](w.t)(w.volumes.Get(context.Background(), w.vol.Metadata.ID))
	for _, c := range v.Status.Conditions {
		if c.Type == "BackedUp" {
			return c
		}
	}
	return resource.Condition{}
}

// Criterion 13: with keep 3, the fourth removes the oldest, through an
// Approval. A backup on demand isn't counted or removed.
func TestBackupPolicy_KeepsThree(t *testing.T) {
	w := newPolicyWorld(t, resource.BackupLive, 3)
	byHand := w.ask(t, resource.BackupLive)
	for _, day := range []string{"20", "21", "22"} {
		w.until("2026-12-"+day+"T02:00:00Z", 10*time.Minute)
	}
	before := w.all()
	if len(before) != 4 || len(w.stopApprovals(t)) != 0 {
		t.Fatalf("%d backups and %d Approvals after three days, want 4 (one by hand) and 0", len(before), len(w.stopApprovals(t)))
	}
	oldest := before[1]
	if oldest.Spec.Policy != w.policy || oldest.Status.RequestedBy.Actor != "person:ann" {
		t.Errorf("a scheduled backup = %+v by %+v", oldest.Spec, oldest.Status.RequestedBy)
	}
	// The fourth: nothing goes before it's good.
	w.until("2026-12-23T02:00:00Z", 30*time.Second)
	if len(w.all()) != 5 {
		t.Error("a backup went before its replacement was good")
	}
	w.until("2026-12-23T02:01:30Z", 10*time.Minute)
	after := w.all()
	if len(after) != 4 || after[0].Metadata.ID != byHand || after[1].Metadata.ID != before[2].Metadata.ID {
		t.Fatalf("after the fourth: %d backups, want the one by hand and the newest three", len(after))
	}
	if !slices.Equal(w.runner.forgot, []string{oldest.Metadata.ID}) {
		t.Errorf("deleted from the vault: %v, want the oldest", w.runner.forgot)
	}
	as := w.stopApprovals(t)
	if len(as) != 1 || as[0].Spec.Action.Target.ID != oldest.Metadata.ID || !as[0].Status.Decision.ByPolicy || !as[0].Status.Settled ||
		!strings.Contains(as[0].Status.Decision.Evidence, w.policy) {
		t.Errorf("Approvals = %+v", as)
	}
	var n int
	if err := w.db.QueryRow(`SELECT count(*) FROM audit_log WHERE kind = 'RecoveryPoint' AND resource_id = ? AND after IS NULL`, oldest.Metadata.ID).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d audit rows for the delete, %v", n, err)
	}
	if c := w.backedUp(); c.Status != resource.ConditionTrue {
		t.Errorf("BackedUp = %+v", c)
	}
}

// Criterion 13, second half: backups outlive their Volume and its policy.
func TestBackupPolicy_BackupsOutliveTheVolume(t *testing.T) {
	w := newPolicyWorld(t, resource.BackupLive, 1)
	w.until("2026-12-20T02:00:00Z", 10*time.Minute)
	ctx := store.WithApproval(context.Background(), store.ApprovalIntent{Approval: resource.Approval{
		Spec:   resource.ApprovalSpec{Action: resource.ApprovalAction{Verb: resource.ApprovalVerbDelete, Cascade: true, Target: resource.Scope{Kind: resource.KindVolume, ID: w.vol.Metadata.ID}}},
		Status: resource.ApprovalStatus{Phase: resource.ApprovalApproved}}})
	if err := w.volumes.Delete(ctx, w.vol.Metadata.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := w.policies.Get(ctx, w.policy); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the policy is still there: %v", err)
	}
	w.until("2026-12-21T02:00:00Z", 10*time.Minute)
	if all := w.all(); len(all) != 1 || len(w.runner.forgot) != 0 {
		t.Errorf("%d backups left, %v deleted from the vault", len(all), w.runner.forgot)
	}
}

// Criterion 14: a failed backup marks the Volume, and so does an overdue
// one. A good one clears both.
func TestBackupPolicy_MarksTheVolume(t *testing.T) {
	w := newPolicyWorld(t, resource.BackupLive, 3)
	w.resync()
	if c := w.backedUp(); c.Status != resource.ConditionUnknown {
		t.Errorf("before the first backup: %+v", c)
	}
	good := w.runner.outcome
	w.runner.outcome = reconcile.BackupObservation{Found: true, Done: true, Reason: reconcile.ReasonUnreachable, Message: "no answer"}
	w.until("2026-12-20T02:00:00Z", 10*time.Minute)
	if c := w.backedUp(); c.Status != resource.ConditionFalse || c.Reason != reconcile.ReasonLastBackupFailed || !strings.Contains(c.Message, "Unreachable") {
		t.Errorf("after a failed backup: %+v", c)
	}
	w.runner.outcome = good
	w.until("2026-12-21T02:00:00Z", 10*time.Minute)
	if c := w.backedUp(); c.Status != resource.ConditionTrue {
		t.Errorf("after a good one: %+v", c)
	}
	// The next can't begin.
	w.runner.busy = true
	w.until("2026-12-22T02:00:00Z", 58*time.Minute)
	if c := w.backedUp(); c.Status != resource.ConditionTrue {
		t.Errorf("under an hour late: %+v", c)
	}
	w.until("2026-12-22T03:00:00Z", 5*time.Minute)
	if c := w.backedUp(); c.Status != resource.ConditionFalse || c.Reason != reconcile.ReasonBackupOverdue {
		t.Errorf("over an hour late: %+v", c)
	}
	w.runner.busy = false
	w.until("2026-12-22T03:06:00Z", 10*time.Minute)
	if c := w.backedUp(); c.Status != resource.ConditionTrue {
		t.Errorf("once it was made: %+v", c)
	}
}

func TestBackupPolicy_AfterSerendipWasOff(t *testing.T) {
	for _, c := range []resource.BackupConsistency{resource.BackupLive, resource.BackupStop} {
		t.Run(string(c), func(t *testing.T) {
			w := newPolicyWorld(t, c, 3)
			w.resync()
			// Back at noon, three nights later.
			w.until("2026-12-22T12:00:00Z", 10*time.Minute)
			want := 1
			if c == resource.BackupStop {
				want = 0 // no outage in the middle of the day
			}
			if got := len(w.all()); got != want {
				t.Errorf("%d backups made, want %d", got, want)
			}
			if c == resource.BackupStop {
				if w.platform.stops != 0 {
					t.Error("the app was stopped")
				}
				if b := w.backedUp(); b.Reason != reconcile.ReasonBackupOverdue || !strings.Contains(b.Message, "wasn't running") {
					t.Errorf("BackedUp = %+v", b)
				}
			}
			w.until("2026-12-23T02:00:00Z", 20*time.Minute)
			if got := len(w.all()); got != want+1 || w.backedUp().Status != resource.ConditionTrue {
				t.Errorf("the next night: %d backups, %+v", got, w.backedUp())
			}
			w.running(t)
		})
	}
}

func TestBackupPolicy_Off(t *testing.T) {
	w := newPolicyWorld(t, resource.BackupLive, 1)
	w.until("2026-12-20T02:00:00Z", 10*time.Minute)
	w.until("2026-12-21T02:00:00Z", 30*time.Second)
	p := must[resource.BackupPolicy](t)(w.policies.Get(context.Background(), w.policy))
	off := false
	p.Spec.Enabled = &off
	must[resource.BackupPolicy](t)(w.policies.Update(context.Background(), p))
	w.until("2026-12-21T02:01:30Z", 10*time.Minute)
	w.until("2026-12-25T02:00:00Z", 10*time.Minute)
	if got := len(w.all()); got != 2 || len(w.runner.forgot) != 0 {
		t.Errorf("%d backups and %v deleted: a policy that's off makes and deletes none", got, w.runner.forgot)
	}
	if c := w.backedUp(); c.Status != resource.ConditionTrue {
		t.Errorf("BackedUp = %+v: nothing is overdue without a schedule", c)
	}
}

// A stop backup's Approval names the policy that made it.
func TestBackupPolicy_StopIsApproved(t *testing.T) {
	w := newPolicyWorld(t, resource.BackupStop, 3)
	w.until("2026-12-20T02:00:00Z", 20*time.Minute)
	all := w.all()
	if len(all) != 1 {
		t.Fatalf("%d backups", len(all))
	}
	checkGoodStop(t, w.backupWorld, all[0])
	if as := w.stopApprovals(t); !strings.Contains(as[0].Spec.Reason, w.policy) {
		t.Errorf("the Approval doesn't name the policy: %q", as[0].Spec.Reason)
	}
}

// The delete from the vault is retried until it's done, and the Approval
// says so meanwhile.
func TestBackupForget_Retries(t *testing.T) {
	w := newPolicyWorld(t, resource.BackupLive, 1)
	tries := 0
	w.runner.forget = func() (bool, error) {
		tries++
		switch tries {
		case 1:
			return false, nil
		case 2:
			return false, errors.New("no answer")
		}
		return true, nil
	}
	w.until("2026-12-20T02:00:00Z", 10*time.Minute)
	w.until("2026-12-21T02:00:00Z", 10*time.Minute)
	if as := w.stopApprovals(t); tries != 3 || len(w.runner.forgot) != 1 || len(as) != 1 || !as[0].Status.Settled {
		t.Errorf("tries %d, deleted %v, Approvals %+v", tries, w.runner.forgot, as)
	}
}

// A delete from the vault waits for a backup that's under way, which may
// have stopped its app already.
func TestBackupForget_WaitsForABackup(t *testing.T) {
	w := newPolicyWorld(t, resource.BackupLive, 1)
	w.until("2026-12-20T02:00:00Z", 10*time.Minute)
	old := w.all()[0]
	id := w.ask(t, resource.BackupStop)
	p := w.point(t, id)
	p.Status.Phase = resource.RecoveryPointStopping
	must[resource.RecoveryPoint](t)(w.points.Update(context.Background(), p))
	clean := reconcile.BackupForget(reconcile.VaultAccess{Vaults: w.vaults, Secrets: w.secrets,
		Read: func(context.Context, string) (string, error) { return "value", nil }}, w.points, w.runner)
	spec, _ := json.Marshal(old.Spec)
	ref := resource.ApprovalRef{Kind: resource.KindRecoveryPoint, ID: old.Metadata.ID, LastSpec: spec}
	if _, waits := errors.AsType[reconcile.RequeueAfter](clean(context.Background(), ref)); !waits || len(w.runner.forgot) != 0 {
		t.Errorf("it didn't wait; deleted %v", w.runner.forgot)
	}
}

// With the vault down nothing is deleted, not even failed records: that
// would take the vault.
func TestBackupPolicy_FailuresKeepEverything(t *testing.T) {
	w := newPolicyWorld(t, resource.BackupLive, 1)
	w.until("2026-12-20T02:00:00Z", 10*time.Minute)
	good := w.runner.outcome
	w.runner.outcome = reconcile.BackupObservation{Found: true, Done: true, Reason: reconcile.ReasonUnreachable, Message: "no answer"}
	for _, day := range []string{"21", "22", "23"} {
		w.until("2026-12-"+day+"T02:00:00Z", 10*time.Minute)
	}
	if got := len(w.all()); got != 4 || len(w.stopApprovals(t)) != 0 {
		t.Errorf("%d records and %d Approvals, want all 4 and none", got, len(w.stopApprovals(t)))
	}
	w.runner.outcome = good
	w.until("2026-12-24T02:00:00Z", 10*time.Minute)
	if all := w.all(); len(all) != 2 || all[0].Status.Phase != resource.RecoveryPointFailed || all[1].Status.Phase != resource.RecoveryPointSucceeded {
		t.Errorf("%d records left, want the last failure and the new good one", len(all))
	}
}

// Criterion 14's alert, with the observability package absent.
func TestBackupHealthAlert(t *testing.T) {
	f := newNodeAlerts(t, true)
	vols := sqlite.NewStore[resource.VolumeSpec, resource.VolumeStatus](f.db, resource.KindVolume)
	f.stores.Volumes = vols
	f.installed = false
	f.e, f.d = reconcile.NewAlertEvaluator(reconcile.AlertEvaluatorOptions{
		Stores: f.stores, Provider: f.provider,
		Installed: func(context.Context) (bool, error) { return f.installed, nil },
		Now:       func() time.Time { return f.now },
	}, reconcile.DeliveryOptions{Notifier: f.notifier, ConsoleURL: func() string { return "http://localhost:8080" }})
	comp := mustV(f.comps.Create(f.ctx, resource.Component{Metadata: resource.Metadata{Name: "files", OwnerRefs: []resource.OwnerRef{{Kind: resource.KindApplication, ID: f.app.Metadata.ID}}}}))
	vol := mustV(vols.Create(f.ctx, resource.NewComponentVolume(comp.Metadata, f.env.Metadata.ID, resource.ComponentVolume{Name: "data", MountPath: "/data", SizeBytes: 1 << 30})))
	mark := func(s resource.ConditionStatus) {
		v := mustV(vols.Get(f.ctx, vol.Metadata.ID))
		v.Status.Conditions = []resource.Condition{{Type: "BackedUp", Status: s, Reason: "Test"}}
		mustV(vols.Update(f.ctx, v))
	}
	rule := func(owner resource.OwnerRef, volume string) string {
		return mustV(f.rules.Create(f.ctx, resource.AlertRule{
			Metadata: resource.Metadata{Name: "backups", OwnerRefs: []resource.OwnerRef{owner}},
			Spec: resource.AlertRuleSpec{EnvironmentID: f.env.Metadata.ID, Severity: resource.SeverityWarning, Summary: "a backup needs a look", ChannelIDs: []string{f.channel},
				Condition: resource.AlertCondition{Type: resource.ConditionTypeBackupHealth, BackupHealth: &resource.BackupHealthCondition{Volume: volume}}},
		})).Metadata.ID
	}
	app := rule(resource.OwnerRef{Kind: resource.KindApplication, ID: f.app.Metadata.ID}, "")
	other := rule(resource.OwnerRef{Kind: resource.KindComponent, ID: comp.Metadata.ID}, "another")
	f.tick(0)
	f.tick(time.Minute)
	if c := f.evaluating(app); c == nil || c.Reason != resource.ReasonNoData {
		t.Errorf("with nothing backed up: %+v", c)
	}
	mark(resource.ConditionUnknown)
	f.tick(time.Minute)
	if got := f.alertsOf(app); len(got) != 0 {
		t.Errorf("before the first backup: %+v", got)
	}
	mark(resource.ConditionFalse)
	f.tick(time.Minute)
	got := f.alertsOf(app)
	if len(got) != 1 || got[0].Status.State != resource.AlertFiring || got[0].Spec.ComponentID != comp.Metadata.ID || len(got[0].Status.Deliveries) == 0 {
		t.Fatalf("a failed backup: %+v", got)
	}
	if got := f.alertsOf(other); len(got) != 0 {
		t.Errorf("a rule on another volume fired: %+v", got)
	}
	mark(resource.ConditionTrue)
	f.tick(time.Minute)
	if got := f.alertsOf(app); got[0].Status.State == resource.AlertFiring {
		t.Error("still firing after a good backup")
	}
}
