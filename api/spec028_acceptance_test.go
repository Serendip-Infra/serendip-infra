package api_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/notify"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 028 T011: the acceptance criteria end to end. Alerts come from the
// real evaluator over a fake condition source; it shares its correlator
// and delivery loop with the API server, as serendipd wires them
// (cmd/serendipd/alerts.go). Everything a person or agent does goes
// through the API. Criterion 13 (parity) is the CLI's, MCP's and the
// console's own tests; 15 is the L480's (T013).

// condSource answers alert conditions from a value per Component.
type condSource struct {
	reconcile.ObservabilityProvider
	mu     sync.Mutex
	values map[string]float64
}

func (c *condSource) set(comp string, v float64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.values[comp] = v
}

func (c *condSource) EvaluateCondition(_ context.Context, t reconcile.LogTarget, _ resource.AlertCondition, _ time.Duration) (reconcile.ConditionValue, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v := c.values[t.Component.Metadata.ID]
	return reconcile.ConditionValue{Value: v, Current: v}, nil
}

// sentLog records every notification sent.
type sentLog struct {
	mu   sync.Mutex
	msgs []notify.Message
}

func (s *sentLog) Deliver(_ context.Context, _ notify.Target, m notify.Message) notify.Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.msgs = append(s.msgs, m)
	return notify.Result{State: resource.DeliverySent}
}

func (s *sentLog) all() []notify.Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.msgs)
}

// world028e is world028 with the evaluator running on a clock of its own.
type world028e struct {
	*world028
	mu      sync.Mutex
	now     time.Time
	src     *condSource
	sent    *sentLog
	e       *reconcile.AlertEvaluator
	loop    *reconcile.DeliveryLoop
	channel string
	deps    store.Store[resource.DeploymentSpec, resource.DeploymentStatus]
}

func newWorld028e(t *testing.T) *world028e {
	t.Helper()
	people["tok-responder"] = identity.Principal{Subject: "sub-responder", Name: "responder"}
	t.Cleanup(func() { delete(people, "tok-responder") })
	d := newDeployWorld(t)
	w := &world028e{
		world028: &world028{deployWorld: d, alerts: sqlite.NewStore[resource.AlertSpec, resource.AlertStatus](d.db, resource.KindAlert)},
		// An hour behind the wall clock: the API's own writes (audit
		// rows, comments) land after the Incidents the evaluator opens.
		now: time.Now().UTC().Add(-time.Hour),
		src: &condSource{values: map[string]float64{}}, sent: &sentLog{},
	}
	d.send(t, "tok-owner", http.MethodPost, "/v1/authorization/roleAssignments",
		assignment(resource.PrincipalPerson, "sub-responder", policy.IncidentResponderRoleID, resource.Scope{Kind: resource.KindProject, ID: d.proj}), http.StatusCreated)
	w.wire(t)
	w.channel = w.mkAs("tok-owner", "/v1/notificationchannels", webhookChannel("ops", d.proj, true, nil))
	// web runs in dev.
	w.deployed(t, w.web, w.dev)
	return w
}

// send is deployWorld's do with a wanted code (world028's, reachable
// before world028 exists).
func (d *deployWorld) send(t *testing.T, token, method, path string, body any, want int) []byte {
	t.Helper()
	got := d.do(token, method, path, body)
	if got.Code != want {
		t.Fatalf("%s %s %s: %d, want %d (%s)", people[token].Name, method, path, got.Code, want, strings.TrimSpace(got.Body.String()))
	}
	return got.Body.Bytes()
}

// wire builds the evaluator and delivery loop over w.db and a server
// sharing their correlator: what serendipd does at start.
func (w *world028e) wire(t *testing.T) {
	t.Helper()
	db, bus := w.db, w.bus
	w.deps = sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](db, resource.KindDeployment).SetBus(bus)
	stores := reconcile.AlertStores{
		Rules:        sqlite.NewStore[resource.AlertRuleSpec, resource.AlertRuleStatus](db, resource.KindAlertRule).SetBus(bus),
		Alerts:       sqlite.NewStore[resource.AlertSpec, resource.AlertStatus](db, resource.KindAlert).SetBus(bus),
		Channels:     sqlite.NewStore[resource.NotificationChannelSpec, resource.NotificationChannelStatus](db, resource.KindNotificationChannel).SetBus(bus),
		SMTP:         sqlite.NewStore[resource.SMTPServerSpec, resource.SMTPServerStatus](db, resource.KindSMTPServer).SetBus(bus),
		Deployments:  w.deps,
		Components:   sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent).SetBus(bus),
		Environments: sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment).SetBus(bus),
		Applications: sqlite.NewStore[resource.ApplicationSpec, resource.ApplicationStatus](db, resource.KindApplication).SetBus(bus),
		Projects:     sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject).SetBus(bus),
		Owners:       graph.NewSQLiteGraph(db),
		Incidents: sqlite.NewStore[resource.IncidentSpec, resource.IncidentStatus](db, resource.KindIncident).
			SetBus(bus).SetResourceUniqueKey(resource.IncidentNumberKey),
	}
	w.e, w.loop = reconcile.NewAlertEvaluator(reconcile.AlertEvaluatorOptions{
		Stores: stores, Provider: w.src,
		Installed: func(context.Context) (bool, error) { return true, nil },
		Purge: func(ctx context.Context, cutoff time.Time, limit int) (int, error) {
			return sqlite.PurgeResolvedAlerts(ctx, db, bus, cutoff, limit)
		},
		NextIncident: func(ctx context.Context) (int64, error) {
			return sqlite.NextSequence(ctx, db, resource.IncidentSequence)
		},
		PurgeIncidents: func(ctx context.Context, cutoff time.Time, limit int) (int, error) {
			return sqlite.PurgeClosedIncidents(ctx, db, bus, cutoff, limit)
		},
		Now: w.clock,
	}, reconcile.DeliveryOptions{Notifier: w.sent, ConsoleURL: func() string { return "http://localhost:8080" }})
	w.alerts = stores.Alerts
	secrets := sqlite.NewStore[resource.SecretSpec, resource.SecretStatus](db, resource.KindSecret).SetBus(bus)
	w.h = api.NewServer(db, bus, map[string]string{"key-ci": "ci"}, &fakeAuthn{tokens: people},
		reconcile.NewSecretReconciler(secrets, newFakeSecretsProvider()), nil, nil,
		api.WithIncidentCorrelator(w.e.Incidents()), api.WithIncidentDelivery(w.loop.EnqueueIncident)).Handler
}

func (w *world028e) clock() time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.now
}

func (w *world028e) advance(d time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.now = w.now.Add(d)
}

func (w *world028e) tick(t *testing.T, d time.Duration) {
	t.Helper()
	w.advance(d)
	if err := w.e.Tick(evaluatorCtx()); err != nil {
		t.Fatal(err)
	}
}

// evaluatorCtx is the context Run gives a tick: the evaluator's own
// audit identity.
func evaluatorCtx() context.Context {
	return audit.WithInterface(audit.WithActor(context.Background(), reconcile.AlertsActor), reconcile.InterfaceName)
}

// fire sets comp's value and lets the evaluator see it.
func (w *world028e) fire(t *testing.T, comp string, v float64) {
	t.Helper()
	w.src.set(comp, v)
	w.tick(t, 0)
	w.tick(t, time.Minute)
}

// deliver runs the delivery loop a few times: a channel sends one
// message a second.
func (w *world028e) deliver() {
	for range 4 {
		w.advance(2 * time.Second)
		w.loop.Pass(evaluatorCtx())
	}
}

// deployed stores comp's Deployment in env (as the pipeline would).
func (w *world028e) deployed(t *testing.T, comp, env string) string {
	t.Helper()
	spec := resource.DeploymentSpec{Component: comp, Release: "r1"}
	dep, err := w.deps.Create(audit.WithActor(context.Background(), "person:devops"), resource.Deployment{
		Metadata: resource.Metadata{Name: "d-" + comp[len(comp)-6:] + "-" + env[len(env)-4:],
			OwnerRefs: []resource.OwnerRef{{Kind: resource.KindEnvironment, ID: env}}, Relationships: resource.DeploymentRelationships(spec)},
		Spec: spec,
	})
	if err != nil {
		t.Fatal(err)
	}
	return dep.Metadata.ID
}

// comp creates a Component of the Application through the API, deployed
// in dev.
func (w *world028e) comp(t *testing.T, name string, spec map[string]any) string {
	t.Helper()
	if spec == nil {
		spec = map[string]any{"image": name + ":1"}
	}
	id := w.mkAs("tok-devops", "/v1/components", map[string]any{
		"metadata": map[string]any{"name": name, "ownerRefs": []any{map[string]any{"kind": "Application", "id": w.app}}}, "spec": spec})
	w.deployed(t, id, w.dev)
	return id
}

// rule creates an alert rule on comp in env through the API.
func (w *world028e) rule(t *testing.T, name, comp, env string, sev resource.Severity, inc *resource.AlertRuleIncidents) string {
	t.Helper()
	body := alertRule(name, resource.Scope{Kind: resource.KindComponent, ID: comp}, env, w.channel)
	spec := body["spec"].(resource.AlertRuleSpec)
	spec.Severity, spec.Incidents = sev, inc
	body["spec"] = spec
	return w.mkAs("tok-owner", "/v1/alertrules", body)
}

func grouped() *resource.AlertRuleIncidents {
	return &resource.AlertRuleIncidents{Grouping: resource.GroupingApplicationEnvironment}
}

func (w *world028e) incidents(t *testing.T, token string) []resource.Incident {
	t.Helper()
	var list []resource.Incident
	if err := json.Unmarshal(w.send(t, token, http.MethodGet, "/v1/incidents", nil, http.StatusOK), &list); err != nil {
		t.Fatal(err)
	}
	return list
}

// alertOf is rule's one Alert.
func (w *world028e) alertOf(t *testing.T, rule string) resource.Alert {
	t.Helper()
	list, err := w.alerts.List(context.Background(), store.ListOptions{OwnerID: rule})
	if err != nil || len(list) != 1 {
		t.Fatalf("rule %s has %d Alerts (%v), want 1", rule, len(list), err)
	}
	return list[0]
}

// incidentMessages counts what was sent about Incidents and about Alerts
// on their own.
func incidentMessages(msgs []notify.Message) (incidents, alerts int) {
	for _, m := range msgs {
		if m.Incident != nil {
			incidents++
		} else {
			alerts++
		}
	}
	return
}

// TestSpec028Criterion1_AnAlertOpensAnIncident: a critical rule firing on
// a Component opens one new, high Incident listing the Alert and what it
// affects, and one notification goes out, for the Incident.
func TestSpec028Criterion1_AnAlertOpensAnIncident(t *testing.T) {
	w := newWorld028e(t)
	rule := w.rule(t, "web-cpu", w.web, w.dev, resource.SeverityCritical, nil)
	w.fire(t, w.web, 5)

	list := w.incidents(t, "tok-owner")
	if len(list) != 1 {
		t.Fatalf("%d Incidents, want 1", len(list))
	}
	inc := list[0]
	a := w.alertOf(t, rule)
	if inc.Spec.Status != resource.IncidentNew || inc.Spec.Severity != resource.IncidentHigh || inc.Status.OpenedBy != "rule:"+rule {
		t.Errorf("Incident %s %s opened by %q; want new, high, by the rule", inc.Spec.Status, inc.Spec.Severity, inc.Status.OpenedBy)
	}
	if len(inc.Status.Alerts) != 1 || inc.Status.Alerts[0].AlertID != a.Metadata.ID || a.Status.IncidentID != inc.Metadata.ID {
		t.Errorf("Alerts %+v, the Alert's Incident %q", inc.Status.Alerts, a.Status.IncidentID)
	}
	want := []resource.Scope{{Kind: resource.KindComponent, ID: w.web}, {Kind: resource.KindApplication, ID: w.app}, {Kind: resource.KindEnvironment, ID: w.dev}}
	if !slices.Equal(inc.Status.Affected, want) {
		t.Errorf("affected %v, want %v", inc.Status.Affected, want)
	}
	w.deliver()
	msgs := w.sent.all()
	if i, al := incidentMessages(msgs); i != 1 || al != 0 {
		t.Fatalf("sent %d about the Incident and %d about Alerts, want 1 and 0", i, al)
	}
	if m := msgs[0].Incident; m.Number != inc.Status.Number || m.Event != resource.DeliveryEventOpened {
		t.Errorf("message %+v", m)
	}
}

// TestSpec028Criterion2_Grouping: grouped rules on one Application and
// Environment share an Incident and one notification; ungrouped ones
// don't; past the window, or in another Environment, a new one opens.
func TestSpec028Criterion2_Grouping(t *testing.T) {
	t.Run("grouped: one Incident, one notification; then another Environment and past the window", func(t *testing.T) {
		w := newWorld028e(t)
		apiComp := w.comp(t, "api", nil)
		web := w.rule(t, "web-cpu", w.web, w.dev, resource.SeverityCritical, grouped())
		api := w.rule(t, "api-cpu", apiComp, w.dev, resource.SeverityCritical, grouped())
		w.fire(t, w.web, 5)
		w.fire(t, apiComp, 5)
		list := w.incidents(t, "tok-owner")
		if len(list) != 1 || len(list[0].Status.Alerts) != 2 {
			t.Fatalf("Incidents %d (first has %d Alerts), want one with 2", len(list), len(list[0].Status.Alerts))
		}
		first := list[0]
		if w.alertOf(t, web).Status.IncidentID != first.Metadata.ID || w.alertOf(t, api).Status.IncidentID != first.Metadata.ID {
			t.Error("the Alerts don't name the shared Incident")
		}
		w.deliver()
		if i, al := incidentMessages(w.sent.all()); i != 1 || al != 0 {
			t.Errorf("sent %d about Incidents and %d about Alerts, want 1 and 0", i, al)
		}

		// web in staging: another Environment, another Incident.
		w.deployed(t, w.web, w.staging)
		w.rule(t, "web-cpu-staging", w.web, w.staging, resource.SeverityCritical, grouped())
		w.tick(t, time.Minute)
		w.tick(t, time.Minute)
		if list := w.incidents(t, "tok-owner"); len(list) != 2 {
			t.Fatalf("after staging fired: %d Incidents, want 2", len(list))
		}

		// Past the 5-hour window, a new rule on dev opens its own.
		db := w.comp(t, "db", nil)
		w.advance(5*time.Hour + time.Minute)
		w.rule(t, "db-cpu", db, w.dev, resource.SeverityCritical, grouped())
		w.fire(t, db, 5)
		list = w.incidents(t, "tok-owner")
		if len(list) != 3 || len(w.get(t, first.Metadata.ID).Status.Alerts) != 2 {
			t.Fatalf("after the window: %d Incidents, want 3, the first still with 2 Alerts", len(list))
		}
		w.deliver()
		if i, al := incidentMessages(w.sent.all()); i != 3 || al != 0 {
			t.Errorf("sent %d about Incidents and %d about Alerts, want 3 and 0", i, al)
		}
	})

	t.Run("the default, no grouping: each Alert its own Incident", func(t *testing.T) {
		w := newWorld028e(t)
		apiComp := w.comp(t, "api", nil)
		w.rule(t, "web-cpu", w.web, w.dev, resource.SeverityCritical, nil)
		w.rule(t, "api-cpu", apiComp, w.dev, resource.SeverityCritical, nil)
		w.fire(t, w.web, 5)
		w.fire(t, apiComp, 5)
		if list := w.incidents(t, "tok-owner"); len(list) != 2 || len(list[0].Status.Alerts) != 1 || len(list[1].Status.Alerts) != 1 {
			t.Fatalf("%d Incidents, want 2 of one Alert each", len(list))
		}
		w.deliver()
		if i, al := incidentMessages(w.sent.all()); i != 2 || al != 0 {
			t.Errorf("sent %d about Incidents and %d about Alerts, want 2 and 0", i, al)
		}
	})
}

// TestSpec028Criterion3_BelowTheThreshold: a warning Alert from a rule
// with the default settings opens no Incident, and notifies as before.
func TestSpec028Criterion3_BelowTheThreshold(t *testing.T) {
	w := newWorld028e(t)
	rule := w.rule(t, "web-cpu", w.web, w.dev, resource.SeverityWarning, nil)
	w.fire(t, w.web, 5)
	if list := w.incidents(t, "tok-owner"); len(list) != 0 {
		t.Fatalf("%d Incidents from a warning", len(list))
	}
	a := w.alertOf(t, rule)
	if a.Status.State != resource.AlertFiring || a.Status.IncidentID != "" {
		t.Errorf("Alert %s in Incident %q", a.Status.State, a.Status.IncidentID)
	}
	w.deliver()
	msgs := w.sent.all()
	if i, al := incidentMessages(msgs); i != 0 || al != 1 || msgs[0].AlertID != a.Metadata.ID || msgs[0].Event != notify.EventFiring {
		t.Errorf("sent %+v; want the Alert's own firing message", msgs)
	}
}

// TestSpec028Criterion4_Lifecycle: from the evaluator's Incident to
// closed, each rule of the lifecycle, the Alert's return reopening it,
// and every change on the timeline with who made it, and audited.
func TestSpec028Criterion4_Lifecycle(t *testing.T) {
	w := newWorld028e(t)
	w.rule(t, "web-cpu", w.web, w.dev, resource.SeverityCritical, nil)
	w.fire(t, w.web, 5)
	id := w.incidents(t, "tok-owner")[0].Metadata.ID

	if got := w.status(t, "tok-responder", id, map[string]any{"take": true}, http.StatusOK); got.Spec.Status != resource.IncidentActive || got.Spec.Owner != "person:responder" {
		t.Fatalf("taken: %s by %q", got.Spec.Status, got.Spec.Owner)
	}
	// Firing: refused without a reason, allowed with one.
	w.status(t, "tok-responder", id, map[string]any{"status": "resolved", "resolution": map[string]any{"summary": "restarted"}}, http.StatusUnprocessableEntity)
	w.status(t, "tok-responder", id, map[string]any{"status": "resolved",
		"resolution": map[string]any{"summary": "restarted", "overrideReason": "the metric lags"}}, http.StatusOK)

	// The Alert clears, then fires again: the Incident goes back to active.
	w.fire(t, w.web, 0)
	w.fire(t, w.web, 5)
	if got := w.get(t, id); got.Spec.Status != resource.IncidentActive || got.Status.ResolvedAt != nil {
		t.Fatalf("after the Alert fired again: %s, resolvedAt %v", got.Spec.Status, got.Status.ResolvedAt)
	}

	// Cleared for good: resolved with no reason needed.
	w.fire(t, w.web, 0)
	w.status(t, "tok-responder", id, map[string]any{"status": "resolved", "resolution": map[string]any{"summary": "fixed the query"}}, http.StatusOK)
	w.status(t, "tok-responder", id, map[string]any{"status": "closed"}, http.StatusUnprocessableEntity)
	w.status(t, "tok-responder", id, map[string]any{"status": "closed", "classification": "truePositive"}, http.StatusUnprocessableEntity)
	cur := w.get(t, id)
	cur.Spec.Postmortem = &resource.Postmortem{Summary: "slow query", RootCause: "a missing index"}
	w.send(t, "tok-responder", http.MethodPut, "/v1/incidents/"+id, cur, http.StatusOK)
	if got := w.status(t, "tok-responder", id, map[string]any{"status": "closed", "classification": "truePositive"}, http.StatusOK); got.Spec.Classification != resource.ClassTruePositive {
		t.Errorf("classification %q", got.Spec.Classification)
	}

	v, raw := w.timeline(t, "tok-owner", id)
	byType := map[string][]tlEntry{}
	for _, e := range v.Entries {
		byType[e.Type] = append(byType[e.Type], e)
	}
	for _, want := range []string{"opened", "alertFired", "alertJoined", "alertResolved", "alertFiredAgain", "changed"} {
		if len(byType[want]) == 0 {
			t.Errorf("no %s entry: %s", want, raw)
		}
	}
	// Every change is the responder's, except the reopening, which is the
	// evaluator's.
	reopened := 0
	for _, e := range byType["changed"] {
		switch {
		case e.Actor == reconcile.AlertsActor && len(e.Fields) == 1 && string(e.Fields[0].To) == `"active"`:
			reopened++
		case e.Actor != "person:responder":
			t.Errorf("a change by %q: %+v", e.Actor, e)
		}
	}
	if reopened != 1 {
		t.Errorf("%d reopenings by the evaluator, want 1: %s", reopened, raw)
	}
	if o := byType["opened"]; len(o) == 0 || o[0].Actor != reconcile.AlertsActor {
		t.Errorf("opened: %+v", o)
	}
	var n int
	if err := w.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE kind = 'Incident' AND resource_id = ? AND actor = 'person:responder'
		AND COALESCE(policy_decision, '') NOT LIKE 'deny:%'`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 5 {
		t.Errorf("%d audited changes by the responder, want 5 (take, resolve, resolve, postmortem, close)", n)
	}
}

// backdate moves the newest audit row of resource id to at.
func backdate(t *testing.T, db *sql.DB, id string, at time.Time) {
	t.Helper()
	if _, err := db.Exec(`UPDATE audit_log SET at = ? WHERE id = (SELECT id FROM audit_log WHERE resource_id = ? ORDER BY at DESC, id DESC LIMIT 1)`,
		at.UTC().Format("2006-01-02T15:04:05.000000000Z07:00"), id); err != nil {
		t.Fatal(err)
	}
}

// TestSpec028Criterion5_WhatChanged: a release 10 minutes before the
// Alert and an edit during the Incident are on its timeline with who did
// them; an unrelated Component isn't; a secret value write is, without
// its value.
func TestSpec028Criterion5_WhatChanged(t *testing.T) {
	w := newWorld028e(t)
	w.send(t, "tok-owner", http.MethodPost, "/v1/authorization/roleAssignments",
		assignment(resource.PrincipalPerson, "sub-devops", policy.SecretsOfficerRoleID, resource.Scope{Kind: resource.KindProject, ID: w.proj}), http.StatusCreated)
	ctx := context.Background()
	sec := w.mkAs("tok-devops", "/v1/secrets", map[string]any{
		"metadata": map[string]any{"name": "db", "ownerRefs": []resource.OwnerRef{{Kind: resource.KindProject, ID: w.proj}}}, "spec": map[string]any{"path": "shop/db"}})
	w.send(t, "tok-devops", http.MethodPost, "/v1/secrets/"+sec+"/value", map[string]any{"data": map[string]any{"password": "first-pass"}}, http.StatusOK)
	var comp resource.Component
	json.Unmarshal(w.send(t, "tok-devops", http.MethodGet, "/v1/components/"+w.web, nil, http.StatusOK), &comp)
	comp.Spec.SecretEnv = []resource.ComponentSecretEnv{{Env: "DB_PASSWORD", Secret: sec, Key: "password"}}
	w.send(t, "tok-devops", http.MethodPut, "/v1/components/"+w.web, comp, http.StatusOK)
	admin := w.comp(t, "admin", nil)

	// The release: web's Deployment in dev rolls to r2.
	deps, err := w.deps.List(ctx, store.ListOptions{OwnerID: w.dev})
	if err != nil || len(deps) != 2 {
		t.Fatalf("%d Deployments in dev (%v)", len(deps), err)
	}
	dep := deps[slices.IndexFunc(deps, func(d resource.Deployment) bool { return d.Spec.Component == w.web })]
	dep.Spec.Release = "r2"
	if _, err := w.deps.Update(audit.WithActor(ctx, "person:devops"), dep); err != nil {
		t.Fatal(err)
	}

	w.rule(t, "web-cpu", w.web, w.dev, resource.SeverityCritical, nil)
	w.fire(t, w.web, 5)
	inc := w.incidents(t, "tok-owner")[0]
	backdate(t, w.db, dep.Metadata.ID, inc.Status.OpenedAt.Add(-10*time.Minute))

	// During it: web edited, the Secret's value written, admin edited.
	json.Unmarshal(w.send(t, "tok-devops", http.MethodGet, "/v1/components/"+w.web, nil, http.StatusOK), &comp)
	comp.Spec.Image = "nginx:1.27"
	w.send(t, "tok-devops", http.MethodPut, "/v1/components/"+w.web, comp, http.StatusOK)
	w.send(t, "tok-devops", http.MethodPost, "/v1/secrets/"+sec+"/value", map[string]any{"data": map[string]any{"password": "second-pass"}}, http.StatusOK)
	var adm resource.Component
	json.Unmarshal(w.send(t, "tok-devops", http.MethodGet, "/v1/components/"+admin, nil, http.StatusOK), &adm)
	adm.Spec.Image = "admin:2"
	w.send(t, "tok-devops", http.MethodPut, "/v1/components/"+admin, adm, http.StatusOK)

	v, raw := w.timeline(t, "tok-owner", inc.Metadata.ID)
	dc := changesOf(v, resource.KindDeployment, dep.Metadata.ID)
	i := slices.IndexFunc(dc, func(e tlEntry) bool { return len(e.Fields) == 1 && e.Fields[0].Field == "release" })
	if i < 0 || dc[i].Actor != "person:devops" || string(dc[i].Fields[0].To) != `"r2"` || !dc[i].At.Before(inc.Status.OpenedAt) {
		t.Fatalf("the release before the Alert: %+v", dc)
	}
	wc := changesOf(v, resource.KindComponent, w.web)
	if !slices.ContainsFunc(wc, func(e tlEntry) bool {
		return e.Actor == "person:devops" && e.At.After(inc.Status.OpenedAt) && slices.ContainsFunc(e.Fields, func(f struct {
			Field string          `json:"field"`
			From  json.RawMessage `json:"from"`
			To    json.RawMessage `json:"to"`
		}) bool {
			return f.Field == "image"
		})
	}) {
		t.Fatalf("web's edit during the Incident: %+v", wc)
	}
	if c := changesOf(v, resource.KindComponent, admin); len(c) != 0 {
		t.Errorf("unrelated admin on the timeline: %+v", c)
	}
	sc := changesOf(v, resource.KindSecret, sec)
	if !slices.ContainsFunc(sc, func(e tlEntry) bool { return e.Change == "valueWritten" && e.Actor == "person:devops" }) {
		t.Errorf("the value write: %+v", sc)
	}
	if strings.Contains(raw, "first-pass") || strings.Contains(raw, "second-pass") {
		t.Errorf("a Secret value on the timeline: %s", raw)
	}
}

// TestSpec028Criterion6_RelatedResources: an Incident on a front end lists
// the API it calls as related, and the API's changes are on its timeline.
func TestSpec028Criterion6_RelatedResources(t *testing.T) {
	w := newWorld028e(t)
	apiComp := w.comp(t, "api", map[string]any{"image": "api:1", "ports": []any{map[string]any{"name": "http", "port": 8080}}})
	front := w.comp(t, "front", map[string]any{"image": "front:1",
		"dependencies": []any{map[string]any{"component": apiComp, "port": "http", "env": "API_URL"}}})
	w.rule(t, "front-cpu", front, w.dev, resource.SeverityCritical, nil)
	w.fire(t, front, 5)
	inc := w.incidents(t, "tok-owner")[0]
	if slices.Contains(inc.Status.Affected, resource.Scope{Kind: resource.KindComponent, ID: apiComp}) {
		t.Errorf("the API is affected, not related: %v", inc.Status.Affected)
	}

	var c resource.Component
	json.Unmarshal(w.send(t, "tok-devops", http.MethodGet, "/v1/components/"+apiComp, nil, http.StatusOK), &c)
	c.Spec.Image = "api:2"
	w.send(t, "tok-devops", http.MethodPut, "/v1/components/"+apiComp, c, http.StatusOK)

	v, raw := w.timeline(t, "tok-owner", inc.Metadata.ID)
	if !slices.Contains(v.Related, resource.Scope{Kind: resource.KindComponent, ID: apiComp}) {
		t.Fatalf("related %v: %s", v.Related, raw)
	}
	ac := changesOf(v, resource.KindComponent, apiComp)
	if len(ac) == 0 || ac[len(ac)-1].Relation != "related" || ac[len(ac)-1].Actor != "person:devops" {
		t.Errorf("the API's changes: %+v", ac)
	}
}

// TestSpec028Criterion7_ByHand: an Incident from two Alerts, a third
// added, one removed; an Alert in another open Incident is 409 naming it.
func TestSpec028Criterion7_ByHand(t *testing.T) {
	w := newWorld028e(t)
	apiComp, db := w.comp(t, "api", nil), w.comp(t, "db", nil)
	var warn []string
	for _, c := range []struct{ name, comp string }{{"web-cpu", w.web}, {"api-cpu", apiComp}, {"db-cpu", db}} {
		warn = append(warn, w.rule(t, c.name, c.comp, w.dev, resource.SeverityWarning, nil))
	}
	crit := w.rule(t, "web-down", w.web, w.dev, resource.SeverityCritical, nil)
	w.src.set(apiComp, 5)
	w.src.set(db, 5)
	w.fire(t, w.web, 5)
	a1, a2, a3 := w.alertOf(t, warn[0]).Metadata.ID, w.alertOf(t, warn[1]).Metadata.ID, w.alertOf(t, warn[2]).Metadata.ID
	auto := w.incidents(t, "tok-owner")
	if len(auto) != 1 {
		t.Fatalf("%d Incidents from the critical rule, want 1", len(auto))
	}

	inc := w.open(t, "tok-devops", map[string]any{"title": "Checkout slow"}, a1, a2)
	if len(inc.Status.Alerts) != 2 || inc.Spec.Severity != resource.IncidentMedium {
		t.Fatalf("by hand: %d Alerts, severity %s; want 2, medium (from warnings)", len(inc.Status.Alerts), inc.Spec.Severity)
	}
	got := incidentOf(t, w.send(t, "tok-devops", http.MethodPost, "/v1/incidents/"+inc.Metadata.ID+"/alerts",
		map[string]any{"add": []string{a3}, "remove": []string{a1}}, http.StatusOK))
	ids := []string{}
	for _, a := range got.Status.Alerts {
		ids = append(ids, a.AlertID)
	}
	if !slices.Equal(ids, []string{a2, a3}) || w.storedAlert(t, a1).Status.IncidentID != "" || w.storedAlert(t, a3).Status.IncidentID != inc.Metadata.ID {
		t.Errorf("after adding a3 and removing a1: %v", ids)
	}
	res := w.do("tok-devops", http.MethodPost, "/v1/incidents/"+inc.Metadata.ID+"/alerts", map[string]any{"add": []string{w.alertOf(t, crit).Metadata.ID}})
	if res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), auto[0].Metadata.Name) {
		t.Errorf("an Alert of %s: %d %s; want 409 naming it", auto[0].Metadata.Name, res.Code, res.Body)
	}
}

// TestSpec028Criterion8_IncidentResponder: Incident Responder works the
// Incident and changes nothing else; a Reader reads but doesn't comment;
// no role, no Incidents.
func TestSpec028Criterion8_IncidentResponder(t *testing.T) {
	w := newWorld028e(t)
	rule := w.rule(t, "web-cpu", w.web, w.dev, resource.SeverityCritical, nil)
	w.fire(t, w.web, 5)
	id := w.incidents(t, "tok-owner")[0].Metadata.ID
	base := "/v1/incidents/" + id

	w.status(t, "tok-responder", id, map[string]any{"take": true}, http.StatusOK)
	w.send(t, "tok-responder", http.MethodPost, base+"/comments", map[string]any{"text": "on it"}, http.StatusCreated)
	w.status(t, "tok-responder", id, map[string]any{"status": "resolved",
		"resolution": map[string]any{"summary": "scaled up", "overrideReason": "the metric lags"}}, http.StatusOK)
	cur := w.get(t, id)
	cur.Spec.Postmortem = &resource.Postmortem{Summary: "too few replicas"}
	w.send(t, "tok-responder", http.MethodPut, base, cur, http.StatusOK)

	r := w.send(t, "tok-owner", http.MethodGet, "/v1/alertrules/"+rule, nil, http.StatusOK)
	w.send(t, "tok-responder", http.MethodPut, "/v1/alertrules/"+rule, json.RawMessage(r), http.StatusForbidden)
	c := w.send(t, "tok-owner", http.MethodGet, "/v1/components/"+w.web, nil, http.StatusOK)
	w.send(t, "tok-responder", http.MethodPut, "/v1/components/"+w.web, json.RawMessage(c), http.StatusForbidden)

	w.send(t, "tok-reader", http.MethodGet, base, nil, http.StatusOK)
	w.send(t, "tok-reader", http.MethodGet, base+"/timeline", nil, http.StatusOK)
	w.send(t, "tok-reader", http.MethodPost, base+"/comments", map[string]any{"text": "me too"}, http.StatusForbidden)
	w.send(t, "tok-nobody", http.MethodGet, base, nil, http.StatusForbidden)
	if list := w.incidents(t, "tok-nobody"); len(list) != 0 {
		t.Errorf("someone with no role lists %d Incidents", len(list))
	}
}

// TestSpec028Criterion9_WhatAReaderSees: a related resource the reader
// can't read shows its changes without details.
func TestSpec028Criterion9_WhatAReaderSees(t *testing.T) {
	w := newWorld028e(t)
	ctx := context.Background()
	// A dependency in the other Project, which the Reader can't read.
	// Through the store: admission refuses one across Projects, but an
	// edge can outlive a move, and the timeline must hold either way.
	apps := sqlite.NewStore[resource.ApplicationSpec, resource.ApplicationStatus](w.db, resource.KindApplication)
	comps := sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](w.db, resource.KindComponent)
	theirs, err := apps.Create(ctx, resource.Application{Metadata: resource.Metadata{Name: "backend",
		OwnerRefs: []resource.OwnerRef{{Kind: resource.KindProject, ID: w.other}}}})
	if err != nil {
		t.Fatal(err)
	}
	backend, err := comps.Create(ctx, resource.Component{Metadata: resource.Metadata{Name: "backend-api",
		OwnerRefs: []resource.OwnerRef{{Kind: resource.KindApplication, ID: theirs.Metadata.ID}}}, Spec: resource.ComponentSpec{Image: "be:1"}})
	if err != nil {
		t.Fatal(err)
	}
	web, _ := comps.Get(ctx, w.web)
	web.Metadata.Relationships = []resource.Relationship{{Type: resource.EdgeDependsOn, TargetKind: resource.KindComponent, TargetID: backend.Metadata.ID}}
	if _, err := comps.Update(ctx, web); err != nil {
		t.Fatal(err)
	}
	w.rule(t, "web-cpu", w.web, w.dev, resource.SeverityCritical, nil)
	w.fire(t, w.web, 5)
	inc := w.incidents(t, "tok-owner")[0]
	var be resource.Component
	json.Unmarshal(w.send(t, "tok-owner", http.MethodGet, "/v1/components/"+backend.Metadata.ID, nil, http.StatusOK), &be)
	be.Spec.Image = "be:secret-tag"
	w.send(t, "tok-owner", http.MethodPut, "/v1/components/"+backend.Metadata.ID, be, http.StatusOK)

	if v, _ := w.timeline(t, "tok-owner", inc.Metadata.ID); len(changesOf(v, resource.KindComponent, backend.Metadata.ID)) == 0 {
		t.Fatal("the owner doesn't see the backend's change")
	}
	rv, raw := w.timeline(t, "tok-reader", inc.Metadata.ID)
	if strings.Contains(raw, backend.Metadata.ID) || strings.Contains(raw, "be:secret-tag") || strings.Contains(raw, "backend-api") {
		t.Fatalf("the backend shows through: %s", raw)
	}
	if !slices.ContainsFunc(rv.Entries, func(e tlEntry) bool {
		return e.Hidden && e.Resource != nil && e.Resource.Kind == resource.KindComponent && e.Actor == "" && e.Fields == nil
	}) {
		t.Errorf("no detail-less entry for the backend's change: %s", raw)
	}
}

// TestSpec028Criterion10_Postmortem: written on a resolved Incident, it
// keeps its fields, the timeline is there beside it, and it stays
// editable after closing.
func TestSpec028Criterion10_Postmortem(t *testing.T) {
	w := newWorld028e(t)
	w.rule(t, "web-cpu", w.web, w.dev, resource.SeverityCritical, nil)
	w.fire(t, w.web, 5)
	id := w.incidents(t, "tok-owner")[0].Metadata.ID
	w.fire(t, w.web, 0)
	w.status(t, "tok-responder", id, map[string]any{"status": "resolved", "resolution": map[string]any{"summary": "rolled back"}}, http.StatusOK)

	pm := resource.Postmortem{Summary: "web was slow for 20 minutes", Impact: "checkout timed out", RootCause: "a bad release",
		Actions: []resource.PostmortemAction{{Text: "add a canary", Owner: "person:devops"}}}
	cur := w.get(t, id)
	cur.Spec.Postmortem = &pm
	got := incidentOf(t, w.send(t, "tok-responder", http.MethodPut, "/v1/incidents/"+id, cur, http.StatusOK))
	if p := got.Spec.Postmortem; p == nil || p.Summary != pm.Summary || p.Impact != pm.Impact || p.RootCause != pm.RootCause || len(p.Actions) != 1 || p.Actions[0] != pm.Actions[0] {
		t.Fatalf("postmortem %+v", got.Spec.Postmortem)
	}
	w.status(t, "tok-responder", id, map[string]any{"status": "closed", "classification": "truePositive"}, http.StatusOK)

	cur = w.get(t, id)
	cur.Spec.Postmortem.Actions[0].Done = true
	if got := incidentOf(t, w.send(t, "tok-responder", http.MethodPut, "/v1/incidents/"+id, cur, http.StatusOK)); !got.Spec.Postmortem.Actions[0].Done {
		t.Error("not editable after closing")
	}
	if v, raw := w.timeline(t, "tok-responder", id); !slices.ContainsFunc(v.Entries, func(e tlEntry) bool { return e.Type == "alertFired" }) {
		t.Errorf("the closed Incident's timeline: %s", raw)
	}
}

// TestSpec028Criterion11_DeletesAndRetention: a delete leaves an Approval
// and the Alerts; the hourly pass removes a closed Incident past
// retention and keeps a recent one.
func TestSpec028Criterion11_DeletesAndRetention(t *testing.T) {
	w := newWorld028e(t)
	apiComp := w.comp(t, "api", nil)
	webRule := w.rule(t, "web-cpu", w.web, w.dev, resource.SeverityCritical, nil)
	w.rule(t, "api-cpu", apiComp, w.dev, resource.SeverityCritical, nil)
	w.fire(t, w.web, 5)
	w.fire(t, apiComp, 5)
	list := w.incidents(t, "tok-owner")
	if len(list) != 2 {
		t.Fatalf("%d Incidents, want 2", len(list))
	}
	gone, old := list[1], list[0] // newest first: web's is list[1]
	alert := w.alertOf(t, webRule)

	res := w.do("tok-devops", http.MethodDelete, "/v1/incidents/"+gone.Metadata.ID, nil)
	if res.Code != http.StatusNoContent || res.Header().Get("Serendip-Approval-Id") == "" {
		t.Fatalf("delete: %d %s, approval %q", res.Code, res.Body, res.Header().Get("Serendip-Approval-Id"))
	}
	ap, err := sqlite.NewStore[resource.ApprovalSpec, resource.ApprovalStatus](w.db, resource.KindApproval).Get(context.Background(), res.Header().Get("Serendip-Approval-Id"))
	if err != nil || ap.Status.Phase != resource.ApprovalExecuted || ap.Spec.Action.Target.ID != gone.Metadata.ID {
		t.Errorf("approval %+v (%v)", ap.Status, err)
	}
	// The approval reconciler's clean-up, as serendipd registers it.
	approvals := sqlite.NewStore[resource.ApprovalSpec, resource.ApprovalStatus](w.db, resource.KindApproval)
	del := func(ctx context.Context, kind resource.Kind, id string, cascade bool) error {
		return sqlite.NewStore[json.RawMessage, json.RawMessage](w.db, kind).Delete(ctx, id, cascade)
	}
	exists := func(ctx context.Context, kind resource.Kind, id string) (bool, error) {
		return sqlite.ResourceExists(ctx, w.db, kind, id)
	}
	rec := reconcile.NewApprovalReconciler(approvals, del,
		map[resource.Kind]reconcile.CleanupFunc{resource.KindIncident: reconcile.IncidentAlertsCleanup(w.alerts)}, exists, time.Now)
	if err := rec.Reconcile(context.Background(), graph.ResourceRef{Kind: resource.KindApproval, ID: ap.Metadata.ID}); err != nil {
		t.Fatal(err)
	}
	if a := w.storedAlert(t, alert.Metadata.ID); a.Status.IncidentID != "" {
		t.Errorf("the Alert still names the deleted Incident %q", a.Status.IncidentID)
	}

	// Both closed; old's a year and a day ago (the API stamps the wall
	// clock, so the year is moved through the store).
	w.fire(t, apiComp, 0)
	recent := w.open(t, "tok-devops", map[string]any{"title": "recent", "severity": "low"})
	for _, id := range []string{old.Metadata.ID, recent.Metadata.ID} {
		w.status(t, "tok-responder", id, map[string]any{"status": "resolved", "resolution": map[string]any{"summary": "ok"}}, http.StatusOK)
		w.status(t, "tok-responder", id, map[string]any{"status": "closed", "classification": "falsePositive"}, http.StatusOK)
	}
	incs := sqlite.NewStore[resource.IncidentSpec, resource.IncidentStatus](w.db, resource.KindIncident).SetResourceUniqueKey(resource.IncidentNumberKey)
	o, err := incs.Get(context.Background(), old.Metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	longAgo := time.Now().UTC().Add(-reconcile.IncidentRetention - 24*time.Hour)
	o.Status.ClosedAt = &longAgo
	if _, err := incs.Update(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	w.tick(t, 2*time.Hour)
	w.send(t, "tok-owner", http.MethodGet, "/v1/incidents/"+old.Metadata.ID, nil, http.StatusNotFound)
	w.send(t, "tok-owner", http.MethodGet, "/v1/incidents/"+recent.Metadata.ID, nil, http.StatusOK)
}

// TestSpec028Criterion12_Numbers: unique and never reused, across a
// delete and a restart.
func TestSpec028Criterion12_Numbers(t *testing.T) {
	w := newWorld028e(t)
	w.rule(t, "web-cpu", w.web, w.dev, resource.SeverityCritical, nil)
	w.fire(t, w.web, 5)
	first := w.incidents(t, "tok-owner")[0]
	second := w.open(t, "tok-devops", map[string]any{"title": "two", "severity": "low"})
	third := w.open(t, "tok-devops", map[string]any{"title": "three", "severity": "low"})
	if first.Status.Number != 1 || second.Status.Number != 2 || third.Status.Number != 3 || third.Metadata.Name != "INC-3" {
		t.Fatalf("numbers %d, %d, %d (%s)", first.Status.Number, second.Status.Number, third.Status.Number, third.Metadata.Name)
	}
	w.send(t, "tok-devops", http.MethodDelete, "/v1/incidents/"+third.Metadata.ID, nil, http.StatusNoContent)

	// A restart: the store reopened, the evaluator and server rebuilt.
	var path string
	if err := w.db.QueryRow(`SELECT file FROM pragma_database_list WHERE name = 'main'`).Scan(&path); err != nil {
		t.Fatal(err)
	}
	w.db.Close()
	ctx := context.Background()
	db, err := sqlite.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	w.db = db
	w.wire(t)

	fourth := w.open(t, "tok-devops", map[string]any{"title": "four", "severity": "low"})
	apiComp := w.comp(t, "api", nil)
	w.rule(t, "api-cpu", apiComp, w.dev, resource.SeverityCritical, nil)
	w.fire(t, apiComp, 5)
	var fifth resource.Incident
	for _, i := range w.incidents(t, "tok-owner") {
		if strings.HasPrefix(i.Status.OpenedBy, "rule:") && i.Metadata.ID != first.Metadata.ID {
			fifth = i
		}
	}
	if fourth.Status.Number != 4 || fifth.Status.Number != 5 {
		t.Errorf("after a delete and a restart: %d and %d, want 4 and 5", fourth.Status.Number, fifth.Status.Number)
	}
	if got := w.get(t, first.Metadata.ID); len(got.Status.Alerts) != 1 {
		t.Errorf("the first Incident after the restart: %+v", got.Status.Alerts)
	}
}

// TestSpec028Criterion14_Agents: an agent with Incident Responder takes,
// comments and resolves through the routes its MCP tools call; its
// changes are on the timeline as the agent's, and audited with its
// sponsor.
func TestSpec028Criterion14_Agents(t *testing.T) {
	withAgentTokens(t)
	w := newWorld028e(t)
	w.send(t, "tok-owner", http.MethodPost, "/v1/authorization/roleAssignments", map[string]any{"metadata": map[string]any{}, "spec": map[string]any{
		"principal":        map[string]any{"type": resource.PrincipalAgent, "id": "am-dev/agent-1", "sponsor": map[string]any{"type": resource.PrincipalPerson, "id": "sub-owner"}},
		"roleDefinitionId": policy.IncidentResponderRoleID,
		"scope":            resource.Scope{Kind: resource.KindProject, ID: w.proj},
	}}, http.StatusCreated)
	const agent = "agent:am-dev/agent-1"
	w.rule(t, "web-cpu", w.web, w.dev, resource.SeverityCritical, nil)
	w.fire(t, w.web, 5)
	id := w.incidents(t, "tok-agent")[0].Metadata.ID

	w.status(t, "tok-agent", id, map[string]any{"take": true}, http.StatusOK)
	w.send(t, "tok-agent", http.MethodPost, "/v1/incidents/"+id+"/comments", map[string]any{"text": "CPU is back under 1 core"}, http.StatusCreated)
	// Resolving works for it as for a person: refused while firing.
	w.status(t, "tok-agent", id, map[string]any{"status": "resolved", "resolution": map[string]any{"summary": "scaled"}}, http.StatusUnprocessableEntity)
	w.fire(t, w.web, 0)
	if got := w.status(t, "tok-agent", id, map[string]any{"status": "resolved", "resolution": map[string]any{"summary": "scaled"}}, http.StatusOK); got.Spec.Owner != agent {
		t.Errorf("owner %q", got.Spec.Owner)
	}
	// Nothing outside the role.
	w.send(t, "tok-agent", http.MethodDelete, "/v1/incidents/"+id, nil, http.StatusForbidden)

	v, raw := w.timeline(t, "tok-owner", id)
	var comment, changed bool
	for _, e := range v.Entries {
		comment = comment || (e.Type == "comment" && e.Actor == agent)
		changed = changed || (e.Type == "changed" && e.Actor == agent)
	}
	if !comment || !changed {
		t.Errorf("the agent's comment %v and changes %v on the timeline: %s", comment, changed, raw)
	}
	var n int
	if err := w.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE kind = 'Incident' AND resource_id = ? AND actor = ?
		AND COALESCE(actor_sponsor, '') <> '' AND COALESCE(policy_decision, '') NOT LIKE 'deny:%'`, id, agent).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("%d audited changes by the agent with its sponsor, want 2 (take, resolve)", n)
	}
}
