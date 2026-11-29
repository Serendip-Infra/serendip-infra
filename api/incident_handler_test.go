package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 028 T007: the Incidents API. Criteria 4 (lifecycle), 7 (by hand),
// 8 (Incident Responder) and 10 (postmortem) through the HTTP server, and
// every route allowed and refused by role.

type world028 struct {
	*deployWorld
	alerts store.Store[resource.AlertSpec, resource.AlertStatus]
	rule   string
	// otherAlert is an Alert of the other Project.
	otherAlert string
}

func newWorld028(t *testing.T, opts ...api.ServerOption) *world028 {
	t.Helper()
	people["tok-responder"] = identity.Principal{Subject: "sub-responder", Name: "responder"}
	t.Cleanup(func() { delete(people, "tok-responder") })
	d := newDeployWorld(t, opts...)
	w := &world028{deployWorld: d, alerts: sqlite.NewStore[resource.AlertSpec, resource.AlertStatus](d.db, resource.KindAlert)}
	if got := d.do("tok-owner", http.MethodPost, "/v1/authorization/roleAssignments",
		assignment(resource.PrincipalPerson, "sub-responder", policy.IncidentResponderRoleID, resource.Scope{Kind: resource.KindProject, ID: d.proj})); got.Code != http.StatusCreated {
		t.Fatalf("assign responder: %d %s", got.Code, got.Body)
	}
	w.rule = d.mkAs("tok-owner", "/v1/alertrules", alertRule("cpu", resource.Scope{Kind: resource.KindApplication, ID: d.app}, d.dev))
	theirApp, err := sqlite.NewStore[resource.ApplicationSpec, resource.ApplicationStatus](d.db, resource.KindApplication).Create(context.Background(),
		resource.Application{Metadata: resource.Metadata{Name: "theirs", OwnerRefs: []resource.OwnerRef{{Kind: resource.KindProject, ID: d.other}}}})
	if err != nil {
		t.Fatal(err)
	}
	otherRule := d.mkAs("tok-owner", "/v1/alertrules", alertRule("theirs", resource.Scope{Kind: resource.KindApplication, ID: theirApp.Metadata.ID}, d.elsewhere))
	w.otherAlert = w.alert(t, otherRule, "", resource.SeverityWarning, resource.AlertFiring)
	return w
}

// alert stores an Alert of rule on the Component comp ("" for none).
func (w *world028) alert(t *testing.T, rule, comp string, sev resource.Severity, state string) string {
	t.Helper()
	a, err := w.alerts.Create(context.Background(), resource.Alert{
		Metadata: resource.Metadata{Name: "a", OwnerRefs: []resource.OwnerRef{{Kind: resource.KindAlertRule, ID: rule}}},
		Spec: resource.AlertSpec{RuleID: rule, ComponentID: comp, EnvironmentID: w.dev, Severity: sev, Summary: "CPU high",
			Fingerprint: resource.AlertFingerprint(rule, comp, w.dev+string(sev)+state+time.Now().String())},
		Status: resource.AlertStatus{State: state, StartedAt: time.Now().UTC()},
	})
	if err != nil {
		t.Fatal(err)
	}
	return a.Metadata.ID
}

func (w *world028) send(t *testing.T, token, method, path string, body any, want int) []byte {
	t.Helper()
	got := w.do(token, method, path, body)
	if got.Code != want {
		t.Fatalf("%s %s %s: %d, want %d (%s)", people[token].Name, method, path, got.Code, want, strings.TrimSpace(got.Body.String()))
	}
	return got.Body.Bytes()
}

func incidentOf(t *testing.T, raw []byte) resource.Incident {
	t.Helper()
	var i resource.Incident
	if err := json.Unmarshal(raw, &i); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return i
}

// open creates an Incident in the Project as token, with alertIds.
func (w *world028) open(t *testing.T, token string, spec map[string]any, alertIDs ...string) resource.Incident {
	t.Helper()
	body := map[string]any{
		"metadata": map[string]any{"ownerRefs": []resource.OwnerRef{{Kind: resource.KindProject, ID: w.proj}}},
		"spec":     spec,
	}
	if alertIDs != nil {
		body["alertIds"] = alertIDs
	}
	return incidentOf(t, w.send(t, token, http.MethodPost, "/v1/incidents", body, http.StatusCreated))
}

func (w *world028) get(t *testing.T, id string) resource.Incident {
	t.Helper()
	return incidentOf(t, w.send(t, "tok-owner", http.MethodGet, "/v1/incidents/"+id, nil, http.StatusOK))
}

func (w *world028) status(t *testing.T, token, id string, body map[string]any, want int) resource.Incident {
	t.Helper()
	raw := w.send(t, token, http.MethodPost, "/v1/incidents/"+id+"/status", body, want)
	if want != http.StatusOK {
		return resource.Incident{}
	}
	return incidentOf(t, raw)
}

func (w *world028) storedAlert(t *testing.T, id string) resource.Alert {
	t.Helper()
	a, err := w.alerts.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// TestIncidents_ByHand is criterion 7: an Incident from two Alerts, a third
// added, one removed; an Alert in another open Incident is 409 naming it.
func TestIncidents_ByHand(t *testing.T) {
	w := newWorld028(t)
	a1 := w.alert(t, w.rule, w.web, resource.SeverityWarning, resource.AlertFiring)
	a2 := w.alert(t, w.rule, w.web, resource.SeverityCritical, resource.AlertResolved)
	a3 := w.alert(t, w.rule, w.web, resource.SeverityInfo, resource.AlertFiring)

	inc := w.open(t, "tok-devops", map[string]any{"title": "Checkout slow"}, a1, a2)
	if inc.Status.Number < 1 || inc.Metadata.Name != resource.IncidentName(inc.Status.Number) {
		t.Errorf("number %d, name %q", inc.Status.Number, inc.Metadata.Name)
	}
	if inc.Spec.Status != resource.IncidentNew || inc.Spec.Severity != resource.IncidentHigh || inc.Status.SeverityPinned {
		t.Errorf("status %s, severity %s pinned %v; want new, high (from the critical Alert), not pinned", inc.Spec.Status, inc.Spec.Severity, inc.Status.SeverityPinned)
	}
	if inc.Status.OpenedBy != "person:devops" || len(inc.Status.Alerts) != 2 || !inc.Status.Alerts[0].ByHand {
		t.Errorf("openedBy %q, alerts %+v", inc.Status.OpenedBy, inc.Status.Alerts)
	}
	wantAffected := []resource.Scope{{Kind: resource.KindComponent, ID: w.web}, {Kind: resource.KindApplication, ID: w.app}, {Kind: resource.KindEnvironment, ID: w.dev}}
	if len(inc.Status.Affected) != 3 || inc.Status.Affected[0] != wantAffected[0] || inc.Status.Affected[1] != wantAffected[1] || inc.Status.Affected[2] != wantAffected[2] {
		t.Errorf("affected %v, want %v", inc.Status.Affected, wantAffected)
	}
	if got := w.storedAlert(t, a1).Status.IncidentID; got != inc.Metadata.ID {
		t.Errorf("Alert's incidentId %q, want %q", got, inc.Metadata.ID)
	}

	path := "/v1/incidents/" + inc.Metadata.ID + "/alerts"
	got := incidentOf(t, w.send(t, "tok-devops", http.MethodPost, path, map[string]any{"add": []string{a3}, "remove": []string{a1}}, http.StatusOK))
	if len(got.Status.Alerts) != 2 || got.Status.Alerts[0].AlertID != a2 || got.Status.Alerts[1].AlertID != a3 {
		t.Errorf("alerts after add and remove: %+v", got.Status.Alerts)
	}
	if id := w.storedAlert(t, a1).Status.IncidentID; id != "" {
		t.Errorf("removed Alert still names %q", id)
	}

	// a3 is in an open Incident: another can't take it, and says which.
	other := w.open(t, "tok-devops", map[string]any{"title": "Other", "severity": "low"})
	res := w.do("tok-devops", http.MethodPost, "/v1/incidents/"+other.Metadata.ID+"/alerts", map[string]any{"add": []string{a3}})
	if res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), inc.Metadata.Name) {
		t.Errorf("adding an Alert in another Incident: %d %s; want 409 naming %s", res.Code, res.Body, inc.Metadata.Name)
	}
	res = w.do("tok-devops", http.MethodPost, "/v1/incidents", map[string]any{
		"metadata": map[string]any{"ownerRefs": []resource.OwnerRef{{Kind: resource.KindProject, ID: w.proj}}},
		"spec":     map[string]any{"title": "dup"}, "alertIds": []string{a3},
	})
	if res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), inc.Metadata.Name) {
		t.Errorf("opening with an Alert in another Incident: %d %s", res.Code, res.Body)
	}
	// The removed one is free again.
	w.send(t, "tok-devops", http.MethodPost, "/v1/incidents/"+other.Metadata.ID+"/alerts", map[string]any{"add": []string{a1}}, http.StatusOK)

	// Another Project's Alert never joins: 403 for one the caller can't
	// read, 400 for one they can.
	w.send(t, "tok-devops", http.MethodPost, path, map[string]any{"add": []string{w.otherAlert}}, http.StatusForbidden)
	w.send(t, "tok-owner", http.MethodPost, path, map[string]any{"add": []string{w.otherAlert}}, http.StatusBadRequest)
	w.send(t, "tok-devops", http.MethodPost, path, map[string]any{"add": []string{"0190d1c0-0000-7000-8000-00000000dead"}}, http.StatusForbidden)
	w.send(t, "tok-owner", http.MethodPost, path, map[string]any{"add": []string{"0190d1c0-0000-7000-8000-00000000dead"}}, http.StatusBadRequest)
}

// TestIncidents_Lifecycle is criterion 4 through the API: taking makes it
// active, resolving needs a reason while an Alert fires, closing needs a
// classification, a high true positive a postmortem; each change audited
// with its actor.
func TestIncidents_Lifecycle(t *testing.T) {
	w := newWorld028(t)
	firing := w.alert(t, w.rule, w.web, resource.SeverityCritical, resource.AlertFiring)
	inc := w.open(t, "tok-devops", map[string]any{"title": "Down"}, firing)
	id := inc.Metadata.ID

	got := w.status(t, "tok-responder", id, map[string]any{"take": true}, http.StatusOK)
	if got.Spec.Status != resource.IncidentActive || got.Spec.Owner != "person:responder" {
		t.Errorf("taken: %s owned by %q", got.Spec.Status, got.Spec.Owner)
	}
	// Resolving: a summary, and a reason while its Alert fires (422).
	w.status(t, "tok-responder", id, map[string]any{"status": "resolved"}, http.StatusUnprocessableEntity)
	res := w.do("tok-responder", http.MethodPost, "/v1/incidents/"+id+"/status", map[string]any{"status": "resolved", "resolution": map[string]any{"summary": "restarted"}})
	if res.Code != http.StatusUnprocessableEntity || !strings.Contains(res.Body.String(), "resolution.overrideReason") {
		t.Errorf("resolving while firing: %d %s", res.Code, res.Body)
	}
	got = w.status(t, "tok-responder", id, map[string]any{"status": "resolved",
		"resolution": map[string]any{"summary": "restarted", "overrideReason": "the Alert lags by 5 minutes"}}, http.StatusOK)
	if got.Status.ResolvedAt == nil {
		t.Error("no resolvedAt")
	}
	// Closing: a classification; a high true positive, a postmortem.
	w.status(t, "tok-responder", id, map[string]any{"status": "closed"}, http.StatusUnprocessableEntity)
	res = w.do("tok-responder", http.MethodPost, "/v1/incidents/"+id+"/status", map[string]any{"status": "closed", "classification": "truePositive"})
	if res.Code != http.StatusUnprocessableEntity || !strings.Contains(res.Body.String(), "postmortem") {
		t.Errorf("closing a high true positive with no postmortem: %d %s", res.Code, res.Body)
	}
	// A bad classification is a field error (400), not a transition.
	w.status(t, "tok-responder", id, map[string]any{"status": "closed", "classification": "maybe"}, http.StatusBadRequest)
	got = w.status(t, "tok-responder", id, map[string]any{"status": "closed", "classification": "falsePositive"}, http.StatusOK)
	if got.Status.ClosedAt == nil {
		t.Error("no closedAt")
	}
	// Reopen; nothing goes back to new.
	w.status(t, "tok-responder", id, map[string]any{"status": "new"}, http.StatusUnprocessableEntity)
	got = w.status(t, "tok-responder", id, map[string]any{"status": "active"}, http.StatusOK)
	if got.Status.ClosedAt != nil || got.Status.ResolvedAt != nil {
		t.Errorf("reopened keeps closedAt %v resolvedAt %v", got.Status.ClosedAt, got.Status.ResolvedAt)
	}

	// PUT can't change the status: that's the status route's.
	cur := w.get(t, id)
	cur.Spec.Status = resource.IncidentClosed
	w.send(t, "tok-responder", http.MethodPut, "/v1/incidents/"+id, cur, http.StatusBadRequest)
	cur = w.get(t, id)
	cur.Spec.Severity = resource.IncidentLow
	got = incidentOf(t, w.send(t, "tok-responder", http.MethodPut, "/v1/incidents/"+id, cur, http.StatusOK))
	if got.Spec.Severity != resource.IncidentLow || !got.Status.SeverityPinned {
		t.Errorf("severity %s pinned %v; a person's choice pins it", got.Spec.Severity, got.Status.SeverityPinned)
	}
	// A stale version is 409.
	w.send(t, "tok-responder", http.MethodPut, "/v1/incidents/"+id, cur, http.StatusConflict)

	var n int
	if err := w.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE kind = 'Incident' AND resource_id = ? AND actor = 'person:responder'
		AND COALESCE(policy_decision, '') NOT LIKE 'deny:%'`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 5 {
		t.Errorf("%d audited changes by the responder, want 5 (take, resolve, close, reopen, severity)", n)
	}
}

// TestIncidents_Postmortem is criterion 10: written from resolved on, held
// whole, and still editable once closed, while nothing else is.
func TestIncidents_Postmortem(t *testing.T) {
	w := newWorld028(t)
	inc := w.open(t, "tok-devops", map[string]any{"title": "Outage", "severity": "high"})
	id := inc.Metadata.ID
	pm := resource.Postmortem{Summary: "Checkout was down 20 minutes", Impact: "orders failed", RootCause: "a bad release",
		Actions: []resource.PostmortemAction{{Text: "add a canary", Owner: "person:devops"}}}

	cur := w.get(t, id)
	cur.Spec.Postmortem = &pm
	w.send(t, "tok-responder", http.MethodPut, "/v1/incidents/"+id, cur, http.StatusUnprocessableEntity)

	w.status(t, "tok-responder", id, map[string]any{"status": "resolved", "resolution": map[string]any{"summary": "rolled back"}}, http.StatusOK)
	cur = w.get(t, id)
	cur.Spec.Postmortem = &pm
	got := incidentOf(t, w.send(t, "tok-responder", http.MethodPut, "/v1/incidents/"+id, cur, http.StatusOK))
	if p := got.Spec.Postmortem; p == nil || p.RootCause != pm.RootCause || len(p.Actions) != 1 || p.Actions[0].Owner != "person:devops" {
		t.Fatalf("postmortem %+v", got.Spec.Postmortem)
	}
	w.status(t, "tok-responder", id, map[string]any{"status": "closed", "classification": "truePositive"}, http.StatusOK)

	cur = w.get(t, id)
	cur.Spec.Postmortem.Actions[0].Done = true
	got = incidentOf(t, w.send(t, "tok-responder", http.MethodPut, "/v1/incidents/"+id, cur, http.StatusOK))
	if !got.Spec.Postmortem.Actions[0].Done {
		t.Error("the postmortem wasn't editable after closing")
	}
	cur = w.get(t, id)
	cur.Spec.Title = "renamed"
	w.send(t, "tok-responder", http.MethodPut, "/v1/incidents/"+id, cur, http.StatusUnprocessableEntity)
}

// TestIncidents_Roles is criterion 8 and every route by role: Incident
// Responder works Incidents but deletes nothing and changes no rule or
// Component; a Reader reads but doesn't comment; someone with no role
// doesn't see the Project's Incidents.
func TestIncidents_Roles(t *testing.T) {
	w := newWorld028(t)
	a := w.alert(t, w.rule, w.web, resource.SeverityWarning, resource.AlertFiring)
	inc := w.open(t, "tok-responder", map[string]any{"title": "By the responder", "severity": "medium"})
	id, base := inc.Metadata.ID, "/v1/incidents/"+inc.Metadata.ID
	body := func(tok string) any {
		cur := w.get(t, id)
		cur.Spec.Description = "seen by " + tok
		return cur
	}

	// Reads: everyone with a role in the Project.
	for _, tok := range []string{"tok-reader", "tok-responder", "tok-devops"} {
		w.send(t, tok, http.MethodGet, base, nil, http.StatusOK)
		if got := strings.TrimSpace(string(w.send(t, tok, http.MethodGet, base+"/comments", nil, http.StatusOK))); got != "[]" {
			t.Errorf("no comments: %s, want [] (T012 finding F2)", got)
		}
		var list []resource.Incident
		if err := json.Unmarshal(w.send(t, tok, http.MethodGet, "/v1/incidents", nil, http.StatusOK), &list); err != nil || len(list) != 1 {
			t.Errorf("%s lists %d Incidents (%v), want 1", tok, len(list), err)
		}
	}
	w.send(t, "tok-nobody", http.MethodGet, base, nil, http.StatusForbidden)
	var none []resource.Incident
	if err := json.Unmarshal(w.send(t, "tok-nobody", http.MethodGet, "/v1/incidents", nil, http.StatusOK), &none); err != nil || len(none) != 0 {
		t.Errorf("someone with no role lists %d Incidents", len(none))
	}

	// The Reader writes nothing.
	w.send(t, "tok-reader", http.MethodPut, base, body("tok-reader"), http.StatusForbidden)
	w.send(t, "tok-reader", http.MethodPost, base+"/status", map[string]any{"take": true}, http.StatusForbidden)
	w.send(t, "tok-reader", http.MethodPost, base+"/alerts", map[string]any{"add": []string{a}}, http.StatusForbidden)
	w.send(t, "tok-reader", http.MethodPost, base+"/comments", map[string]any{"text": "hi"}, http.StatusForbidden)
	w.send(t, "tok-reader", http.MethodPost, "/v1/incidents", map[string]any{
		"metadata": map[string]any{"ownerRefs": []resource.OwnerRef{{Kind: resource.KindProject, ID: w.proj}}},
		"spec":     map[string]any{"title": "x", "severity": "low"}}, http.StatusForbidden)

	// The responder takes, adds Alerts, comments, resolves.
	w.send(t, "tok-responder", http.MethodPut, base, body("tok-responder"), http.StatusOK)
	w.send(t, "tok-responder", http.MethodPost, base+"/alerts", map[string]any{"add": []string{a}}, http.StatusOK)
	w.status(t, "tok-responder", id, map[string]any{"take": true}, http.StatusOK)
	var c resource.IncidentComment
	if err := json.Unmarshal(w.send(t, "tok-responder", http.MethodPost, base+"/comments", map[string]any{"text": "looking"}, http.StatusCreated), &c); err != nil {
		t.Fatal(err)
	}
	if c.Status.Author != "person:responder" {
		t.Errorf("author %q", c.Status.Author)
	}
	w.status(t, "tok-responder", id, map[string]any{"status": "resolved",
		"resolution": map[string]any{"summary": "scaled up", "overrideReason": "the Alert lags"}}, http.StatusOK)
	// …but deletes nothing, and changes no rule or Component.
	w.send(t, "tok-responder", http.MethodDelete, base+"/comments/"+c.Metadata.ID, nil, http.StatusForbidden)
	w.send(t, "tok-responder", http.MethodDelete, base, nil, http.StatusForbidden)
	rule := w.send(t, "tok-owner", http.MethodGet, "/v1/alertrules/"+w.rule, nil, http.StatusOK)
	w.send(t, "tok-responder", http.MethodPut, "/v1/alertrules/"+w.rule, json.RawMessage(rule), http.StatusForbidden)
	comp := w.send(t, "tok-owner", http.MethodGet, "/v1/components/"+w.web, nil, http.StatusOK)
	w.send(t, "tok-responder", http.MethodPut, "/v1/components/"+w.web, json.RawMessage(comp), http.StatusForbidden)

	// Comments: only the author edits; a Contributor deletes.
	cpath := base + "/comments/" + c.Metadata.ID
	w.send(t, "tok-devops", http.MethodPut, cpath, map[string]any{"text": "not mine"}, http.StatusForbidden)
	var edited resource.IncidentComment
	if err := json.Unmarshal(w.send(t, "tok-responder", http.MethodPut, cpath, map[string]any{"text": "looking at the DB"}, http.StatusOK), &edited); err != nil {
		t.Fatal(err)
	}
	if edited.Spec.Text != "looking at the DB" || edited.Status.EditedAt == nil {
		t.Errorf("edited comment %+v", edited)
	}
	// A comment named beneath another Incident isn't found there.
	other := w.open(t, "tok-devops", map[string]any{"title": "Other", "severity": "low"})
	w.send(t, "tok-devops", http.MethodDelete, "/v1/incidents/"+other.Metadata.ID+"/comments/"+c.Metadata.ID, nil, http.StatusNotFound)
	w.send(t, "tok-devops", http.MethodDelete, base+"/comments/0190d1c0-0000-7000-8000-00000000dead", nil, http.StatusNotFound)
	res := w.do("tok-devops", http.MethodDelete, cpath, nil)
	if res.Code != http.StatusNoContent || res.Header().Get("Serendip-Approval-Id") == "" {
		t.Errorf("Contributor deleting a comment: %d, approval %q", res.Code, res.Header().Get("Serendip-Approval-Id"))
	}
	var left []resource.IncidentComment
	if err := json.Unmarshal(w.send(t, "tok-devops", http.MethodGet, base+"/comments", nil, http.StatusOK), &left); err != nil || len(left) != 0 {
		t.Errorf("%d comments left after the delete", len(left))
	}

	// Platform Incidents are decided at "/": a Project's roles don't reach
	// them.
	plat := incidentOf(t, w.send(t, "tok-owner", http.MethodPost, "/v1/incidents", map[string]any{
		"metadata": map[string]any{}, "spec": map[string]any{"title": "Disk full", "severity": "high"}}, http.StatusCreated))
	w.send(t, "tok-responder", http.MethodGet, "/v1/incidents/"+plat.Metadata.ID, nil, http.StatusForbidden)
	w.send(t, "tok-responder", http.MethodPost, "/v1/incidents", map[string]any{
		"metadata": map[string]any{}, "spec": map[string]any{"title": "x", "severity": "low"}}, http.StatusForbidden)
}

// TestIncidents_DeleteLeavesAnApproval is criterion 11's first half: a
// delete (with its comments) leaves an Approval, and the Alerts stay.
func TestIncidents_DeleteLeavesAnApproval(t *testing.T) {
	w := newWorld028(t)
	a := w.alert(t, w.rule, w.web, resource.SeverityWarning, resource.AlertFiring)
	inc := w.open(t, "tok-devops", map[string]any{"title": "Gone soon", "severity": "low"}, a)
	base := "/v1/incidents/" + inc.Metadata.ID
	w.send(t, "tok-devops", http.MethodPost, base+"/comments", map[string]any{"text": "note"}, http.StatusCreated)
	w.send(t, "tok-devops", http.MethodDelete, base, nil, http.StatusConflict)
	res := w.do("tok-devops", http.MethodDelete, base+"?cascade=true", nil)
	if res.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", res.Code, res.Body)
	}
	ap, err := sqlite.NewStore[resource.ApprovalSpec, resource.ApprovalStatus](w.db, resource.KindApproval).Get(context.Background(), res.Header().Get("Serendip-Approval-Id"))
	if err != nil {
		t.Fatal(err)
	}
	if ap.Status.Phase != resource.ApprovalExecuted || ap.Spec.Action.Target != (resource.Scope{Kind: resource.KindIncident, ID: inc.Metadata.ID}) || len(ap.Status.BlastRadius) != 2 {
		t.Errorf("approval %s at %v, radius %d; want Executed, the Incident and its comment", ap.Status.Phase, ap.Spec.Action.Target, len(ap.Status.BlastRadius))
	}
	w.storedAlert(t, a)
	w.send(t, "tok-owner", http.MethodGet, base, nil, http.StatusNotFound)
}

// TestIncidents_CommentCap: at most 100 comments an Incident (409 past it).
func TestIncidents_CommentCap(t *testing.T) {
	w := newWorld028(t)
	inc := w.open(t, "tok-devops", map[string]any{"title": "Chatty", "severity": "low"})
	path := "/v1/incidents/" + inc.Metadata.ID + "/comments"
	for range resource.MaxIncidentComments {
		w.send(t, "tok-devops", http.MethodPost, path, map[string]any{"text": "+1"}, http.StatusCreated)
	}
	w.send(t, "tok-devops", http.MethodPost, path, map[string]any{"text": "one more"}, http.StatusConflict)
	w.send(t, "tok-devops", http.MethodPost, path, map[string]any{"text": ""}, http.StatusBadRequest)
}

// TestIncidents_CreateChecks: what a create refuses, and the list filters.
func TestIncidents_CreateChecks(t *testing.T) {
	w := newWorld028(t)
	in := func(spec map[string]any) map[string]any {
		return map[string]any{"metadata": map[string]any{"ownerRefs": []resource.OwnerRef{{Kind: resource.KindProject, ID: w.proj}}}, "spec": spec}
	}
	for name, spec := range map[string]map[string]any{
		"no severity, no Alerts": {"title": "x"},
		"no title":               {"severity": "low"},
		"resolved":               {"title": "x", "severity": "low", "status": "resolved"},
		"classified":             {"title": "x", "severity": "low", "classification": "truePositive"},
		"a postmortem":           {"title": "x", "severity": "low", "postmortem": map[string]any{"summary": "early"}},
	} {
		if got := w.do("tok-devops", http.MethodPost, "/v1/incidents", in(spec)); got.Code != http.StatusBadRequest && got.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d %s", name, got.Code, got.Body)
		}
	}
	owned := w.open(t, "tok-devops", map[string]any{"title": "Mine", "severity": "high", "owner": "person:devops"})
	if owned.Spec.Status != resource.IncidentActive || !owned.Status.SeverityPinned {
		t.Errorf("with an owner: %s pinned %v; want active, pinned", owned.Spec.Status, owned.Status.SeverityPinned)
	}
	second := w.open(t, "tok-devops", map[string]any{"title": "Low", "severity": "low"})
	if second.Status.Number != owned.Status.Number+1 {
		t.Errorf("numbers %d then %d", owned.Status.Number, second.Status.Number)
	}
	for q, want := range map[string]int{"": 2, "?status=active": 1, "?severity=low": 1, "?owner=person:devops": 1, "?limit=1": 1, "?status=closed": 0} {
		var list []resource.Incident
		if err := json.Unmarshal(w.send(t, "tok-devops", http.MethodGet, "/v1/incidents"+q, nil, http.StatusOK), &list); err != nil || len(list) != want {
			t.Errorf("list%s: %d, want %d", q, len(list), want)
		}
		if q == "" && len(list) == 2 && list[0].Status.Number != second.Status.Number {
			t.Error("not newest first")
		}
	}
	w.send(t, "tok-devops", http.MethodGet, "/v1/incidents?status=done", nil, http.StatusBadRequest)
}

// A person's resolve, reopen and higher severity notify the channels the
// Incident was opened with (plan decision 5), and wake the delivery loop.
func TestIncidents_PersonsChangesNotify(t *testing.T) {
	var woken []string
	w := newWorld028(t, api.WithIncidentDelivery(func(id string) { woken = append(woken, id) }))
	incidents := sqlite.NewStore[resource.IncidentSpec, resource.IncidentStatus](w.db, resource.KindIncident).SetResourceUniqueKey(resource.IncidentNumberKey)
	sent := resource.AlertDelivery{ChannelID: "ch1", Event: resource.DeliveryEventOpened, State: resource.DeliverySent, At: time.Now().UTC()}
	inc, err := incidents.Create(context.Background(), resource.Incident{
		Metadata: resource.Metadata{Name: "INC-900", OwnerRefs: []resource.OwnerRef{{Kind: resource.KindProject, ID: w.proj}}},
		Spec:     resource.IncidentSpec{Title: "Opened by a rule", Severity: resource.IncidentMedium, Status: resource.IncidentActive},
		Status:   resource.IncidentStatus{Number: 900, OpenedAt: time.Now().UTC(), Deliveries: []resource.AlertDelivery{sent}},
	})
	if err != nil {
		t.Fatal(err)
	}
	id := inc.Metadata.ID
	pending := func(i resource.Incident, event string) int {
		n := 0
		for _, d := range i.Status.Deliveries {
			if d.Event == event && d.State == resource.DeliveryPending && d.ChannelID == "ch1" {
				n++
			}
		}
		return n
	}
	got := w.status(t, "tok-responder", id, map[string]any{"status": "resolved", "resolution": map[string]any{"summary": "fixed"}}, http.StatusOK)
	if pending(got, resource.DeliveryEventResolved) != 1 {
		t.Errorf("resolving queued %+v", got.Status.Deliveries)
	}
	got = w.status(t, "tok-responder", id, map[string]any{"status": "active"}, http.StatusOK)
	if pending(got, resource.DeliveryEventReopened) != 1 {
		t.Errorf("reopening queued %+v", got.Status.Deliveries)
	}
	cur := w.get(t, id)
	cur.Spec.Severity = resource.IncidentHigh
	got = incidentOf(t, w.send(t, "tok-responder", http.MethodPut, "/v1/incidents/"+id, cur, http.StatusOK))
	if pending(got, resource.DeliveryEventSeverityRaised) != 1 {
		t.Errorf("raising the severity queued %+v", got.Status.Deliveries)
	}
	if len(woken) != 3 || woken[0] != id {
		t.Errorf("delivery woken for %v, want %s three times", woken, id)
	}
	// Lowering it queues nothing more.
	cur = w.get(t, id)
	cur.Spec.Severity = resource.IncidentLow
	got = incidentOf(t, w.send(t, "tok-responder", http.MethodPut, "/v1/incidents/"+id, cur, http.StatusOK))
	if pending(got, resource.DeliveryEventSeverityRaised) != 1 {
		t.Errorf("lowering the severity queued %+v", got.Status.Deliveries)
	}
}

// An Incident opened by hand notifies as one a rule opens (RP-118): its
// Alerts' rules' channels, or with no Alerts, the Project's default
// channels.
func TestIncidents_ByHandNotifies(t *testing.T) {
	var woken []string
	w := newWorld028(t, api.WithIncidentDelivery(func(id string) { woken = append(woken, id) }))
	channels := sqlite.NewStore[resource.NotificationChannelSpec, resource.NotificationChannelStatus](w.db, resource.KindNotificationChannel)
	mkChannel := func(name string, dflt bool) string {
		c, err := channels.Create(context.Background(), resource.NotificationChannel{
			Metadata: resource.Metadata{Name: name, OwnerRefs: []resource.OwnerRef{{Kind: resource.KindProject, ID: w.proj}}},
			Spec:     resource.NotificationChannelSpec{Type: "webhook", Default: dflt},
		})
		if err != nil {
			t.Fatal(err)
		}
		return c.Metadata.ID
	}
	projectDefault, named := mkChannel("team", true), mkChannel("oncall", false)
	namedRule := w.mkAs("tok-owner", "/v1/alertrules", alertRule("named", resource.Scope{Kind: resource.KindApplication, ID: w.app}, w.dev, named))
	opened := func(i resource.Incident) []string {
		var out []string
		for _, d := range i.Status.Deliveries {
			if d.Event == resource.DeliveryEventOpened && d.State == resource.DeliveryPending {
				out = append(out, d.ChannelID)
			}
		}
		return out
	}
	for name, c := range map[string]struct {
		alerts []string
		want   string
	}{
		"a rule naming a channel": {[]string{w.alert(t, namedRule, w.web, resource.SeverityWarning, resource.AlertFiring)}, named},
		"a rule naming none":      {[]string{w.alert(t, w.rule, w.web, resource.SeverityWarning, resource.AlertFiring)}, projectDefault},
		"no Alerts":               {nil, projectDefault},
	} {
		spec := map[string]any{"title": name}
		if c.alerts == nil {
			spec["severity"] = "low"
		}
		inc := w.open(t, "tok-devops", spec, c.alerts...)
		if got := opened(inc); len(got) != 1 || got[0] != c.want {
			t.Errorf("%s: opened to %v, want [%s]", name, got, c.want)
		}
		if len(woken) == 0 || woken[len(woken)-1] != inc.Metadata.ID {
			t.Errorf("%s: delivery not woken", name)
		}
	}
}
