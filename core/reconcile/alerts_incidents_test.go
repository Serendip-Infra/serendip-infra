package reconcile_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// incidentFixture is alertFixture with Incidents on (spec 028 T005).
type incidentFixture struct {
	*alertFixture
	incidents *sqlite.Store[resource.IncidentSpec, resource.IncidentStatus]
	nextErr   error
}

func newIncidentFixture(t *testing.T) *incidentFixture {
	t.Helper()
	f := &incidentFixture{alertFixture: newAlertFixture(t)}
	f.incidents = sqlite.NewStore[resource.IncidentSpec, resource.IncidentStatus](f.db, resource.KindIncident).
		SetResourceUniqueKey(resource.IncidentNumberKey)
	f.stores.Incidents = f.incidents
	f.e, f.d = reconcile.NewAlertEvaluator(reconcile.AlertEvaluatorOptions{
		Stores: f.stores, Provider: f.provider,
		Installed: func(context.Context) (bool, error) { return true, nil },
		NextIncident: func(ctx context.Context) (int64, error) {
			if f.nextErr != nil {
				return 0, f.nextErr
			}
			return sqlite.NextSequence(ctx, f.db, "incident")
		},
		Now: func() time.Time { return f.now },
	}, reconcile.DeliveryOptions{Notifier: f.notifier, ConsoleURL: func() string { return "http://localhost:8080" }})
	return f
}

func (f *incidentFixture) grouped(name, comp string) resource.AlertRule {
	f.t.Helper()
	r := f.rule(name, comp, f.channel)
	r.Spec.Incidents = &resource.AlertRuleIncidents{Grouping: resource.GroupingApplicationEnvironment}
	return mustV(f.rules.Update(f.ctx, r))
}

func (f *incidentFixture) allIncidents() []resource.Incident {
	f.t.Helper()
	return mustV(f.incidents.List(f.ctx, store.ListOptions{}))
}

// passes runs the delivery loop n times a few seconds apart: a channel
// sends one message a second.
func (f *incidentFixture) passes(n int) {
	for i := 0; i < n; i++ {
		f.now = f.now.Add(2 * time.Second)
		f.d.Pass(f.ctx)
	}
}

func (f *incidentFixture) fireAll(comps ...string) {
	f.t.Helper()
	for _, c := range comps {
		f.provider.set(c, 5)
	}
	f.tick(0)
	f.tick(time.Minute)
}

// A burst on one Application and Environment, grouped: one Incident,
// one notification, and the Alerts send nothing of their own.
func TestAlertIncidents_BurstIsOneNotification(t *testing.T) {
	f := newIncidentFixture(t)
	web, api, db := f.component("web"), f.component("api"), f.component("db")
	var rules []resource.AlertRule
	for _, c := range []struct{ name, id string }{{"web-cpu", web}, {"api-cpu", api}, {"db-cpu", db}} {
		rules = append(rules, f.grouped(c.name, c.id))
	}
	f.fireAll(web, api, db)

	incs := f.allIncidents()
	if len(incs) != 1 || len(incs[0].Status.Alerts) != 3 {
		t.Fatalf("incidents = %d (alerts %v), want one with 3", len(incs), incs)
	}
	for _, r := range rules {
		a := f.alertsOf(r.Metadata.ID)
		if len(a) != 1 || len(a[0].Status.Deliveries) != 0 || a[0].Status.IncidentID != incs[0].Metadata.ID {
			t.Errorf("rule %s's Alert = %+v, want no deliveries and the Incident", r.Metadata.Name, a)
		}
	}
	f.d.Pass(f.ctx)
	if n := f.notifier.count(); n != 1 {
		t.Fatalf("sent %d, want one notification for the Incident", n)
	}
	m := f.notifier.sent[0]
	if m.Incident == nil || m.Incident.Number != 1 || m.Incident.Alerts != 3 || m.Incident.Event != resource.DeliveryEventOpened ||
		m.ConsoleURL != "http://localhost:8080/incidents/"+incs[0].Metadata.ID || m.Severity != resource.SeverityCritical {
		t.Errorf("message = %+v / %+v", m, m.Incident)
	}
	if got := mustV(f.incidents.Get(f.ctx, incs[0].Metadata.ID)).Status.Deliveries; got[0].State != resource.DeliverySent {
		t.Errorf("the Incident's delivery = %+v, want sent", got)
	}

	// Resolving: the copies follow; still nothing from the Alerts.
	f.provider.set(web, 0)
	f.tick(time.Minute)
	inc := mustV(f.incidents.Get(f.ctx, incs[0].Metadata.ID))
	if len(inc.Status.Firing()) != 2 {
		t.Errorf("firing copies = %d, want 2 after web cleared", len(inc.Status.Firing()))
	}
	f.passes(3)
	if n := f.notifier.count(); n != 1 {
		t.Errorf("sent %d after a resolution inside an Incident, want still 1", n)
	}
}

// One notification for the Incident, not a second from the Alert; then a
// reopening is announced.
func TestAlertIncidents_OneNotificationThenReopened(t *testing.T) {
	f := newIncidentFixture(t)
	web := f.component("web")
	r := f.rule("web-cpu", web, f.channel)
	f.fireAll(web)
	a := f.alertsOf(r.Metadata.ID)[0]
	if a.Status.IncidentID == "" || len(a.Status.Deliveries) != 0 {
		t.Fatalf("alert = %+v", a.Status)
	}
	f.passes(2)
	if n := f.notifier.count(); n != 1 {
		t.Fatalf("sent %d, want 1", n)
	}
	// The Alert resolves and fires again: the Incident (resolved by a
	// person meanwhile) reopens and says so.
	f.provider.set(web, 0)
	f.tick(time.Minute)
	inc := mustV(f.incidents.Get(f.ctx, a.Status.IncidentID))
	inc.Spec.Status = resource.IncidentResolved
	inc.Spec.Resolution = &resource.IncidentResolution{Summary: "fixed"}
	mustV(f.incidents.Update(f.ctx, inc))
	f.provider.set(web, 5)
	f.tick(time.Minute)
	if got := mustV(f.incidents.Get(f.ctx, a.Status.IncidentID)); got.Spec.Status != resource.IncidentActive {
		t.Fatalf("incident status = %s, want active again", got.Spec.Status)
	}
	f.passes(2)
	if n := f.notifier.count(); n != 2 || f.notifier.sent[1].Incident == nil || f.notifier.sent[1].Incident.Event != resource.DeliveryEventReopened {
		t.Errorf("sent %d (%+v), want a reopening as the second", n, f.notifier.sent)
	}
}

// By default (no grouping) each critical Alert opens its own Incident.
func TestAlertIncidents_DefaultEachItsOwn(t *testing.T) {
	f := newIncidentFixture(t)
	web, api := f.component("web"), f.component("api")
	f.rule("web-cpu", web, f.channel)
	f.rule("api-cpu", api, f.channel)
	f.fireAll(web, api)
	if n := len(f.allIncidents()); n != 2 {
		t.Fatalf("incidents = %d, want 2", n)
	}
	f.passes(3)
	if n := f.notifier.count(); n != 2 {
		t.Errorf("sent %d, want 2", n)
	}
}

// Below the threshold, and when placing fails, the Alert notifies by
// itself, exactly as before.
func TestAlertIncidents_FallBackToTheAlert(t *testing.T) {
	f := newIncidentFixture(t)
	web, api := f.component("web"), f.component("api")
	warn := f.rule("web-warn", web, f.channel)
	warn.Spec.Severity = resource.SeverityWarning
	mustV(f.rules.Update(f.ctx, warn))
	crit := f.rule("api-cpu", api, f.channel)
	f.nextErr = errors.New("no numbers today")
	f.fireAll(web, api)

	if n := len(f.allIncidents()); n != 0 {
		t.Fatalf("incidents = %d, want none", n)
	}
	for _, r := range []resource.AlertRule{warn, crit} {
		a := f.alertsOf(r.Metadata.ID)
		if len(a) != 1 || len(a[0].Status.Deliveries) != 1 || a[0].Status.Deliveries[0].Event != resource.DeliveryEventFiring {
			t.Errorf("rule %s: %+v, want the Alert's own firing delivery", r.Metadata.Name, a)
		}
	}
	f.passes(3)
	if n := f.notifier.count(); n != 2 {
		t.Errorf("sent %d, want 2 Alert notifications", n)
	}
	for _, m := range f.notifier.sent {
		if m.Incident != nil {
			t.Errorf("an Incident message was sent: %+v", m)
		}
	}
}

// A silenced opening rule silences its Incident's notifications too.
func TestAlertIncidents_Silence(t *testing.T) {
	f := newIncidentFixture(t)
	web := f.component("web")
	r := f.rule("web-cpu", web, f.channel)
	r.Status.Silence = &resource.AlertSilence{By: "ana", Reason: "deploying", Until: f.now.Add(time.Hour)}
	mustV(f.rules.Update(f.ctx, r))
	f.fireAll(web)
	f.d.Pass(f.ctx)
	if n := f.notifier.count(); n != 0 {
		t.Errorf("sent %d while the rule is silenced, want 0", n)
	}
	if ds := f.allIncidents()[0].Status.Deliveries; ds[0].State != resource.DeliverySilenced {
		t.Errorf("delivery = %+v, want silenced", ds)
	}
}

// Alert retention keeps Alerts in an Incident that isn't closed (RP-117).
func TestAlertIncidents_RetentionKeepsOpenIncidentsAlerts(t *testing.T) {
	f := newIncidentFixture(t)
	web := f.component("web")
	r := f.rule("web-cpu", web, f.channel)
	f.fireAll(web)
	f.provider.set(web, 0)
	f.tick(time.Minute)
	a := f.alertsOf(r.Metadata.ID)[0]
	if a.Status.State != resource.AlertResolved || a.Status.IncidentID == "" {
		t.Fatalf("alert = %+v", a.Status)
	}
	cutoff := f.now.Add(time.Hour)
	if n, err := sqlite.PurgeResolvedAlerts(f.ctx, f.db, nil, cutoff, 10); err != nil || n != 0 {
		t.Fatalf("purge with the Incident open = %d, %v; want 0", n, err)
	}
	inc := mustV(f.incidents.Get(f.ctx, a.Status.IncidentID))
	inc.Spec.Status, inc.Spec.Classification = resource.IncidentClosed, resource.ClassFalsePositive
	mustV(f.incidents.Update(f.ctx, inc))
	if n, err := sqlite.PurgeResolvedAlerts(f.ctx, f.db, nil, cutoff, 10); err != nil || n != 1 {
		t.Fatalf("purge with the Incident closed = %d, %v; want 1", n, err)
	}
}

// Incident retention runs in Alert retention's hourly pass, with a
// year's cutoff (spec 028 T006).
func TestAlertIncidents_RetentionPass(t *testing.T) {
	f := newIncidentFixture(t)
	var cutoffs []time.Time
	f.e, f.d = reconcile.NewAlertEvaluator(reconcile.AlertEvaluatorOptions{
		Stores: f.stores, Provider: f.provider,
		Installed:    func(context.Context) (bool, error) { return true, nil },
		Purge:        func(context.Context, time.Time, int) (int, error) { return 0, nil },
		NextIncident: func(ctx context.Context) (int64, error) { return sqlite.NextSequence(ctx, f.db, "incident") },
		PurgeIncidents: func(_ context.Context, cutoff time.Time, limit int) (int, error) {
			if limit != reconcile.IncidentRetentionBatch {
				t.Errorf("limit = %d", limit)
			}
			cutoffs = append(cutoffs, cutoff)
			return 0, nil
		},
		Now: func() time.Time { return f.now },
	}, reconcile.DeliveryOptions{Notifier: f.notifier})
	f.tick(0)
	f.tick(time.Minute)
	if len(cutoffs) != 1 || !cutoffs[0].Equal(f.now.Add(-time.Minute-reconcile.IncidentRetention)) {
		t.Fatalf("cutoffs = %v, want one, a year before the first tick", cutoffs)
	}
	f.tick(time.Hour)
	if len(cutoffs) != 2 {
		t.Errorf("passes = %d after an hour, want 2", len(cutoffs))
	}
}

// Spec 029 end to end in the evaluator: a rule with investigate on opens
// an Incident with a pending automatic Investigation; its success is one
// investigated notification on the Incident's channel, with the summary.
func TestAlertIncidents_AutomaticInvestigationNotifies(t *testing.T) {
	f := newIncidentFixture(t)
	invs := sqlite.NewStore[resource.InvestigationSpec, resource.InvestigationStatus](f.db, resource.KindInvestigation)
	f.stores.Investigations = invs
	f.e, f.d = reconcile.NewAlertEvaluator(reconcile.AlertEvaluatorOptions{
		Stores: f.stores, Provider: f.provider,
		Installed:    func(context.Context) (bool, error) { return true, nil },
		NextIncident: func(ctx context.Context) (int64, error) { return sqlite.NextSequence(ctx, f.db, "incident") },
		Now:          func() time.Time { return f.now },
	}, reconcile.DeliveryOptions{Notifier: f.notifier, ConsoleURL: func() string { return "http://localhost:8080" }})
	web := f.component("web")
	r := f.grouped("web-cpu", web)
	r.Spec.Incidents.Investigate = true
	mustV(f.rules.Update(f.ctx, r))
	f.fireAll(web)
	f.d.Pass(f.ctx)
	if n := f.notifier.count(); n != 1 {
		t.Fatalf("sent %d, want the opening", n)
	}
	all := mustV(invs.List(f.ctx, store.ListOptions{}))
	if len(all) != 1 || all[0].Status.State != resource.InvestigationPending {
		t.Fatalf("investigations = %+v, want one pending", all)
	}
	w := f.e.Investigations()
	c := mustV(w.Claim(f.ctx, all[0].Metadata.ID, resource.InvestigationRunner{Type: resource.RunnerBuiltIn, Principal: "system"}))
	mustV(w.Submit(f.ctx, all[0].Metadata.ID, c.Status.Lease.ClaimID, reconcile.InvestigationResult{
		Report: resource.InvestigationReport{Summary: "web's CPU limit is too low", Result: resource.ResultRootCauseIdentified},
	}))
	f.passes(2)
	if n := f.notifier.count(); n != 2 {
		t.Fatalf("sent %d, want the opening and one investigated", n)
	}
	m := f.notifier.sent[1]
	if m.Event != resource.DeliveryEventInvestigated || m.Incident == nil || m.Incident.Investigation == nil ||
		m.Incident.Investigation.ID != all[0].Metadata.ID || m.Detail != "web's CPU limit is too low" {
		t.Errorf("message = %+v / %+v", m, m.Incident)
	}
	f.passes(3)
	if n := f.notifier.count(); n != 2 {
		t.Errorf("sent %d later, want still 2", n)
	}
}
