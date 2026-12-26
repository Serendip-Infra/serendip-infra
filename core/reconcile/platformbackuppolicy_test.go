package reconcile_test

import (
	"context"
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

// platformPolicyWorld is an install whose platform backups are scheduled
// daily at 02:00 UTC, with a recovery kit that's up to date.
type platformPolicyWorld struct {
	*platformWorld
	pr      *reconcile.PlatformBackupPolicyReconciler
	ar      *reconcile.ApprovalReconciler
	install string
}

func newPlatformPolicyWorld(t *testing.T, keep int) *platformPolicyWorld {
	t.Helper()
	ctx := context.Background()
	w := &platformPolicyWorld{platformWorld: newPlatformWorld(t)}
	w.install = must[string](t)(sqlite.InstanceID(ctx, w.db))
	access := reconcile.VaultAccess{Vaults: w.vaults, Secrets: w.secrets, Read: func(context.Context, string) (string, error) { return "value", nil }}
	clock := func() time.Time { return w.now }
	w.pr = reconcile.NewPlatformBackupPolicyReconciler(reconcile.PlatformBackupPolicyDeps{
		Policies: w.policies, Points: w.points, NewPoints: w.points, Atomic: sqlite.NewDB(w.db),
		Vaults: access, Marks: sqlite.VaultMarks{DB: w.db}, Now: clock,
	})
	del := func(ctx context.Context, _ resource.Kind, id string, cascade bool) error {
		return w.points.Delete(ctx, id, cascade)
	}
	exists := func(ctx context.Context, k resource.Kind, id string) (bool, error) {
		return sqlite.ResourceExists(ctx, w.db, k, id)
	}
	w.ar = reconcile.NewApprovalReconciler(w.approvals, del, map[resource.Kind]reconcile.CleanupFunc{resource.KindPlatformRecoveryPoint: reconcile.PlatformBackupCleanup(w.run)}, exists, clock).
		UseTargetCleanup(resource.KindPlatformRecoveryPoint, reconcile.PlatformBackupForget(access, w.points, w.run))
	p := w.policyNow()
	p.Spec.Keep = keep
	p.Spec.Schedule = resource.BackupSchedule{Frequency: resource.BackupDaily, At: "02:00", TimeZone: "UTC"}
	p.Status.Since, p.Status.SavedBy, p.Status.StopDecision = w.now, &resource.ApprovalActor{Actor: "person:ann"}, "allow: Owner at /"
	p.Status.Kit = &resource.RecoveryKit{ConfirmedAt: w.now, ConfirmedBy: "person:ann", From: w.kitNow()}
	must[resource.PlatformBackupPolicy](t)(w.policies.Update(ctx, p))
	return w
}

// kitNow is what a kit made now would be made from.
func (w *platformPolicyWorld) kitNow() resource.KitSources {
	ctx := context.Background()
	v := must[resource.BackupVault](w.t)(w.vaults.Get(ctx, w.vault.Metadata.ID))
	written := map[string]time.Time{}
	for _, id := range v.Spec.SecretIDs() {
		if t := must[resource.Secret](w.t)(w.secrets.Get(ctx, id)).Status.LastSyncedAt; t != nil {
			written[id] = t.UTC()
		}
	}
	return resource.NewKitSources(w.install, v, written)
}

func (w *platformPolicyWorld) policyNow() resource.PlatformBackupPolicy {
	return must[resource.PlatformBackupPolicy](w.t)(w.policies.Get(context.Background(), w.policy.Metadata.ID))
}

// tick is one resync at now: the policy, its backups, and the Approvals'
// clean-ups.
func (w *platformPolicyWorld) tick(now string) {
	w.t.Helper()
	w.now = must[time.Time](w.t)(time.Parse(time.RFC3339, now))
	ctx := context.Background()
	for range 2 {
		if err := w.pr.Reconcile(ctx, graph.ResourceRef{Kind: resource.KindPlatformBackupPolicy, ID: w.policy.Metadata.ID}); err != nil {
			if _, again := err.(reconcile.RequeueAfter); !again {
				w.t.Fatal(err)
			}
		}
		for _, p := range w.all() {
			if !p.Status.Settled {
				w.settled(p.Metadata.ID)
			}
		}
		for _, a := range must[[]resource.Approval](w.t)(w.approvals.List(ctx, store.ListOptions{})) {
			_ = w.ar.Reconcile(ctx, graph.ResourceRef{Kind: resource.KindApproval, ID: a.Metadata.ID})
		}
	}
}

func (w *platformPolicyWorld) all() []resource.PlatformRecoveryPoint {
	all := must[[]resource.PlatformRecoveryPoint](w.t)(w.points.List(context.Background(), store.ListOptions{}))
	slices.SortFunc(all, func(a, b resource.PlatformRecoveryPoint) int { return strings.Compare(b.Metadata.ID, a.Metadata.ID) })
	return all
}

func (w *platformPolicyWorld) ready() resource.Condition {
	w.t.Helper()
	i := slices.IndexFunc(w.policyNow().Status.Conditions, func(c resource.Condition) bool { return c.Type == "Ready" })
	if i < 0 {
		w.t.Fatal("the policy has no Ready condition")
	}
	return w.policyNow().Status.Conditions[i]
}

func (w *platformPolicyWorld) health() reconcile.PlatformBackupHealth {
	w.t.Helper()
	return must[reconcile.PlatformBackupHealth](w.t)(w.pr.HealthNow(context.Background()))
}

// Criterion 12: "keep 3" deletes the oldest scheduled backup, from the
// vault too, under an Approval decided by policy.
func TestPlatformBackupPolicy_KeepsThree(t *testing.T) {
	w := newPlatformPolicyWorld(t, 3)
	if h := w.health(); h.Status != resource.ConditionUnknown || h.Message != "never backed up" {
		t.Errorf("before any backup: %+v", h)
	}
	byHand := w.ask()
	w.settled(byHand)
	for _, day := range []string{"20", "21", "22"} {
		w.tick("2026-12-" + day + "T02:00:20Z")
	}
	before := w.all()
	if len(before) != 4 {
		t.Fatalf("%d backups after three days, want 4 (one by hand)", len(before))
	}
	oldest := before[2]
	if s := oldest.Spec; !s.Scheduled || s.Install != w.install || oldest.Status.RequestedBy.Actor != "person:ann" || !strings.Contains(oldest.Status.StopDecision, "allow: Owner at /") {
		t.Errorf("a scheduled backup = %+v, %+v", s, oldest.Status)
	}
	w.tick("2026-12-23T02:00:20Z")
	after := w.all()
	if len(after) != 4 || !slices.ContainsFunc(after, func(p resource.PlatformRecoveryPoint) bool { return p.Metadata.ID == byHand }) ||
		slices.ContainsFunc(after, func(p resource.PlatformRecoveryPoint) bool { return p.Metadata.ID == oldest.Metadata.ID }) {
		t.Fatalf("after the fourth: %d backups, want the one by hand and the newest three", len(after))
	}
	for k := range w.run.vault {
		if strings.HasPrefix(k, oldest.Metadata.ID+"/") {
			t.Errorf("still in the vault: %s", k)
		}
	}
	as := slices.DeleteFunc(must[[]resource.Approval](t)(w.approvals.List(context.Background(), store.ListOptions{})), func(a resource.Approval) bool {
		return a.Spec.Action.Verb != resource.ApprovalVerbDelete
	})
	if len(as) != 1 || as[0].Spec.Action.Target.ID != oldest.Metadata.ID || !as[0].Status.Decision.ByPolicy || !as[0].Status.Settled {
		t.Errorf("Approvals = %+v", as)
	}
	var n int
	if err := w.db.QueryRow(`SELECT count(*) FROM audit_log WHERE kind = 'PlatformRecoveryPoint' AND resource_id = ? AND after IS NULL`, oldest.Metadata.ID).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d audit rows for the delete, %v", n, err)
	}
	if c := w.ready(); c.Status != resource.ConditionTrue || c.Reason != reconcile.ReasonBackedUp {
		t.Errorf("Ready = %+v", c)
	}
	if h := w.health(); h.LastGood == nil || h.NextRun == nil || !h.NextRun.Equal(time.Date(2026, 12, 24, 2, 0, 0, 0, time.UTC)) {
		t.Errorf("health = %+v", h)
	}
}

// Each thing that needs a person is said, the most urgent first.
func TestPlatformBackupHealth(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		set    func(w *platformPolicyWorld)
		now    string
		reason string
		in     string
	}{
		"good": {func(*platformPolicyWorld) {}, "2026-12-20T02:00:20Z", reconcile.ReasonBackedUp, ""},
		"no kit": {func(w *platformPolicyWorld) {
			p := w.policyNow()
			p.Status.Kit = nil
			must[resource.PlatformBackupPolicy](w.t)(w.policies.Update(ctx, p))
		}, "2026-12-19T13:00:00Z", reconcile.ReasonKitNotSaved, "recovery kit"},
		"a key changed": {func(w *platformPolicyWorld) {
			s := must[resource.Secret](w.t)(w.secrets.Get(ctx, w.vault.Spec.EncryptionKeySecretID))
			later := w.now.Add(time.Hour)
			s.Status.LastSyncedAt = &later
			must[resource.Secret](w.t)(w.secrets.Update(ctx, s))
		}, "2026-12-19T13:00:00Z", reconcile.ReasonKitOutOfDate, "save a new one"},
		"taken over": {func(w *platformPolicyWorld) {
			at := w.now
			if err := (sqlite.VaultMarks{DB: w.db}).SaveMark(ctx, w.vault.Metadata.ID, resource.VaultMark{Location: w.vault.Spec.Location(), HeldSince: at, TakenBy: strings.Repeat("ab", 16), TakenAt: &at}); err != nil {
				w.t.Fatal(err)
			}
		}, "2026-12-19T13:00:00Z", reconcile.ReasonTakenOver, "restored"},
		"failed":           {func(w *platformPolicyWorld) { w.run.bad[resource.PartIdentity] = "full" }, "2026-12-20T02:00:20Z", reconcile.ReasonLastBackupFailed, "the last platform backup failed"},
		"Serendip was off": {func(*platformPolicyWorld) {}, "2026-12-20T05:00:00Z", reconcile.ReasonBackupOverdue, "wasn't running"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newPlatformPolicyWorld(t, 3)
			tc.set(w)
			w.tick(tc.now)
			c := w.ready()
			if c.Reason != tc.reason || !strings.Contains(c.Message, tc.in) {
				t.Errorf("Ready = %+v, want %s saying %q", c, tc.reason, tc.in)
			}
			if h := w.health(); h.Reason != tc.reason || (h.Status == resource.ConditionFalse) != (tc.reason != reconcile.ReasonBackedUp) {
				t.Errorf("health = %+v", h)
			}
		})
	}
}

// No backup starts while an older one is being deleted from the vault:
// both need its repository.
func TestPlatformBackup_WaitsForAForget(t *testing.T) {
	w := newPlatformPolicyWorld(t, 3)
	unsettled := []resource.Approval{{Spec: resource.ApprovalSpec{Action: resource.ApprovalAction{Verb: resource.ApprovalVerbDelete,
		Target: resource.Scope{Kind: resource.KindPlatformRecoveryPoint, ID: "old"}}}}}
	w.r.Unsettled = func(context.Context) ([]resource.Approval, error) { return unsettled, nil }
	id := w.ask()
	for range 3 {
		_ = w.pass(id)
	}
	if p := w.get(id); p.Status.Phase != resource.PlatformBackupQueued || len(w.run.jobs) != 0 {
		t.Fatalf("it began while a forget was pending: %+v", p.Status)
	}
	unsettled = nil
	if p := w.settled(id); p.Status.Phase != resource.PlatformBackupSucceeded {
		t.Errorf("after the forget: %+v", p.Status)
	}
}

// Without a schedule, a good backup only says when it was taken, and a
// newer failed one is said.
func TestPlatformBackupHealth_Unscheduled(t *testing.T) {
	w := newPlatformPolicyWorld(t, 3)
	w.settled(w.ask())
	if _, err := w.db.Exec(`DELETE FROM resources WHERE id = ?`, w.policy.Metadata.ID); err != nil {
		t.Fatal(err)
	}
	if h := w.health(); h.Status != resource.ConditionUnknown || h.Reason != reconcile.ReasonNoSchedule || !strings.Contains(h.Message, "taken at") {
		t.Errorf("a good one, no policy: %+v", h)
	}
	w.run.bad[resource.PartIdentity] = "full"
	w.settled(w.ask())
	if h := w.health(); h.Status != resource.ConditionFalse || h.Reason != reconcile.ReasonLastBackupFailed {
		t.Errorf("a newer failed one, no policy: %+v", h)
	}
}

// Nothing is made while the schedule is off, and the condition says so.
func TestPlatformBackupPolicy_Off(t *testing.T) {
	w := newPlatformPolicyWorld(t, 3)
	p := w.policyNow()
	off := false
	p.Spec.Enabled = &off
	must[resource.PlatformBackupPolicy](t)(w.policies.Update(context.Background(), p))
	w.tick("2026-12-20T02:00:20Z")
	if n := len(w.all()); n != 0 {
		t.Errorf("%d backups with the schedule off", n)
	}
	if c := w.ready(); c.Status != resource.ConditionFalse || c.Reason != resource.ReasonDisabled {
		t.Errorf("Ready = %+v", c)
	}
}

// No policy: "never backed up", and no alert.
func TestPlatformBackupHealth_NoPolicy(t *testing.T) {
	w := newPlatformPolicyWorld(t, 3)
	if _, err := w.db.Exec(`DELETE FROM resources WHERE id = ?`, w.policy.Metadata.ID); err != nil {
		t.Fatal(err)
	}
	if h := w.health(); h.Status != resource.ConditionUnknown || !strings.Contains(h.Message, "no platform backup policy") {
		t.Errorf("health = %+v", h)
	}
}

func TestPlatformBackupHealthAlert(t *testing.T) {
	f := newNodeAlerts(t, false)
	health := reconcile.PlatformBackupHealth{Status: resource.ConditionUnknown, Reason: reconcile.ReasonNeverBackedUp}
	f.stores.PlatformBackups = func(context.Context) (reconcile.PlatformBackupHealth, error) { return health, nil }
	f.installed = false // it reads Serendip's own records
	f.e, f.d = reconcile.NewAlertEvaluator(reconcile.AlertEvaluatorOptions{
		Stores: f.stores, Provider: f.provider,
		Installed: func(context.Context) (bool, error) { return f.installed, nil },
		Now:       func() time.Time { return f.now },
	}, reconcile.DeliveryOptions{Notifier: f.notifier, ConsoleURL: func() string { return "http://localhost:8080" }})
	r := mustV(f.rules.Create(f.ctx, resource.AlertRule{
		Metadata: resource.Metadata{Name: "platform"},
		Spec: resource.AlertRuleSpec{Severity: resource.SeverityCritical, Summary: "Serendip's own backup needs a look", ChannelIDs: []string{f.channel},
			Condition: resource.AlertCondition{Type: resource.ConditionTypePlatformBackupHealth, PlatformBackupHealth: &resource.PlatformBackupHealthCondition{}}},
	})).Metadata.ID
	f.tick(0)
	f.tick(time.Minute)
	if got := f.alertsOf(r); len(got) != 0 {
		t.Errorf("never backed up fired: %+v", got)
	}
	health = reconcile.PlatformBackupHealth{Status: resource.ConditionFalse, Reason: reconcile.ReasonBackupOverdue}
	f.tick(time.Minute)
	got := f.alertsOf(r)
	if len(got) != 1 || got[0].Status.State != resource.AlertFiring || got[0].Spec.ComponentID != "" || len(got[0].Status.Deliveries) == 0 {
		t.Fatalf("overdue: %+v; rule %+v", got, f.ruleNow(r).Status)
	}
	health = reconcile.PlatformBackupHealth{Status: resource.ConditionTrue, Reason: reconcile.ReasonBackedUp}
	f.tick(time.Minute)
	if got := f.alertsOf(r); got[0].Status.State == resource.AlertFiring {
		t.Error("still firing after a good backup")
	}
	f.stores.PlatformBackups = nil
	f.e, f.d = reconcile.NewAlertEvaluator(reconcile.AlertEvaluatorOptions{
		Stores: f.stores, Provider: f.provider,
		Installed: func(context.Context) (bool, error) { return true, nil },
		Now:       func() time.Time { return f.now },
	}, reconcile.DeliveryOptions{Notifier: f.notifier, ConsoleURL: func() string { return "http://localhost:8080" }})
	f.tick(0)
	f.tick(time.Minute)
	if c := f.evaluating(r); c == nil || c.Reason != resource.ReasonConditionRefused {
		t.Errorf("without platform backups: %+v", c)
	}
}
