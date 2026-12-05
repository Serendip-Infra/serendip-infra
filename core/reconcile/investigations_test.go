package reconcile_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// invWorld: an Incident store, an Investigation store, the writer, and a
// clock. Incidents are edited through a correlator, as serendipd does.
type invWorld struct {
	t         *testing.T
	ctx       context.Context
	incidents *sqlite.Store[resource.IncidentSpec, resource.IncidentStatus]
	invs      *sqlite.Store[resource.InvestigationSpec, resource.InvestigationStatus]
	c         *reconcile.IncidentCorrelator
	w         *reconcile.InvestigationWriter
	now       time.Time
	delivered []string
	claims    int
}

func newInvWorld(t *testing.T) *invWorld {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "inv.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	x := &invWorld{t: t, ctx: ctx, now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	x.incidents = sqlite.NewStore[resource.IncidentSpec, resource.IncidentStatus](db, resource.KindIncident).
		SetResourceUniqueKey(resource.IncidentNumberKey)
	x.invs = sqlite.NewStore[resource.InvestigationSpec, resource.InvestigationStatus](db, resource.KindInvestigation)
	clock := func() time.Time { return x.now }
	x.w = reconcile.NewInvestigationWriter(reconcile.InvestigationWriterOptions{
		Investigations: x.invs,
		EditIncident: func(ctx context.Context, id string, m func(*resource.Incident) (bool, error)) (resource.Incident, error) {
			return x.c.Edit(ctx, id, m)
		},
		Deliver:    func(id string) { x.delivered = append(x.delivered, id) },
		Now:        clock,
		NewClaimID: func() string { x.claims++; return fmt.Sprintf("claim-%d", x.claims) },
	})
	x.c = reconcile.NewIncidentCorrelator(reconcile.IncidentCorrelatorOptions{
		Incidents:   x.incidents,
		Owners:      ownersMap{},
		Next:        func(ctx context.Context) (int64, error) { return sqlite.NextSequence(ctx, db, "incident") },
		Investigate: x.w.CreateAutomatic,
		Now:         clock,
	})
	return x
}

// incident opens one Incident through the correlator, notifying ch1.
func (x *invWorld) incident(r resource.AlertRule) string {
	x.t.Helper()
	p, err := x.c.Place(x.ctx, r, x.alert(r), []string{"ch1"})
	if err != nil || p.IncidentID == "" {
		x.t.Fatalf("Place = %+v, %v", p, err)
	}
	return p.IncidentID
}

var alertN int

func (x *invWorld) alert(r resource.AlertRule) resource.Alert {
	alertN++
	return resource.Alert{
		Metadata: resource.Metadata{ID: fmt.Sprintf("inv-alert-%d", alertN)},
		Spec:     resource.AlertSpec{RuleID: r.Metadata.ID, Severity: r.Spec.Severity, Summary: r.Spec.Summary},
		Status:   resource.AlertStatus{State: resource.AlertFiring, StartedAt: x.now},
	}
}

func (x *invWorld) of(incidentID string) []resource.Investigation {
	x.t.Helper()
	all, err := x.invs.List(x.ctx, store.ListOptions{OwnerID: incidentID})
	if err != nil {
		x.t.Fatal(err)
	}
	return all
}

func (x *invWorld) get(id string) resource.Investigation {
	x.t.Helper()
	inv, err := x.invs.Get(x.ctx, id)
	if err != nil {
		x.t.Fatal(err)
	}
	return inv
}

func (x *invWorld) reap() {
	x.t.Helper()
	if err := x.w.Reap(x.ctx); err != nil {
		x.t.Fatal(err)
	}
}

func investigating(grouping string) *resource.AlertRuleIncidents {
	return &resource.AlertRuleIncidents{Grouping: grouping, Investigate: true}
}

// onDemand creates a pending on-demand Investigation of incidentID.
func (x *invWorld) onDemand(incidentID string) (resource.Investigation, error) {
	return x.w.Create(x.ctx, resource.Investigation{
		Metadata: resource.Metadata{OwnerRefs: []resource.OwnerRef{{Kind: resource.KindIncident, ID: incidentID}}},
		Spec:     resource.InvestigationSpec{Purpose: resource.PurposeDiagnosis, Trigger: resource.TriggerOnDemand},
		Status:   resource.InvestigationStatus{RequestedBy: "alice"},
	})
}

var runner = resource.InvestigationRunner{Type: resource.RunnerWatcher, Name: "laptop", Principal: "alice"}

// Criterion 9's last line: investigate on creates one pending automatic
// Investigation; a joining Alert none; investigate off none.
func TestInvestigations_AutomaticCreation(t *testing.T) {
	x := newInvWorld(t)
	on := rule("r-on", resource.SeverityCritical, investigating(resource.GroupingRule))
	id := x.incident(on)
	got := x.of(id)
	if len(got) != 1 {
		t.Fatalf("investigations = %d, want 1", len(got))
	}
	inv := got[0]
	if inv.Status.State != resource.InvestigationPending || inv.Spec.Trigger != resource.TriggerAutomatic ||
		inv.Spec.Purpose != resource.PurposeDiagnosis || inv.Status.RequestedBy != "rule:r-on" || !inv.Status.RequestedAt.Equal(x.now) {
		t.Errorf("investigation = %+v / %+v", inv.Spec, inv.Status)
	}
	joined, err := x.c.Place(x.ctx, on, x.alert(on), []string{"ch1"})
	if err != nil || joined.Opened || joined.IncidentID != id {
		t.Fatalf("the second Alert = %+v, %v; want it to join %s", joined, err, id)
	}
	if n := len(x.of(id)); n != 1 {
		t.Errorf("after a joining Alert: %d investigations, want 1", n)
	}
	off := rule("r-off", resource.SeverityCritical, &resource.AlertRuleIncidents{})
	if n := len(x.of(x.incident(off))); n != 0 {
		t.Errorf("investigate off: %d investigations, want 0", n)
	}
}

// One active per Incident (409 naming it), and a new one once it ends.
func TestInvestigations_OneActive(t *testing.T) {
	x := newInvWorld(t)
	id := x.incident(rule("r", resource.SeverityCritical, nil))
	first, err := x.onDemand(id)
	if err != nil {
		t.Fatal(err)
	}
	var active *reconcile.ActiveInvestigationError
	if _, err := x.onDemand(id); !errors.As(err, &active) || active.ID != first.Metadata.ID {
		t.Fatalf("a second = %v, want ActiveInvestigationError naming %s", err, first.Metadata.ID)
	}
	if _, err := x.w.Cancel(x.ctx, first.Metadata.ID, "not needed"); err != nil {
		t.Fatal(err)
	}
	if got := x.get(first.Metadata.ID); got.Status.State != resource.InvestigationCancelled || got.Status.Reason != resource.ReasonCancelled {
		t.Errorf("cancelled = %+v", got.Status)
	}
	if _, err := x.onDemand(id); err != nil {
		t.Errorf("after a cancel: %v", err)
	}
}

// Criterion 2: a pending one past its window fails as noRunner.
func TestInvestigations_WindowExpires(t *testing.T) {
	x := newInvWorld(t)
	inv, err := x.onDemand(x.incident(rule("r", resource.SeverityCritical, nil)))
	if err != nil {
		t.Fatal(err)
	}
	x.now = x.now.Add(29 * time.Minute)
	x.reap()
	if got := x.get(inv.Metadata.ID); got.Status.State != resource.InvestigationPending {
		t.Fatalf("inside the window: %s, want pending", got.Status.State)
	}
	x.now = x.now.Add(time.Minute)
	x.reap()
	got := x.get(inv.Metadata.ID)
	if got.Status.State != resource.InvestigationFailed || got.Status.Reason != resource.ReasonNoRunner || got.Status.FinishedAt == nil {
		t.Errorf("past the window: %+v, want failed noRunner", got.Status)
	}
	v := got.Metadata.ResourceVersion
	x.now = x.now.Add(time.Hour)
	x.reap()
	if x.get(inv.Metadata.ID).Metadata.ResourceVersion != v {
		t.Error("a finished one was written again")
	}
}

// An expired lease goes back to pending, keeping its window, and a second
// claim works while the first claim is dead.
func TestInvestigations_LeaseExpires(t *testing.T) {
	x := newInvWorld(t)
	inv, err := x.onDemand(x.incident(rule("r", resource.SeverityCritical, nil)))
	if err != nil {
		t.Fatal(err)
	}
	id := inv.Metadata.ID
	claimed, err := x.w.Claim(x.ctx, id, runner)
	if err != nil {
		t.Fatal(err)
	}
	first := claimed.Status.Lease.ClaimID
	if claimed.Status.State != resource.InvestigationRunning || claimed.Status.Runner.Name != "laptop" ||
		!claimed.Status.Lease.ExpiresAt.Equal(x.now.Add(reconcile.InvestigationLease)) {
		t.Fatalf("claimed = %+v", claimed.Status)
	}
	if _, err := x.w.Claim(x.ctx, id, runner); !errors.Is(err, reconcile.ErrNotPending) {
		t.Errorf("a second claim while running = %v, want ErrNotPending", err)
	}
	x.now = x.now.Add(4 * time.Minute)
	if _, err := x.w.Renew(x.ctx, id, first); err != nil {
		t.Fatal(err)
	}
	x.now = x.now.Add(4 * time.Minute)
	x.reap()
	if x.get(id).Status.State != resource.InvestigationRunning {
		t.Fatal("a renewed lease expired early")
	}
	x.now = x.now.Add(2 * time.Minute) // 10 min in: the renewal ran out
	x.reap()
	back := x.get(id)
	if back.Status.State != resource.InvestigationPending || back.Status.Lease != nil || back.Status.Runner != nil {
		t.Fatalf("after the lease = %+v, want pending, unclaimed", back.Status)
	}
	if _, err := x.w.Renew(x.ctx, id, first); !errors.Is(err, reconcile.ErrClaimGone) {
		t.Errorf("the old session's renew = %v, want ErrClaimGone", err)
	}
	second, err := x.w.Claim(x.ctx, id, runner)
	if err != nil {
		t.Fatalf("a second claim: %v", err)
	}
	if second.Status.Lease.ClaimID == first {
		t.Error("the second claim reused the first claim ID")
	}
	if _, err := x.w.Submit(x.ctx, id, first, reconcile.InvestigationResult{}); !errors.Is(err, reconcile.ErrClaimGone) {
		t.Errorf("a submit with the old claim = %v, want ErrClaimGone", err)
	}
	// The window runs from the request: past it, an expired lease fails.
	x.now = inv.Status.RequestedAt.Add(31 * time.Minute)
	x.reap()
	if got := x.get(id); got.Status.State != resource.InvestigationFailed || got.Status.Reason != resource.ReasonNoRunner {
		t.Errorf("lease and window both past = %+v, want failed noRunner", got.Status)
	}
}

// Release: planLimit goes back to pending inside the window; another
// reason fails it.
func TestInvestigations_Release(t *testing.T) {
	x := newInvWorld(t)
	incID := x.incident(rule("r", resource.SeverityCritical, nil))
	inv, _ := x.onDemand(incID)
	c, err := x.w.Claim(x.ctx, inv.Metadata.ID, runner)
	if err != nil {
		t.Fatal(err)
	}
	got, err := x.w.Release(x.ctx, inv.Metadata.ID, c.Status.Lease.ClaimID, resource.ReasonPlanLimit, "resets 14:00")
	if err != nil || got.Status.State != resource.InvestigationPending || got.Status.Reason != resource.ReasonPlanLimit {
		t.Fatalf("planLimit = %+v, %v; want pending", got.Status, err)
	}
	c, _ = x.w.Claim(x.ctx, inv.Metadata.ID, runner)
	got, err = x.w.Release(x.ctx, inv.Metadata.ID, c.Status.Lease.ClaimID, resource.ReasonRunnerError, "exit 1")
	if err != nil || got.Status.State != resource.InvestigationFailed || got.Status.Reason != resource.ReasonRunnerError {
		t.Errorf("runnerError = %+v, %v; want failed", got.Status, err)
	}
}

// One notification per successful automatic run, deduped; none for a
// failure or an on-demand run.
func TestInvestigations_Notification(t *testing.T) {
	x := newInvWorld(t)
	r := rule("r", resource.SeverityCritical, investigating(resource.GroupingNone))
	incID := x.incident(r)
	auto := x.of(incID)[0]
	c, err := x.w.Claim(x.ctx, auto.Metadata.ID, runner)
	if err != nil {
		t.Fatal(err)
	}
	report := resource.InvestigationReport{Summary: "web's new release fails its health check", Result: resource.ResultRootCauseIdentified}
	done, err := x.w.Submit(x.ctx, auto.Metadata.ID, c.Status.Lease.ClaimID, reconcile.InvestigationResult{Report: report})
	if err != nil {
		t.Fatal(err)
	}
	if done.Status.State != resource.InvestigationSucceeded || !done.Status.Notified || done.Status.Report.Summary != report.Summary {
		t.Errorf("submitted = %+v", done.Status)
	}
	investigated := func() []resource.AlertDelivery {
		i, err := x.incidents.Get(x.ctx, incID)
		if err != nil {
			t.Fatal(err)
		}
		var out []resource.AlertDelivery
		for _, d := range i.Status.Deliveries {
			if d.Event == resource.DeliveryEventInvestigated {
				out = append(out, d)
			}
		}
		return out
	}
	if d := investigated(); len(d) != 1 || d[0].ChannelID != "ch1" || d[0].Ref != auto.Metadata.ID || d[0].State != resource.DeliveryPending {
		t.Fatalf("investigated deliveries = %+v, want one to ch1 naming the run", d)
	}
	if len(x.delivered) != 1 || x.delivered[0] != incID {
		t.Errorf("queued = %v, want the Incident once", x.delivered)
	}
	x.reap()
	if n := len(investigated()); n != 1 {
		t.Errorf("after a reap: %d investigated deliveries, want 1", n)
	}

	// A failure isn't notified.
	failing := x.incident(r)
	inv := x.of(failing)[0]
	c, _ = x.w.Claim(x.ctx, inv.Metadata.ID, runner)
	if _, err := x.w.Fail(x.ctx, inv.Metadata.ID, c.Status.Lease.ClaimID, resource.ReasonMalformedReport, "bad", nil, nil); err != nil {
		t.Fatal(err)
	}
	i, _ := x.incidents.Get(x.ctx, failing)
	for _, d := range i.Status.Deliveries {
		if d.Event == resource.DeliveryEventInvestigated {
			t.Errorf("a failed run was notified: %+v", d)
		}
	}
	// Nor is an on-demand success.
	ondemand := x.incident(rule("r2", resource.SeverityCritical, nil))
	od, _ := x.onDemand(ondemand)
	c, _ = x.w.Claim(x.ctx, od.Metadata.ID, runner)
	if _, err := x.w.Submit(x.ctx, od.Metadata.ID, c.Status.Lease.ClaimID, reconcile.InvestigationResult{Report: report}); err != nil {
		t.Fatal(err)
	}
	if len(x.delivered) != 1 {
		t.Errorf("queued = %v, want only the automatic success", x.delivered)
	}
}

// A success whose notification didn't happen (a restart between the two
// writes) is notified by the reaper, once.
func TestInvestigations_ReaperNotifiesMissed(t *testing.T) {
	x := newInvWorld(t)
	incID := x.incident(rule("r", resource.SeverityCritical, nil))
	at := x.now
	inv, err := x.invs.Create(x.ctx, resource.Investigation{
		Metadata: resource.Metadata{Name: "investigation", OwnerRefs: []resource.OwnerRef{{Kind: resource.KindIncident, ID: incID}}},
		Spec:     resource.InvestigationSpec{Purpose: resource.PurposeDiagnosis, Trigger: resource.TriggerAutomatic},
		Status: resource.InvestigationStatus{State: resource.InvestigationSucceeded, RequestedAt: at, FinishedAt: &at,
			Report: &resource.InvestigationReport{Summary: "s", Result: resource.ResultRootCauseIdentified}},
	})
	if err != nil {
		t.Fatal(err)
	}
	x.reap()
	x.reap()
	if !x.get(inv.Metadata.ID).Status.Notified || len(x.delivered) != 1 {
		t.Errorf("notified = %v, queued %v; want once", x.get(inv.Metadata.ID).Status.Notified, x.delivered)
	}
}

// The cap: at 20, creating another removes the oldest finished one.
func TestInvestigations_Cap(t *testing.T) {
	x := newInvWorld(t)
	incID := x.incident(rule("r", resource.SeverityCritical, nil))
	var ids []string
	for i := range resource.MaxInvestigationsPerIncident + 1 {
		inv, err := x.onDemand(incID)
		if err != nil {
			t.Fatalf("investigation %d: %v", i+1, err)
		}
		ids = append(ids, inv.Metadata.ID)
		if _, err := x.w.Cancel(x.ctx, inv.Metadata.ID, ""); err != nil {
			t.Fatal(err)
		}
		x.now = x.now.Add(time.Minute)
	}
	all := x.of(incID)
	if len(all) != resource.MaxInvestigationsPerIncident {
		t.Fatalf("kept %d, want %d", len(all), resource.MaxInvestigationsPerIncident)
	}
	if _, err := x.invs.Get(x.ctx, ids[0]); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the oldest = %v, want removed", err)
	}
	if _, err := x.invs.Get(x.ctx, ids[1]); err != nil {
		t.Errorf("the second oldest = %v, want kept", err)
	}
}

// A run at cluster access records who allowed it, by default its asker;
// a continuation names a finished investigation of the same Incident
// (plan decision 18).
func TestInvestigations_AccessAndContinues(t *testing.T) {
	x := newInvWorld(t)
	id := x.incident(rule("r", resource.SeverityCritical, nil))
	at := func(spec resource.InvestigationSpec) (resource.Investigation, error) {
		spec.Purpose, spec.Trigger = resource.PurposeDiagnosis, resource.TriggerOnDemand
		return x.w.Create(x.ctx, resource.Investigation{
			Metadata: resource.Metadata{OwnerRefs: []resource.OwnerRef{{Kind: resource.KindIncident, ID: id}}},
			Spec:     spec, Status: resource.InvestigationStatus{RequestedBy: "alice"},
		})
	}
	first, err := at(resource.InvestigationSpec{Access: resource.AccessCluster})
	if err != nil {
		t.Fatal(err)
	}
	if first.Status.AccessBy != "alice" || first.Status.AccessAt == nil || !first.Status.AccessAt.Equal(x.now) {
		t.Errorf("accessBy %q at %v", first.Status.AccessBy, first.Status.AccessAt)
	}
	// Active: it can't be continued yet; nor can an unknown one.
	if _, err := x.w.Cancel(x.ctx, first.Metadata.ID, "x"); err != nil {
		t.Fatal(err)
	}
	if _, err := at(resource.InvestigationSpec{Continues: "01a00000-0000-7000-8000-000000000000"}); !errors.Is(err, resource.ErrValidation) {
		t.Errorf("continuing an unknown one: %v", err)
	}
	next, err := at(resource.InvestigationSpec{Access: resource.AccessCluster, Continues: first.Metadata.ID})
	if err != nil || next.Spec.Continues != first.Metadata.ID {
		t.Fatalf("continuing the cancelled one: %v %+v", err, next.Spec)
	}
	other := x.incident(rule("r2", resource.SeverityCritical, nil))
	if other != id {
		if _, err := x.w.Cancel(x.ctx, next.Metadata.ID, "x"); err != nil {
			t.Fatal(err)
		}
		_, err := x.w.Create(x.ctx, resource.Investigation{
			Metadata: resource.Metadata{OwnerRefs: []resource.OwnerRef{{Kind: resource.KindIncident, ID: other}}},
			Spec:     resource.InvestigationSpec{Purpose: resource.PurposeDiagnosis, Trigger: resource.TriggerOnDemand, Continues: first.Metadata.ID},
			Status:   resource.InvestigationStatus{RequestedBy: "alice"},
		})
		if !errors.Is(err, resource.ErrValidation) {
			t.Errorf("continuing another Incident's: %v", err)
		}
	}
}
