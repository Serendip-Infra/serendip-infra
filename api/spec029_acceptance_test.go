package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 029 T008: investigation, history and AI routes.

func (w *runWorld) invPath(rest string) string {
	return "/v1/incidents/" + w.incident + "/investigations" + rest
}

// readN reads path on the run session and returns its read number.
func (w *runWorld) readN(t *testing.T, run, path string) int {
	t.Helper()
	got := w.do(run, http.MethodGet, path, nil)
	n, err := strconv.Atoi(got.Header().Get("Serendip-Read"))
	if err != nil {
		t.Fatalf("read %s: %d %s", path, got.Code, got.Body)
	}
	return n
}

// diagnosed runs one investigation to success as the Log Reader (who may
// read logs): its root cause rc1 cites a logs read, and recommendation
// rec1 prepares action.
func (w *runWorld) diagnosed(t *testing.T, action map[string]any) string {
	t.Helper()
	var inv resource.Investigation
	if err := json.Unmarshal(w.send(t, "tok-logreader", http.MethodPost, w.invPath(""), map[string]any{"notes": "why?", "access": "cluster"}, http.StatusCreated), &inv); err != nil {
		t.Fatal(err)
	}
	iid := inv.Metadata.ID
	run := w.claim(t, "tok-logreader", iid)
	logs := w.readN(t, run, "/v1/deployments/"+w.dep+"/logs")
	rec := map[string]any{"id": "rec1", "title": "promote the release on", "addresses": []any{"rc1"},
		"target": map[string]any{"kind": "Deployment", "id": w.dep}}
	if action != nil {
		rec["action"] = action
	}
	w.send(t, run, http.MethodPost, w.runPath(iid, "submit"), map[string]any{"report": map[string]any{
		"summary": "web can't reach its database", "result": "rootCauseIdentified",
		"rootCauses": []any{map[string]any{"id": "rc1", "statement": "the database password is refused", "confidence": "high",
			"findings": []any{map[string]any{"read": logs, "excerpt": "connecting with password [secret: db-password]"}}}},
		"recommendations": []any{rec},
	}}, http.StatusOK)
	got := w.get(t, iid)
	if got.Status.State != resource.InvestigationSucceeded {
		t.Fatalf("diagnosed: %s %+v", got.Status.State, got.Status.Validation)
	}
	return iid
}

// A second active investigation is 409, naming the first; a Reader can't
// start one.
func TestInvestigations_OneActive(t *testing.T) {
	w := newRunWorld(t)
	w.send(t, "tok-reader", http.MethodPost, w.invPath(""), nil, http.StatusForbidden)
	raw := w.send(t, "tok-responder", http.MethodPost, w.invPath(""), map[string]any{"windowMinutes": 5}, http.StatusCreated)
	var first resource.Investigation
	_ = json.Unmarshal(raw, &first)
	if first.Spec.Trigger != resource.TriggerOnDemand || first.Status.State != resource.InvestigationPending || first.Status.RequestedBy != "person:responder" {
		t.Fatalf("started: %s", raw)
	}
	got := w.do("tok-responder", http.MethodPost, w.invPath(""), nil)
	if got.Code != http.StatusConflict || !strings.Contains(got.Body.String(), first.Metadata.ID) {
		t.Errorf("second: %d %s", got.Code, got.Body)
	}
	// Cancelled, it's no longer active, and another may start.
	w.send(t, "tok-responder", http.MethodPost, w.invPath("/"+first.Metadata.ID+"/cancel"), nil, http.StatusOK)
	w.send(t, "tok-responder", http.MethodPost, w.invPath("/"+first.Metadata.ID+"/cancel"), nil, http.StatusConflict)
	w.send(t, "tok-responder", http.MethodPost, w.invPath(""), nil, http.StatusCreated)
	// The timeline shows the investigations, from the children.
	var tl struct {
		Entries []struct {
			Type            string `json:"type"`
			InvestigationID string `json:"investigationId"`
			State           string `json:"state"`
		} `json:"entries"`
	}
	_ = json.Unmarshal(w.send(t, "tok-reader", http.MethodGet, "/v1/incidents/"+w.incident+"/timeline", nil, http.StatusOK), &tl)
	var started, finished int
	for _, e := range tl.Entries {
		switch e.Type {
		case "investigationStarted":
			started++
		case "investigationFinished":
			finished++
			if e.InvestigationID != first.Metadata.ID || e.State != "cancelled" {
				t.Errorf("finished entry: %+v", e)
			}
		}
	}
	if started != 2 || finished != 1 {
		t.Errorf("timeline: %d started, %d finished, want 2 and 1", started, finished)
	}
}

// Criterion 12 (unit): applying a prepared promote as a Contributor goes
// through the ordinary route, with the investigation as the audit row's
// cause, and marks it applied; a Reader is refused by the route.
func TestInvestigations_ApplyAsTheCaller(t *testing.T) {
	w := newRunWorld(t)
	w.running(t, w.dep, "r1")
	iid := w.diagnosed(t, map[string]any{"operation": "deployments_promote", "args": map[string]any{"id": w.dep, "to": w.staging}})
	apply := w.invPath("/" + iid + "/recommendations/rec1/apply")

	// The read view carries the request apply will send, so a client
	// shows it before Apply.
	var view struct {
		Status struct {
			Report struct {
				Recommendations []struct {
					Request *struct{ Method, Path, Refused string } `json:"request"`
				} `json:"recommendations"`
			} `json:"report"`
		} `json:"status"`
	}
	_ = json.Unmarshal(w.send(t, "tok-reader", http.MethodGet, w.invPath("/"+iid), nil, http.StatusOK), &view)
	if recs := view.Status.Report.Recommendations; len(recs) != 1 || recs[0].Request == nil ||
		recs[0].Request.Method != http.MethodPost || recs[0].Request.Path != "/v1/deployments/"+w.dep+"/promote" || recs[0].Request.Refused != "" {
		t.Errorf("view's recommendations: %+v", view.Status.Report.Recommendations)
	}

	got := w.do("tok-reader", http.MethodPost, apply, nil)
	if got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), "serendip/deployments") {
		t.Fatalf("Reader's apply: %d %s", got.Code, got.Body)
	}
	raw := w.send(t, "tok-devops", http.MethodPost, apply, nil, http.StatusOK)
	var out struct {
		Operation, Method, Path string
		Status                  int
	}
	_ = json.Unmarshal(raw, &out)
	if out.Operation != "deployments_promote" || out.Method != http.MethodPost || out.Path != "/v1/deployments/"+w.dep+"/promote" {
		t.Errorf("apply: %s", raw)
	}
	// Both the promote and the Reader's refused attempt name the
	// investigation.
	rows, err := w.db.Query(`SELECT actor FROM audit_log WHERE cause = ? AND kind = 'Deployment' ORDER BY id`, "investigation:"+iid+"/recommendation:rec1")
	if err != nil {
		t.Fatal(err)
	}
	var actors []string
	for rows.Next() {
		var a string
		_ = rows.Scan(&a)
		actors = append(actors, a)
	}
	_ = rows.Close()
	if len(actors) != 2 || actors[0] != "person:reader" || actors[1] != "person:devops" {
		t.Errorf("audit rows with the cause: %v", actors)
	}
	inv := w.get(t, iid)
	if j := inv.Status.Judgements; j == nil || j.Recommendations["rec1"] != resource.JudgementApplied || j.By != "person:devops" {
		t.Errorf("judgements after apply: %+v", inv.Status.Judgements)
	}
}

// Scaling to zero is never prepared (RP-137): submit drops the action,
// keeps the recommendation as text and records why, so there's nothing to
// apply and the Deployment is untouched. An action off the allowlist is
// dropped the same way.
func TestInvestigations_ScaleToZeroIsNeverPrepared(t *testing.T) {
	w := newRunWorld(t)
	var dep resource.Deployment
	_ = json.Unmarshal(w.send(t, "tok-owner", http.MethodGet, "/v1/deployments/"+w.dep, nil, http.StatusOK), &dep)
	doc := map[string]any{"metadata": map[string]any{"name": "web", "resourceVersion": dep.Metadata.ResourceVersion,
		"ownerRefs": dep.Metadata.OwnerRefs}, "spec": map[string]any{"component": w.web, "overrides": map[string]any{"config": map[string]any{"replicas": 0}}}}
	for _, action := range []map[string]any{
		{"operation": "deployments_update", "args": map[string]any{"id": w.dep, "resource": doc}},
		{"operation": "components_delete", "args": map[string]any{"id": w.web}},
	} {
		iid := w.diagnosed(t, action)
		inv := w.get(t, iid)
		rec := inv.Status.Report.Recommendations[0]
		if rec.Action != nil || rec.Title == "" || len(inv.Status.Validation) == 0 {
			t.Errorf("%s: action %+v, title %q, validation %+v", action["operation"], rec.Action, rec.Title, inv.Status.Validation)
		}
		got := w.do("tok-owner", http.MethodPost, w.invPath("/"+iid+"/recommendations/rec1/apply"), nil)
		if got.Code != http.StatusConflict || !strings.Contains(got.Body.String(), "no prepared action") {
			t.Errorf("%s: apply %d %s", action["operation"], got.Code, got.Body)
		}
	}
	var after resource.Deployment
	_ = json.Unmarshal(w.send(t, "tok-owner", http.MethodGet, "/v1/deployments/"+w.dep, nil, http.StatusOK), &after)
	if after.Metadata.ResourceVersion != dep.Metadata.ResourceVersion {
		t.Errorf("the Deployment changed: %d to %d", dep.Metadata.ResourceVersion, after.Metadata.ResourceVersion)
	}
}

// Criterion 12 (unit): judgements are stored with who and when, refused
// for unknown IDs, and given to the next run's context.
func TestInvestigations_JudgementsReachTheNextRun(t *testing.T) {
	w := newRunWorld(t)
	iid := w.diagnosed(t, nil)
	judge := w.invPath("/" + iid + "/judge")
	w.send(t, "tok-reader", http.MethodPost, judge, map[string]any{"rootCauses": map[string]any{"rc1": "accepted"}}, http.StatusForbidden)
	w.send(t, "tok-responder", http.MethodPost, judge, map[string]any{"rootCauses": map[string]any{"rc9": "accepted"}}, http.StatusBadRequest)
	w.send(t, "tok-responder", http.MethodPost, judge, map[string]any{"rootCauses": map[string]any{"rc1": "maybe"}}, http.StatusBadRequest)
	w.send(t, "tok-responder", http.MethodPost, judge, map[string]any{}, http.StatusBadRequest)
	w.send(t, "tok-responder", http.MethodPost, judge, map[string]any{
		"rootCauses": map[string]any{"rc1": "accepted"}, "recommendations": map[string]any{"rec1": "dismissed"}}, http.StatusOK)
	j := w.get(t, iid).Status.Judgements
	if j == nil || j.RootCauses["rc1"] != "accepted" || j.Recommendations["rec1"] != "dismissed" || j.By != "person:responder" || j.At == nil {
		t.Fatalf("judgements: %+v", j)
	}

	next := w.start(t)
	raw := w.send(t, "tok-logreader", http.MethodPost, w.runPath(next, "claim"), map[string]any{"runnerType": "plugin"}, http.StatusOK)
	var claim struct {
		Context struct {
			Earlier []struct {
				ID         string `json:"id"`
				RootCauses []struct {
					ID, Text, Judgement string
				} `json:"rootCauses"`
				Recommendations []struct {
					ID, Judgement string
				} `json:"recommendations"`
			} `json:"earlier"`
		} `json:"context"`
	}
	if err := json.Unmarshal(raw, &claim); err != nil || len(claim.Context.Earlier) != 1 {
		t.Fatalf("claim context: %s (%v)", raw, err)
	}
	e := claim.Context.Earlier[0]
	if e.ID != iid || e.RootCauses[0].Judgement != "accepted" || e.RootCauses[0].Text != "the database password is refused" || e.Recommendations[0].Judgement != "dismissed" {
		t.Errorf("earlier: %+v", e)
	}
}

// Criterion 11 (unit): a Reader without Log Reader sees the logs finding
// and its read as hidden, with no excerpt; the Log Reader sees them.
func TestInvestigations_ReadersView(t *testing.T) {
	w := newRunWorld(t)
	iid := w.diagnosed(t, nil)
	type view struct {
		Status struct {
			Path []struct {
				N         int    `json:"n"`
				Operation string `json:"operation"`
				Hidden    bool   `json:"hidden"`
				Kind      string `json:"kind"`
			} `json:"path"`
			Report struct {
				Summary    string `json:"summary"`
				RootCauses []struct {
					Statement string `json:"statement"`
					Findings  []map[string]any
				} `json:"rootCauses"`
			} `json:"report"`
		} `json:"status"`
	}
	read := func(token string) view {
		var v view
		raw := w.send(t, token, http.MethodGet, w.invPath("/"+iid), nil, http.StatusOK)
		if err := json.Unmarshal(raw, &v); err != nil || len(v.Status.Path) == 0 || len(v.Status.Report.RootCauses) != 1 {
			t.Fatalf("%s: %s (%v)", token, raw, err)
		}
		if strings.Contains(string(raw), runSecretValue) {
			t.Errorf("%s: a Secret value in the view", token)
		}
		return v
	}
	r := read("tok-reader")
	f := r.Status.Report.RootCauses[0].Findings[0]
	if f["hidden"] != true || f["kind"] != "Deployment" || f["excerpt"] != nil {
		t.Errorf("Reader's finding: %+v", f)
	}
	if p := r.Status.Path[0]; !p.Hidden || p.Operation != "" || p.Kind != "Deployment" {
		t.Errorf("Reader's path: %+v", p)
	}
	if r.Status.Report.Summary == "" || r.Status.Report.RootCauses[0].Statement == "" {
		t.Errorf("the report's own text should stay: %+v", r.Status.Report)
	}
	l := read("tok-logreader")
	if f := l.Status.Report.RootCauses[0].Findings[0]; f["hidden"] != nil || f["excerpt"] == nil {
		t.Errorf("Log Reader's finding: %+v", f)
	}
	if p := l.Status.Path[0]; p.Hidden || p.Operation != "deployments_logs" {
		t.Errorf("Log Reader's path: %+v", p)
	}
	// The list gives the same view.
	raw := w.send(t, "tok-reader", http.MethodGet, w.invPath(""), nil, http.StatusOK)
	if !strings.Contains(string(raw), `"hidden":true`) || strings.Contains(string(raw), "[secret: db-password]") {
		t.Errorf("Reader's list: %s", raw)
	}
}

// Criterion 15 (unit): a postmortem draft needs a resolved Incident, and
// its report's draft is never written to the Incident.
func TestInvestigations_PostmortemDraftStaysInTheReport(t *testing.T) {
	w := newRunWorld(t)
	draft := "/v1/incidents/" + w.incident + "/postmortem/draft"
	w.send(t, "tok-responder", http.MethodPost, draft, nil, http.StatusConflict)
	w.send(t, "tok-owner", http.MethodPost, "/v1/incidents/"+w.incident+"/status", map[string]any{
		"status": "resolved", "resolution": map[string]any{"summary": "rotated the password"}}, http.StatusOK)
	var inv resource.Investigation
	_ = json.Unmarshal(w.send(t, "tok-responder", http.MethodPost, draft, nil, http.StatusCreated), &inv)
	if inv.Spec.Purpose != resource.PurposePostmortem {
		t.Fatalf("draft: %+v", inv.Spec)
	}
	run := w.claim(t, "tok-logreader", inv.Metadata.ID)
	n := w.readN(t, run, "/v1/incidents/"+w.incident+"/timeline")
	w.send(t, run, http.MethodPost, w.runPath(inv.Metadata.ID, "submit"), map[string]any{"report": map[string]any{
		"summary": "a rotated password wasn't rolled out", "result": "rootCauseIdentified",
		"rootCauses": []any{map[string]any{"id": "rc1", "statement": "stale password", "confidence": "medium",
			"findings": []any{map[string]any{"read": n}}}},
		"draft": map[string]any{"summary": "web was down for 20 minutes", "rootCause": "stale password"},
	}}, http.StatusOK)
	if got := w.get(t, inv.Metadata.ID).Status.Report; got == nil || got.Draft == nil || got.Draft.Summary == "" {
		t.Fatalf("draft not kept: %+v", got)
	}
	var inc resource.Incident
	_ = json.Unmarshal(w.send(t, "tok-owner", http.MethodGet, "/v1/incidents/"+w.incident, nil, http.StatusOK), &inc)
	if inc.Spec.Postmortem != nil {
		t.Errorf("the Incident's postmortem was written: %+v", inc.Spec.Postmortem)
	}
}

// Criterion 14 (unit): history lists closed Incidents sharing a
// Component, with accepted causes, filtered to what the caller may read.
func TestInvestigations_HistoryFiltersToReadable(t *testing.T) {
	w := newRunWorld(t)
	ctx := audit.WithActor(context.Background(), "person:owner")
	incs := sqlite.NewStore[resource.IncidentSpec, resource.IncidentStatus](w.db, resource.KindIncident)
	affected := []resource.Scope{{Kind: resource.KindComponent, ID: w.web}}
	cur, err := incs.Get(ctx, w.incident)
	if err != nil {
		t.Fatal(err)
	}
	cur.Spec.Affected = affected
	if _, err := incs.Update(ctx, cur); err != nil {
		t.Fatal(err)
	}
	closed := func(project, title string, number int64, ago time.Duration) string {
		at := time.Now().UTC().Add(-ago)
		inc, err := incs.Create(ctx, resource.Incident{
			Metadata: resource.Metadata{Name: "INC-" + strconv.FormatInt(number, 10), OwnerRefs: []resource.OwnerRef{{Kind: resource.KindProject, ID: project}}},
			Spec: resource.IncidentSpec{Title: title, Severity: resource.IncidentSeverity("low"), Status: resource.IncidentClosed,
				Affected: affected, Classification: "truePositive"},
			Status: resource.IncidentStatus{Number: number, OpenedAt: at.Add(-time.Hour), ClosedAt: &at},
		})
		if err != nil {
			t.Fatal(err)
		}
		return inc.Metadata.ID
	}
	mine := closed(w.proj, "the same password", 900, 48*time.Hour)
	closed(w.other, "elsewhere", 901, 24*time.Hour)
	closed(w.proj, "too old", 902, 91*24*time.Hour)

	type hist struct {
		Causes []resource.PastCause `json:"causes"`
	}
	var r, o hist
	_ = json.Unmarshal(w.send(t, "tok-reader", http.MethodGet, "/v1/incidents/"+w.incident+"/history", nil, http.StatusOK), &r)
	_ = json.Unmarshal(w.send(t, "tok-owner", http.MethodGet, "/v1/incidents/"+w.incident+"/history", nil, http.StatusOK), &o)
	if len(r.Causes) != 1 || r.Causes[0].IncidentID != mine {
		t.Errorf("Reader's history: %+v", r.Causes)
	}
	if len(o.Causes) != 2 || o.Causes[0].Title != "elsewhere" {
		t.Errorf("Owner's history: %+v", o.Causes)
	}
}

// Connection writes are an Owner's at "/": a Contributor at "/" is
// refused, and the key's Secret needs its value's read.
func TestAI_ConnectionIsOwnersOnly(t *testing.T) {
	w := newRunWorld(t)
	people["tok-rootcontrib"] = identity.Principal{Subject: "sub-rootcontrib", Name: "rootcontrib"}
	t.Cleanup(func() { delete(people, "tok-rootcontrib") })
	w.send(t, "tok-owner", http.MethodPost, "/v1/authorization/roleAssignments",
		assignment(resource.PrincipalPerson, "sub-rootcontrib", policy.ContributorRoleID, resource.RootScope), http.StatusCreated)
	conn := map[string]any{"spec": map[string]any{"enabled": true, "baseURL": "http://192.168.1.20:8080/v1", "model": "qwen3.5-4b"}}

	w.send(t, "tok-rootcontrib", http.MethodPut, "/v1/ai/connection", conn, http.StatusForbidden)
	w.send(t, "tok-rootcontrib", http.MethodGet, "/v1/ai/connection", nil, http.StatusOK)
	w.send(t, "tok-owner", http.MethodPut, "/v1/ai/connection", map[string]any{"spec": map[string]any{"enabled": true}}, http.StatusBadRequest)
	w.send(t, "tok-owner", http.MethodPut, "/v1/ai/connection", map[string]any{"spec": map[string]any{
		"enabled": true, "baseURL": "http://x", "model": "m", "source": "package"}}, http.StatusBadRequest)
	w.send(t, "tok-owner", http.MethodPut, "/v1/ai/connection", conn, http.StatusCreated)
	var c resource.AIConnection
	_ = json.Unmarshal(w.send(t, "tok-rootcontrib", http.MethodGet, "/v1/ai/connection", nil, http.StatusOK), &c)
	if !c.Spec.Enabled || c.Spec.Source != resource.AISourceManual || c.Spec.Model != "qwen3.5-4b" {
		t.Errorf("connection: %+v", c.Spec)
	}
	// No inference provider wired: the test says so.
	w.send(t, "tok-owner", http.MethodPost, "/v1/ai/connection/test", nil, http.StatusServiceUnavailable)

	var st struct {
		Tier            string `json:"tier"`
		RunnerConnected bool   `json:"runnerConnected"`
		Hint            string `json:"hint"`
	}
	w.send(t, "tok-reader", http.MethodGet, "/v1/ai", nil, http.StatusForbidden)
	_ = json.Unmarshal(w.send(t, "tok-rootcontrib", http.MethodGet, "/v1/ai", nil, http.StatusOK), &st)
	if st.Tier != "tooSmall" || !st.RunnerConnected || st.Hint == "" {
		t.Errorf("status: %+v", st)
	}

	// An Owner who can't read the key can't send it to another endpoint
	// either (spec 035 T054), but may change the rest.
	keyed := func(baseURL, model string) map[string]any {
		return map[string]any{"spec": map[string]any{"enabled": true, "baseURL": baseURL, "model": model, "apiKeySecret": w.secret}}
	}
	w.send(t, "tok-owner", http.MethodPut, "/v1/ai/connection", keyed("http://a.test/v1", "m"), http.StatusOK)
	w.send(t, "tok-owner", http.MethodPost, "/v1/authorization/roleAssignments",
		assignment(resource.PrincipalPerson, "sub-rootcontrib", policy.OwnerRoleID, resource.RootScope), http.StatusCreated)
	w.send(t, "tok-rootcontrib", http.MethodPut, "/v1/ai/connection", keyed("http://b.test/v1", "m"), http.StatusForbidden)
	w.send(t, "tok-rootcontrib", http.MethodPut, "/v1/ai/connection", keyed("http://a.test/v1", "m2"), http.StatusOK)
	if w.secret == "" {
		t.Error("no secret to name")
	}
}

// The watchers' poll answers the pending investigations the caller may
// run: automatic ones in its scopes, and its own on-demand ones asking for
// a watcher. The watcher is then seen.
func TestAI_WorkPoll(t *testing.T) {
	w := newRunWorld(t)
	work := func(token, query string) []string {
		var out struct {
			Investigations []struct{ ID string } `json:"investigations"`
		}
		_ = json.Unmarshal(w.send(t, token, http.MethodGet, "/v1/ai/work?"+query, nil, http.StatusOK), &out)
		var ids []string
		for _, i := range out.Investigations {
			ids = append(ids, i.ID)
		}
		return ids
	}
	w.send(t, "tok-logreader", http.MethodGet, "/v1/ai/work?wait=1h", nil, http.StatusBadRequest)
	if got := work("tok-logreader", "name=laptop"); len(got) != 0 {
		t.Fatalf("nothing pending: %v", got)
	}
	// Someone else's on-demand run isn't this watcher's.
	other := w.start(t)
	if got := work("tok-logreader", "name=laptop&scope="+w.proj); len(got) != 0 {
		t.Errorf("another's on-demand run: %v", got)
	}
	w.send(t, "tok-owner", http.MethodPost, w.invPath("/"+other+"/cancel"), nil, http.StatusOK)
	var mine resource.Investigation
	_ = json.Unmarshal(w.send(t, "tok-logreader", http.MethodPost, w.invPath(""), map[string]any{"runner": "watcher"}, http.StatusCreated), &mine)
	if got := work("tok-logreader", "name=laptop&version=0.29"); len(got) != 1 || got[0] != mine.Metadata.ID {
		t.Errorf("own watcher run: %v", got)
	}
	// A Reader can't run it, so it's never offered to them.
	if got := work("tok-reader", "name=x&scope=/"); len(got) != 0 {
		t.Errorf("Reader: %v", got)
	}
	// An automatic one, in scope.
	w.send(t, "tok-owner", http.MethodPost, w.invPath("/"+mine.Metadata.ID+"/cancel"), nil, http.StatusOK)
	auto, err := w.writer.Create(audit.WithActor(context.Background(), "system:alerts"), resource.Investigation{
		Metadata: resource.Metadata{OwnerRefs: []resource.OwnerRef{{Kind: resource.KindIncident, ID: w.incident}}},
		Spec:     resource.InvestigationSpec{Purpose: resource.PurposeDiagnosis, Trigger: resource.TriggerAutomatic},
		Status:   resource.InvestigationStatus{RequestedBy: "rule:r1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := work("tok-logreader", "name=laptop&scope="+w.other); len(got) != 0 {
		t.Errorf("out of scope: %v", got)
	}
	if got := work("tok-logreader", "name=laptop&scope="+w.proj); len(got) != 1 || got[0] != auto.Metadata.ID {
		t.Errorf("in scope: %v", got)
	}
	var st struct {
		RunnerConnected bool `json:"runnerConnected"`
		Watchers        []struct {
			Name, Version, Actor string
		} `json:"watchers"`
	}
	_ = json.Unmarshal(w.send(t, "tok-owner", http.MethodGet, "/v1/ai", nil, http.StatusOK), &st)
	if !st.RunnerConnected || len(st.Watchers) != 2 || st.Watchers[0].Actor != "person:logreader" {
		t.Errorf("watchers: %+v", st)
	}
}

// The long poll wakes when an investigation is created.
func TestAI_WorkPollWaits(t *testing.T) {
	w := newRunWorld(t)
	done := make(chan []byte, 1)
	go func() {
		done <- w.do("tok-logreader", http.MethodGet, "/v1/ai/work?wait=10s", nil).Body.Bytes()
	}()
	time.Sleep(200 * time.Millisecond)
	var mine resource.Investigation
	_ = json.Unmarshal(w.send(t, "tok-logreader", http.MethodPost, w.invPath(""), map[string]any{"runner": "watcher"}, http.StatusCreated), &mine)
	select {
	case b := <-done:
		if !strings.Contains(string(b), mine.Metadata.ID) {
			t.Errorf("woke with %s", b)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the poll didn't wake")
	}
}
