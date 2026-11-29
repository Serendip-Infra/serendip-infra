package reconcile_test

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// ownersMap answers Owners from a fixed tree.
type ownersMap map[graph.ResourceRef][]graph.ResourceRef

func (m ownersMap) Owners(_ context.Context, ref graph.ResourceRef) ([]graph.ResourceRef, error) {
	return m[ref], nil
}

// corrWorld: Project p1 with Applications app1 (Components web, api)
// and app2 (Component db), Environments dev and prod; a clock.
type corrWorld struct {
	t         *testing.T
	ctx       context.Context
	incidents *sqlite.Store[resource.IncidentSpec, resource.IncidentStatus]
	c         *reconcile.IncidentCorrelator
	now       time.Time
	marked    map[string]string
	n         int
}

func newCorrWorld(t *testing.T) *corrWorld {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "incidents.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	ref := func(k resource.Kind, id string) graph.ResourceRef { return graph.ResourceRef{Kind: k, ID: id} }
	owners := ownersMap{
		ref(resource.KindComponent, "web"):    {ref(resource.KindApplication, "app1")},
		ref(resource.KindComponent, "api"):    {ref(resource.KindApplication, "app1")},
		ref(resource.KindComponent, "db"):     {ref(resource.KindApplication, "app2")},
		ref(resource.KindApplication, "app1"): {ref(resource.KindProject, "p1")},
		ref(resource.KindApplication, "app2"): {ref(resource.KindProject, "p1")},
	}
	w := &corrWorld{t: t, ctx: ctx, now: time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC), marked: map[string]string{}}
	w.incidents = sqlite.NewStore[resource.IncidentSpec, resource.IncidentStatus](db, resource.KindIncident).
		SetResourceUniqueKey(resource.IncidentNumberKey)
	w.c = reconcile.NewIncidentCorrelator(reconcile.IncidentCorrelatorOptions{
		Incidents: w.incidents,
		Owners:    owners,
		Next:      func(ctx context.Context) (int64, error) { return sqlite.NextSequence(ctx, db, "incident") },
		SetAlertIncident: func(_ context.Context, alertID, incidentID string) error {
			w.marked[alertID] = incidentID
			return nil
		},
		Now: func() time.Time { return w.now },
	})
	return w
}

func rule(id string, sev resource.Severity, in *resource.AlertRuleIncidents) resource.AlertRule {
	return resource.AlertRule{Metadata: resource.Metadata{ID: id, Name: id}, Spec: resource.AlertRuleSpec{Severity: sev, Summary: id + " fired", Incidents: in}}
}

// fire is a firing Alert of r on comp in env.
func (w *corrWorld) fire(r resource.AlertRule, comp, env string) resource.Alert {
	w.n++
	return resource.Alert{
		Metadata: resource.Metadata{ID: fmt.Sprintf("alert-%d", w.n)},
		Spec:     resource.AlertSpec{RuleID: r.Metadata.ID, ComponentID: comp, EnvironmentID: env, Severity: r.Spec.Severity, Summary: r.Spec.Summary},
		Status:   resource.AlertStatus{State: resource.AlertFiring, StartedAt: w.now},
	}
}

func (w *corrWorld) place(r resource.AlertRule, a resource.Alert) reconcile.Placed {
	w.t.Helper()
	p, err := w.c.Place(w.ctx, r, a, []string{"ch1"})
	if err != nil {
		w.t.Fatalf("Place(%s) = %v", a.Metadata.ID, err)
	}
	if w.marked[a.Metadata.ID] != p.IncidentID {
		w.t.Errorf("Alert %s marked %q, want %q", a.Metadata.ID, w.marked[a.Metadata.ID], p.IncidentID)
	}
	return p
}

func (w *corrWorld) get(id string) resource.Incident {
	w.t.Helper()
	i, err := w.incidents.Get(w.ctx, id)
	if err != nil {
		w.t.Fatal(err)
	}
	return i
}

func byApp(minutes int) *resource.AlertRuleIncidents {
	return &resource.AlertRuleIncidents{Grouping: resource.GroupingApplicationEnvironment, WindowMinutes: minutes}
}

// Criteria 1 and 3: a critical rule opens an Incident; by default (as in
// Sentinel) each Alert opens its own; a warning rule makes none.
func TestCorrelator_Defaults(t *testing.T) {
	w := newCorrWorld(t)
	crit := rule("r-crit", resource.SeverityCritical, nil)
	if !w.c.Wants(crit) || w.c.Wants(rule("r-warn", resource.SeverityWarning, nil)) {
		t.Fatal("by default a critical rule makes Incidents and a warning one doesn't")
	}
	p1 := w.place(crit, w.fire(crit, "web", "dev"))
	p2 := w.place(crit, w.fire(crit, "api", "dev"))
	if !p1.Opened || !p2.Opened || p1.IncidentID == p2.IncidentID {
		t.Fatalf("placed %+v, %+v; want two new Incidents (no grouping by default)", p1, p2)
	}
	i := w.get(p1.IncidentID)
	if i.Metadata.Name != "INC-1" || i.Status.Number != 1 || i.Spec.Status != resource.IncidentNew || i.Spec.Severity != resource.IncidentHigh ||
		i.Spec.Title != "r-crit fired" || i.Status.OpenedBy != "rule:r-crit" || !i.Status.OpenedAt.Equal(w.now) {
		t.Errorf("incident = %+v / %+v", i.Spec, i.Status)
	}
	if len(i.Metadata.OwnerRefs) != 1 || i.Metadata.OwnerRefs[0] != (resource.OwnerRef{Kind: resource.KindProject, ID: "p1"}) {
		t.Errorf("owner = %v, want Project p1", i.Metadata.OwnerRefs)
	}
	if len(i.Status.Deliveries) != 1 || i.Status.Deliveries[0].Event != resource.DeliveryEventOpened || i.Status.Deliveries[0].State != resource.DeliveryPending {
		t.Errorf("deliveries = %+v, want one opening to ch1", i.Status.Deliveries)
	}
	want := []resource.Scope{{Kind: resource.KindComponent, ID: "web"}, {Kind: resource.KindApplication, ID: "app1"}, {Kind: resource.KindEnvironment, ID: "dev"}}
	if fmt.Sprint(i.Status.Affected) != fmt.Sprint(want) {
		t.Errorf("affected = %v, want %v", i.Status.Affected, want)
	}
	if a := i.Status.Alerts; len(a) != 1 || a[0].ApplicationID != "app1" || a[0].RuleID != "r-crit" || a[0].State != resource.AlertFiring {
		t.Errorf("alerts = %+v", a)
	}
	if w.get(p2.IncidentID).Status.Number != 2 {
		t.Error("the second Incident is INC-2")
	}
}

// Criterion 2: grouping by Application and Environment within the
// window; a new Incident after it, on another Environment or past 150.
func TestCorrelator_GroupsByApplicationEnvironment(t *testing.T) {
	w := newCorrWorld(t)
	r1 := rule("r1", resource.SeverityCritical, byApp(0))
	r2 := rule("r2", resource.SeverityCritical, byApp(60))
	first := w.place(r1, w.fire(r1, "web", "dev"))

	w.now = w.now.Add(30 * time.Minute)
	joined := w.place(r2, w.fire(r2, "api", "dev"))
	if joined.Opened || joined.IncidentID != first.IncidentID {
		t.Fatalf("second rule on app1/dev: %+v, want it to join %s", joined, first.IncidentID)
	}
	i := w.get(first.IncidentID)
	if len(i.Status.Alerts) != 2 || len(i.Status.Deliveries) != 1 {
		t.Errorf("alerts %d, deliveries %d; want 2 Alerts and still one notification", len(i.Status.Alerts), len(i.Status.Deliveries))
	}
	if other := w.place(r2, w.fire(r2, "web", "prod")); !other.Opened {
		t.Error("another Environment opens a new Incident")
	}
	if other := w.place(r2, w.fire(r2, "db", "dev")); !other.Opened {
		t.Error("another Application opens a new Incident")
	}
	// r2's window is an hour from the Incident's opening.
	w.now = w.now.Add(31 * time.Minute)
	if late := w.place(r2, w.fire(r2, "web", "dev")); !late.Opened {
		t.Error("after r2's window a new Incident opens")
	}
	// r1's default window is 5 hours: it still joins the newest match.
	if p := w.place(r1, w.fire(r1, "web", "dev")); p.Opened {
		t.Error("within r1's 5-hour window it joins")
	}
}

func TestCorrelator_Cap(t *testing.T) {
	w := newCorrWorld(t)
	r := rule("r", resource.SeverityCritical, &resource.AlertRuleIncidents{Grouping: resource.GroupingRule})
	first := w.place(r, w.fire(r, "web", "dev"))
	for i := 1; i < resource.MaxIncidentAlerts; i++ {
		if p := w.place(r, w.fire(r, "web", "dev")); p.IncidentID != first.IncidentID {
			t.Fatalf("Alert %d went to %s", i+1, p.IncidentID)
		}
	}
	if p := w.place(r, w.fire(r, "web", "dev")); !p.Opened {
		t.Error("the 151st Alert opens a new Incident")
	}
}

// Grouping by rule ignores the Application; a resolved or closed
// Incident takes no new Alerts.
func TestCorrelator_GroupsByRule(t *testing.T) {
	w := newCorrWorld(t)
	r := rule("r", resource.SeverityCritical, &resource.AlertRuleIncidents{Grouping: resource.GroupingRule})
	other := rule("other", resource.SeverityCritical, &resource.AlertRuleIncidents{Grouping: resource.GroupingRule})
	first := w.place(r, w.fire(r, "web", "dev"))
	if p := w.place(r, w.fire(r, "db", "prod")); p.IncidentID != first.IncidentID {
		t.Error("the same rule on another Application joins")
	}
	if p := w.place(other, w.fire(other, "web", "dev")); !p.Opened {
		t.Error("another rule opens its own")
	}
	i := w.get(first.IncidentID)
	i.Spec.Status = resource.IncidentResolved
	if _, err := w.incidents.Update(w.ctx, i); err != nil {
		t.Fatal(err)
	}
	if p := w.place(r, w.fire(r, "web", "dev")); !p.Opened {
		t.Error("a resolved Incident takes no new Alerts")
	}
}

// Severity follows the Alerts until a person pins it.
func TestCorrelator_Severity(t *testing.T) {
	w := newCorrWorld(t)
	yes := true
	warn := rule("warn", resource.SeverityWarning, &resource.AlertRuleIncidents{Create: &yes, Grouping: resource.GroupingApplicationEnvironment})
	crit := rule("crit", resource.SeverityCritical, byApp(0))
	p := w.place(warn, w.fire(warn, "web", "dev"))
	if got := w.get(p.IncidentID).Spec.Severity; got != resource.IncidentMedium {
		t.Fatalf("severity = %s, want medium from a warning", got)
	}
	w.place(crit, w.fire(crit, "api", "dev"))
	i := w.get(p.IncidentID)
	if i.Spec.Severity != resource.IncidentHigh {
		t.Errorf("severity = %s, want high after a critical joined", i.Spec.Severity)
	}
	if last := i.Status.Deliveries[len(i.Status.Deliveries)-1]; last.Event != resource.DeliveryEventSeverityRaised {
		t.Errorf("last delivery = %+v, want severityRaised", last)
	}

	p2 := w.place(warn, w.fire(warn, "web", "prod"))
	i = w.get(p2.IncidentID)
	i.Spec.Severity, i.Status.SeverityPinned = resource.IncidentLow, true
	if _, err := w.incidents.Update(w.ctx, i); err != nil {
		t.Fatal(err)
	}
	w.place(crit, w.fire(crit, "api", "prod"))
	if got := w.get(p2.IncidentID).Spec.Severity; got != resource.IncidentLow {
		t.Errorf("pinned severity = %s, want low to stay", got)
	}
}

// An Alert resolving and firing again is kept in step; a resolved
// Incident goes back to active; a closed one doesn't take it back.
func TestCorrelator_AlertChanged(t *testing.T) {
	w := newCorrWorld(t)
	r := rule("r", resource.SeverityCritical, nil)
	a := w.fire(r, "web", "dev")
	p := w.place(r, a)
	a.Status.IncidentID = p.IncidentID

	w.now = w.now.Add(10 * time.Minute)
	res := w.now
	a.Status.State, a.Status.ResolvedAt = resource.AlertResolved, &res
	if took, err := w.c.AlertChanged(w.ctx, a, nil); err != nil || !took {
		t.Fatalf("AlertChanged(resolved) = %v, %v", took, err)
	}
	i := w.get(p.IncidentID)
	if x := i.Status.Alerts[0]; x.State != resource.AlertResolved || x.ResolvedAt == nil || len(i.Status.Firing()) != 0 {
		t.Errorf("copy = %+v, want resolved", x)
	}
	version := i.Metadata.ResourceVersion
	if _, err := w.c.AlertChanged(w.ctx, a, nil); err != nil || w.get(p.IncidentID).Metadata.ResourceVersion != version {
		t.Error("the same change again writes nothing")
	}

	i.Spec.Status = resource.IncidentResolved
	if _, err := w.incidents.Update(w.ctx, i); err != nil {
		t.Fatal(err)
	}
	a.Status.State, a.Status.ResolvedAt = resource.AlertFiring, nil
	if took, _ := w.c.AlertChanged(w.ctx, a, []string{"ch1"}); !took {
		t.Fatal("a resolved Incident takes its Alert firing again")
	}
	if i = w.get(p.IncidentID); i.Spec.Status != resource.IncidentActive || i.Status.Alerts[0].State != resource.AlertFiring {
		t.Errorf("status %s, copy %s; want active and firing", i.Spec.Status, i.Status.Alerts[0].State)
	}
	if last := i.Status.Deliveries[len(i.Status.Deliveries)-1]; last.Event != resource.DeliveryEventReopened || last.ChannelID != "ch1" {
		t.Errorf("last delivery = %+v, want a reopening to ch1", last)
	}

	i.Spec.Status = resource.IncidentClosed
	if _, err := w.incidents.Update(w.ctx, i); err != nil {
		t.Fatal(err)
	}
	if took, err := w.c.AlertChanged(w.ctx, a, nil); err != nil || took {
		t.Errorf("closed: took=%v err=%v; want the Alert placed again", took, err)
	}
	gone := a
	gone.Status.IncidentID = "no-such-incident"
	if took, err := w.c.AlertChanged(w.ctx, gone, nil); err != nil || took {
		t.Errorf("a deleted Incident: took=%v err=%v", took, err)
	}
}

// A platform Alert (no Component) makes a platform Incident, and groups
// only with platform ones.
func TestCorrelator_Platform(t *testing.T) {
	w := newCorrWorld(t)
	disk := rule("disk", resource.SeverityCritical, &resource.AlertRuleIncidents{Grouping: resource.GroupingRule})
	p := w.place(disk, w.fire(disk, "", ""))
	if i := w.get(p.IncidentID); len(i.Metadata.OwnerRefs) != 0 || len(i.Status.Affected) != 0 {
		t.Errorf("platform incident owners %v affected %v; want none", i.Metadata.OwnerRefs, i.Status.Affected)
	}
	if again := w.place(disk, w.fire(disk, "", "")); again.IncidentID != p.IncidentID {
		t.Error("a second platform Alert of the rule joins")
	}
	all, _ := w.incidents.List(w.ctx, store.ListOptions{})
	if len(all) != 1 {
		t.Errorf("incidents = %d, want 1", len(all))
	}
}
