package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/template"
)

// Spec 027 (templates and a scaffolder): the API's acceptance tests, T010.
// Criteria 3–11 and 13, end to end through the HTTP server over SQLite.
// The unit tests beside the handlers (template_handler_test.go,
// template_create_test.go) and in core/template check the same rules
// piece by piece; these run each criterion as a user would meet it.

// publish posts a version of tid labelled label, with params (a JSON
// Schema, "" for none) and the Components' JSON, and returns the answer.
func (w *world026) publish(token, tid, label, params string, comps ...string) (int, []byte) {
	if params == "" {
		params = `{"type":"object","properties":{}}`
	}
	raws := make([]json.RawMessage, len(comps))
	for i, c := range comps {
		raws[i] = json.RawMessage(c)
	}
	got := w.do(token, http.MethodPost, "/v1/templates/"+tid+"/versions", map[string]any{
		"metadata": map[string]any{"name": label},
		"spec":     map[string]any{"parameters": json.RawMessage(params), "body": map[string]any{"components": raws}},
	})
	return got.Code, got.Body.Bytes()
}

func (w *world026) mustPublish(t *testing.T, tid, label, params string, comps ...string) {
	t.Helper()
	if code, body := w.publish("tok-owner", tid, label, params, comps...); code != http.StatusCreated {
		t.Fatalf("publish %s: %d %s", label, code, body)
	}
}

func decodeCreated(t *testing.T, raw []byte) created027 {
	t.Helper()
	var got created027
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

// eventLog records every event the server publishes.
type eventLog struct {
	mu     sync.Mutex
	events []event.Event
}

func watchEvents(t *testing.T, bus event.Bus) *eventLog {
	t.Helper()
	l := &eventLog{}
	t.Cleanup(bus.Subscribe("", func(e event.Event) {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.events = append(l.events, e)
	}))
	return l
}

func (l *eventLog) take() []event.Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.events
	l.events = nil
	return out
}

// captureLog sends the standard logger, which serendipd logs through, to a
// buffer for the rest of the test.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(prev) })
	return &buf
}

// twoTier is a Project template of two Components: worker depends on api,
// and each takes parameters, so the second one is where a late problem
// lands.
const twoTierParams = `{"type":"object","required":["name"],"properties":{
	"name":{"type":"string"},
	"workerImage":{"type":"string","default":"nginx:1.27-alpine"},
	"apiPort":{"type":"integer","minimum":1,"maximum":65535,"default":80}}}`

var twoTierComps = []string{
	`{"name":"api","image":"nginx:1.27-alpine","ports":[{"name":"http","port":{"$param":"apiPort"}}],"env":{"OWNER":"${name}"}}`,
	`{"name":"worker","image":{"$param":"workerImage"},"env":{"GREETING":"hello ${name}"},
	  "dependencies":[{"component":"api","port":"http","env":"API_URL"}]}`,
}

func (w *world026) twoTier(t *testing.T, name string) string {
	t.Helper()
	tid := w.mkAs("tok-owner", "/v1/templates", templateDoc(name, w.proj))
	w.mustPublish(t, tid, "1.0", twoTierParams, twoTierComps...)
	return tid
}

// nothingNamed fails if any of the names is stored as kind.
func (w *world026) nothingNamed(t *testing.T, kind resource.Kind, names ...string) {
	t.Helper()
	for _, n := range names {
		if got := w.named(t, kind, n); got != 0 {
			t.Errorf("%s %s was left behind", kind, n)
		}
	}
}

// TestSpec027Criterion3_AllOrNothing: a refusal by validation on the last
// Component, by authorization, or a failure while writing, each leave no
// Application, Component, Deployment, audit row or event.
func TestSpec027Criterion3_AllOrNothing(t *testing.T) {
	w := newWorld026(t)
	tid := w.twoTier(t, "two-tier")
	events := watchEvents(t, w.bus)
	resources := w.count(t, `SELECT COUNT(*) FROM resources`)
	mutations := func() int {
		return w.count(t, `SELECT COUNT(*) FROM audit_log WHERE COALESCE(policy_decision, '') NOT LIKE 'deny:%'`)
	}
	audits := mutations()
	body := func(image string) map[string]any {
		return map[string]any{"parameters": map[string]any{"name": "shop", "workerImage": image},
			"project": w.proj, "applicationName": "tiers", "prefix": "t-", "environment": w.dev}
	}
	unchanged := func(when string) {
		t.Helper()
		if n := w.count(t, `SELECT COUNT(*) FROM resources`); n != resources {
			t.Errorf("%s: %d resources stored", when, n-resources)
		}
		if n := mutations(); n != audits {
			t.Errorf("%s: %d mutation audit rows", when, n-audits)
		}
		if e := events.take(); len(e) != 0 {
			t.Errorf("%s: events %+v", when, e)
		}
		w.nothingNamed(t, resource.KindApplication, "tiers")
		w.nothingNamed(t, resource.KindComponent, "t-api", "t-worker")
		w.nothingNamed(t, resource.KindDeployment, "t-api", "t-worker")
	}

	// Validation: the second Component's image isn't an image.
	raw, _ := w.use(t, "tok-owner", tid, "create", body("not an image"), http.StatusBadRequest)
	if !strings.Contains(string(raw), "image") {
		t.Errorf("the validation refusal doesn't name the image: %s", raw)
	}
	unchanged("validation")

	// Authorization: a Contributor in the Application may not make a new
	// Application in the Project.
	people["tok-appdev"] = identity.Principal{Subject: "sub-appdev", Name: "appdev"}
	t.Cleanup(func() { delete(people, "tok-appdev") })
	w.assignRole(t, "sub-appdev", policy.ContributorRoleID, resource.Scope{Kind: resource.KindApplication, ID: w.app})
	w.assignRole(t, "sub-appdev", policy.ReaderRoleID, resource.Scope{Kind: resource.KindProject, ID: w.proj})
	audits = mutations()
	resources = w.count(t, `SELECT COUNT(*) FROM resources`)
	events.take()
	w.use(t, "tok-appdev", tid, "create", body("nginx:1.27-alpine"), http.StatusForbidden)
	unchanged("authorization")

	// A failure while writing, on the second Component's insert.
	if _, err := w.db.Exec(`CREATE TRIGGER fail_worker BEFORE INSERT ON resources WHEN NEW.name = 't-worker'
		BEGIN SELECT RAISE(ABORT, 'injected'); END`); err != nil {
		t.Fatal(err)
	}
	w.use(t, "tok-owner", tid, "create", body("nginx:1.27-alpine"), http.StatusInternalServerError)
	if _, err := w.db.Exec(`DROP TRIGGER fail_worker`); err != nil {
		t.Fatal(err)
	}
	unchanged("a failed write")

	// The same request succeeds once nothing stands in its way.
	got := decodeCreated(t, mustUse(t, w, "tok-owner", tid, "create", body("nginx:1.27-alpine"), http.StatusCreated))
	if got.Application == nil || len(got.Components) != 2 || len(got.Deployments) != 2 {
		t.Errorf("created %+v", got)
	}
}

func mustUse(t *testing.T, w *world026, token, tid, verb string, body any, want int) []byte {
	t.Helper()
	raw, _ := w.use(t, token, tid, verb, body, want)
	return raw
}

// TestSpec027Criterion4_PreviewMatchesCreate: for a Project's own template
// (not a built-in), preview lists exactly what create makes; a request
// with several problems has every one named, by both.
func TestSpec027Criterion4_PreviewMatchesCreate(t *testing.T) {
	w := newWorld026(t)
	tid := w.twoTier(t, "two-tier")

	bad := map[string]any{"parameters": map[string]any{"apiPort": 70000, "workerImage": true, "colour": "red"}, "application": w.app, "prefix": "P-"}
	want := []string{"parameters.apiPort", "parameters.colour", "parameters.name", "parameters.workerImage", "prefix"}
	for _, verb := range []string{"preview", "create"} {
		raw, _ := w.use(t, "tok-devops", tid, verb, bad, http.StatusBadRequest)
		if got := slices.Sorted(slices.Values(problemFields(t, raw))); !slices.Equal(got, want) {
			t.Errorf("%s names %v, want %v", verb, got, want)
		}
	}

	body := map[string]any{"parameters": map[string]any{"name": "shop", "apiPort": 8080},
		"project": w.proj, "applicationName": "tiers", "prefix": "t-", "environment": w.dev}
	preview := mustUse(t, w, "tok-devops", tid, "preview", body, http.StatusOK)
	raw := mustUse(t, w, "tok-devops", tid, "create", body, http.StatusCreated)
	got := decodeCreated(t, raw)
	ids := map[string]string{got.Application.Metadata.ID: "new:Application/tiers"}
	for _, c := range got.Components {
		ids[c.Metadata.ID] = "new:Component/" + c.Metadata.Name
	}
	for _, d := range got.Deployments {
		ids[d.Metadata.ID] = "new:Deployment/" + d.Metadata.Name
	}
	if len(ids) != 5 {
		t.Fatalf("created %d resources, want 5", len(ids))
	}
	if p, c := normalized(t, preview, nil), normalized(t, raw, ids); !reflect.DeepEqual(p, c) {
		pj, _ := json.Marshal(p)
		cj, _ := json.Marshal(c)
		t.Errorf("preview differs from create:\npreview %s\ncreate  %s", pj, cj)
	}
}

// TestSpec027Criterion5_VersionsAreImmutable: a published version can't be
// changed or published again; a newer one leaves it usable; a create that
// names no version gets the newest.
func TestSpec027Criterion5_VersionsAreImmutable(t *testing.T) {
	w := newWorld026(t)
	tid := w.mkAs("tok-owner", "/v1/templates", templateDoc("versioned", w.proj))
	comp := func(mode string) string {
		return `{"name":"web","image":"nginx:1.27-alpine","env":{"MODE":"` + mode + `"}}`
	}
	w.mustPublish(t, tid, "1.0", "", comp("one"))
	versions := "/v1/templates/" + tid + "/versions"
	before := w.call(t, "tok-owner", http.MethodGet, versions+"/1.0", nil, http.StatusOK)

	// Changing it: no route, and its label stays taken.
	w.call(t, "tok-owner", http.MethodPut, versions+"/1.0", map[string]any{"metadata": map[string]any{"name": "1.0"}}, http.StatusNotFound)
	w.call(t, "tok-owner", http.MethodPatch, versions+"/1.0", map[string]any{}, http.StatusNotFound)
	if code, body := w.publish("tok-owner", tid, "1.0", "", comp("changed")); code != http.StatusConflict {
		t.Errorf("republishing 1.0: %d %s", code, body)
	}
	if after := w.call(t, "tok-owner", http.MethodGet, versions+"/1.0", nil, http.StatusOK); !bytes.Equal(before, after) {
		t.Errorf("1.0 changed:\nbefore %s\nafter  %s", before, after)
	}

	w.mustPublish(t, tid, "2.0", "", comp("two"))
	for i, c := range []struct {
		version, mode, want string
	}{{"", "two", "2.0"}, {"1.0", "one", "1.0"}, {"2.0", "two", "2.0"}} {
		body := map[string]any{"application": w.app, "prefix": fmt.Sprintf("v%d-", i)}
		if c.version != "" {
			body["version"] = c.version
		}
		got := decodeCreated(t, mustUse(t, w, "tok-devops", tid, "create", body, http.StatusCreated))
		comp := got.Components[0]
		if o := comp.Spec.CreatedFrom; o == nil || o.Version != c.want || comp.Spec.Env["MODE"] != c.mode {
			t.Errorf("version %q: createdFrom %+v, MODE %q; want %s's", c.version, o, comp.Spec.Env["MODE"], c.want)
		}
	}
}

// TestSpec027Criterion6_OnlySubstituted: hostile parameter values land as
// literal text in the field they fill, through the API; one that fills an
// image is validated as an image.
func TestSpec027Criterion6_OnlySubstituted(t *testing.T) {
	w := newWorld026(t)
	tid := w.twoTier(t, "two-tier")
	hostile := []string{
		"${workerImage}",
		"$${name}",
		`{"$param":"workerImage"}`,
		"a: b\nimage: evil\n",
		`{"image":"evil","ports":[{"name":"x","port":1}]}`,
		`", "image": "evil`,
		"<script>alert(1)</script>",
	}
	for i, h := range hostile {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			prefix := fmt.Sprintf("h%d-", i)
			got := decodeCreated(t, mustUse(t, w, "tok-devops", tid, "create",
				map[string]any{"application": w.app, "prefix": prefix, "parameters": map[string]any{"name": h}}, http.StatusCreated))
			if len(got.Components) != 2 {
				t.Fatalf("components %+v", got.Components)
			}
			api, worker := got.Components[0].Spec, got.Components[1].Spec
			if api.Env["OWNER"] != h || worker.Env["GREETING"] != "hello "+h {
				t.Errorf("not literal: OWNER %q, GREETING %q", api.Env["OWNER"], worker.Env["GREETING"])
			}
			if api.Image != "nginx:1.27-alpine" || worker.Image != "nginx:1.27-alpine" || len(api.Ports) != 1 || api.Ports[0].Port != 80 {
				t.Errorf("a value reached another field: api %+v, worker %+v", api, worker)
			}
			// Stored as answered.
			var stored resource.Component
			if err := json.Unmarshal(w.call(t, "tok-devops", http.MethodGet, "/v1/components/"+got.Components[1].Metadata.ID, nil, http.StatusOK), &stored); err != nil {
				t.Fatal(err)
			}
			if stored.Spec.Env["GREETING"] != "hello "+h || stored.Spec.Image != "nginx:1.27-alpine" {
				t.Errorf("stored worker %+v", stored.Spec)
			}
		})
	}
	// A hostile image is no image: refused, nothing made.
	for i, img := range []string{"nginx\nimage: evil", `{"image":"evil"}`, "nginx:1.27 --privileged"} {
		prefix := fmt.Sprintf("bad%d-", i)
		w.use(t, "tok-devops", tid, "create", map[string]any{"application": w.app, "prefix": prefix,
			"parameters": map[string]any{"name": "x", "workerImage": img}}, http.StatusBadRequest)
		w.nothingNamed(t, resource.KindComponent, prefix+"api", prefix+"worker")
	}
}

// TestSpec027Criterion7_NoEscalation: a Contributor scoped to another
// Project may read a built-in, but using it in this Project is 403,
// audited, and makes nothing; preview is refused the same way. With a
// role here, the same request succeeds.
func TestSpec027Criterion7_NoEscalation(t *testing.T) {
	people["tok-neighbour"] = identity.Principal{Subject: "sub-neighbour", Name: "neighbour"}
	t.Cleanup(func() { delete(people, "tok-neighbour") })
	w := newWorld026(t)
	w.assignRole(t, "sub-neighbour", policy.ContributorRoleID, resource.Scope{Kind: resource.KindProject, ID: w.other})
	w.call(t, "tok-neighbour", http.MethodGet, "/v1/templates/"+template.WebServerID, nil, http.StatusOK)

	into := map[string]any{"application": w.app, "prefix": "n-"}
	fresh := map[string]any{"project": w.proj, "applicationName": "theirs"}
	denied := w.templateDenials(t)
	for _, body := range []map[string]any{into, fresh} {
		raw := mustUse(t, w, "tok-neighbour", template.WebServerID, "preview", body, http.StatusForbidden)
		if !strings.Contains(string(raw), "serendip/") {
			t.Errorf("preview's refusal names no action: %s", raw)
		}
		mustUse(t, w, "tok-neighbour", template.WebServerID, "create", body, http.StatusForbidden)
	}
	if n := w.templateDenials(t); n != denied+2 {
		t.Errorf("%d audited refusals, want 2 (the creates, not the previews)", n-denied)
	}
	w.nothingNamed(t, resource.KindComponent, "n-web", "web-web")
	w.nothingNamed(t, resource.KindApplication, "theirs")

	// In their own Project it works, and with a role here too.
	mine := mustUse(t, w, "tok-neighbour", template.WebServerID, "create", map[string]any{"project": w.other, "applicationName": "mine"}, http.StatusCreated)
	if got := decodeCreated(t, mine); got.Application == nil || owner(got.Application.Metadata, resource.KindProject) != w.other {
		t.Errorf("created %+v", got)
	}
	w.assignRole(t, "sub-neighbour", policy.ContributorRoleID, resource.Scope{Kind: resource.KindProject, ID: w.proj})
	mustUse(t, w, "tok-neighbour", template.WebServerID, "create", into, http.StatusCreated)
}

// TestSpec027Criterion8_Scopes: a Project's template is invisible outside
// it; a "/" template needs write at "/"; built-ins can't be changed or
// deleted, and anyone signed in reads them.
func TestSpec027Criterion8_Scopes(t *testing.T) {
	people["tok-neighbour"] = identity.Principal{Subject: "sub-neighbour", Name: "neighbour"}
	t.Cleanup(func() { delete(people, "tok-neighbour") })
	w := newWorld026(t)
	w.assignRole(t, "sub-neighbour", policy.ContributorRoleID, resource.Scope{Kind: resource.KindProject, ID: w.other})
	tid := w.twoTier(t, "team")

	for _, token := range []string{"tok-nobody", "tok-neighbour"} {
		var items []listed
		if err := json.Unmarshal(w.call(t, token, http.MethodGet, "/v1/templates", nil, http.StatusOK), &items); err != nil {
			t.Fatal(err)
		}
		if names := listedNames(items); slices.Contains(names, "team") || len(names) != 3 {
			t.Errorf("%s lists %v, want only the built-ins", token, names)
		}
		w.call(t, token, http.MethodGet, "/v1/templates/"+tid, nil, http.StatusForbidden)
		w.call(t, token, http.MethodGet, "/v1/templates/"+tid+"/versions/1.0", nil, http.StatusForbidden)
		w.use(t, token, tid, "preview", map[string]any{"project": w.other, "applicationName": "x", "parameters": map[string]any{"name": "x"}}, http.StatusForbidden)
	}
	w.call(t, "tok-reader", http.MethodGet, "/v1/templates/"+tid, nil, http.StatusOK)

	// A "/" template: a Project's Contributor can't make or change one.
	w.call(t, "tok-devops", http.MethodPost, "/v1/templates", templateDoc("everyone", ""), http.StatusForbidden)
	root := w.mkAs("tok-owner", "/v1/templates", templateDoc("everyone", ""))
	if code, _ := w.publish("tok-devops", root, "1.0", "", `{"name":"web","image":"nginx:1.27-alpine"}`); code != http.StatusForbidden {
		t.Errorf("a Contributor published to a / template: %d", code)
	}
	doc := w.current("/v1/templates/"+root, "")
	doc["spec"].(map[string]any)["description"] = "edited"
	w.call(t, "tok-devops", http.MethodPut, "/v1/templates/"+root, doc, http.StatusForbidden)
	w.call(t, "tok-devops", http.MethodDelete, "/v1/templates/"+root, nil, http.StatusForbidden)
	w.call(t, "tok-owner", http.MethodPut, "/v1/templates/"+root, doc, http.StatusOK)

	// Built-ins.
	for _, id := range []string{template.WebServerID, template.ServiceFromSourceID, template.WebAndAPIID} {
		w.call(t, "tok-nobody", http.MethodGet, "/v1/templates/"+id, nil, http.StatusOK)
		w.call(t, "tok-nobody", http.MethodGet, "/v1/templates/"+id+"/versions/1.0", nil, http.StatusOK)
		w.call(t, "tok-owner", http.MethodPut, "/v1/templates/"+id, map[string]any{"metadata": map[string]any{"name": "x"}, "spec": map[string]any{}}, http.StatusBadRequest)
		w.call(t, "tok-owner", http.MethodDelete, "/v1/templates/"+id, nil, http.StatusBadRequest)
		w.call(t, "tok-owner", http.MethodDelete, "/v1/templates/"+id+"/versions/1.0", nil, http.StatusBadRequest)
		if code, _ := w.publish("tok-owner", id, "9.0", "", `{"name":"web","image":"nginx:1.27-alpine"}`); code != http.StatusBadRequest {
			t.Errorf("published to built-in %s: %d", id, code)
		}
	}
}

// TestSpec027Criterion9_ProvenanceAndAudit: the Application shows where it
// came from; the audit log has one record set for the request; no Secret
// value appears in the answer, the audit log, the events or the log.
func TestSpec027Criterion9_ProvenanceAndAudit(t *testing.T) {
	w := newWorld026(t)
	const value = "s3cr3t-value-027"
	w.assignRole(t, "sub-owner", policy.SecretsOfficerRoleID, resource.Scope{Kind: resource.KindSecret, ID: w.orgSecret})
	w.call(t, "tok-owner", http.MethodPost, "/v1/secrets/"+w.orgSecret+"/value", map[string]any{"data": map[string]any{"password": value}}, http.StatusOK)
	tid := w.secretTemplate(t)
	events := watchEvents(t, w.bus)
	logged := captureLog(t)

	raw, reqID := w.use(t, "tok-owner", tid, "create", map[string]any{"parameters": map[string]any{"dbSecret": w.orgSecret},
		"project": w.proj, "applicationName": "billing", "prefix": "b-"}, http.StatusCreated)
	got := decodeCreated(t, raw)

	var app resource.Application
	if err := json.Unmarshal(w.call(t, "tok-reader", http.MethodGet, "/v1/applications/"+got.Application.Metadata.ID, nil, http.StatusOK), &app); err != nil {
		t.Fatal(err)
	}
	if o := app.Spec.CreatedFrom; o == nil || o.Template != tid || o.TemplateName != "billing" || o.Version != "1.0" || o.VersionID == "" || o.Parameters["dbSecret"] != w.orgSecret {
		t.Errorf("createdFrom = %+v", o)
	}

	// One row per resource, every one with the request's ID.
	if n := w.count(t, `SELECT COUNT(*) FROM audit_log WHERE request_id = ?`, reqID); n != 3 {
		t.Errorf("%d audit rows for the request, want 3", n)
	}
	ids := []string{got.Application.Metadata.ID, got.Components[0].Metadata.ID, got.Components[1].Metadata.ID}
	for _, id := range ids {
		if n := w.count(t, `SELECT COUNT(*) FROM audit_log WHERE resource_id = ? AND request_id = ?`, id, reqID); n != 1 {
			t.Errorf("resource %s: %d rows with the request's ID", id, n)
		}
	}
	if n := w.count(t, `SELECT COUNT(*) FROM audit_log WHERE request_id = ? AND kind = 'Application' AND after LIKE ?`, reqID, `%"dbSecret":"`+w.orgSecret+`"%`); n != 1 {
		t.Error("the Application's row doesn't hold the parameters")
	}

	// Events: one per resource, after the commit.
	var kinds []resource.Kind
	for _, e := range events.take() {
		if e.Type == event.EventCreated && slices.Contains(ids, e.ID) {
			kinds = append(kinds, e.Kind)
		}
		if strings.Contains(fmt.Sprintf("%+v", e), value) {
			t.Errorf("an event carries the value: %+v", e)
		}
	}
	if !slices.Equal(kinds, []resource.Kind{resource.KindApplication, resource.KindComponent, resource.KindComponent}) {
		t.Errorf("created events %v", kinds)
	}

	// The value appears nowhere.
	var audit string
	if err := w.db.QueryRow(`SELECT COALESCE(group_concat(COALESCE(before,'') || COALESCE(after,'') || COALESCE(policy_decision,''), ''), '') FROM audit_log`).Scan(&audit); err != nil {
		t.Fatal(err)
	}
	for where, text := range map[string]string{"the answer": string(raw), "the audit log": audit, "the log": logged.String()} {
		if strings.Contains(text, value) {
			t.Errorf("%s holds the Secret's value", where)
		}
	}
}

// TestSpec027Criterion10_Deletes: deleting a template leaves an Approval
// and nothing made from it changes; the Application still names it.
func TestSpec027Criterion10_Deletes(t *testing.T) {
	w := newWorld026(t)
	tid := w.twoTier(t, "short-lived")
	got := decodeCreated(t, mustUse(t, w, "tok-devops", tid, "create",
		map[string]any{"project": w.proj, "applicationName": "kept", "prefix": "k-", "parameters": map[string]any{"name": "x"}}, http.StatusCreated))
	path := "/v1/applications/" + got.Application.Metadata.ID
	before := w.call(t, "tok-owner", http.MethodGet, path, nil, http.StatusOK)

	del := w.do("tok-owner", http.MethodDelete, "/v1/templates/"+tid+"?cascade=true", nil)
	if del.Code != http.StatusNoContent || del.Header().Get("Serendip-Approval-Id") == "" {
		t.Fatalf("delete: %d %s", del.Code, del.Body)
	}
	var a resource.Approval
	if err := json.Unmarshal(w.call(t, "tok-owner", http.MethodGet, "/v1/approvals/"+del.Header().Get("Serendip-Approval-Id"), nil, http.StatusOK), &a); err != nil {
		t.Fatal(err)
	}
	if a.Spec.Action.Target != (resource.Scope{Kind: resource.KindTemplate, ID: tid}) {
		t.Errorf("approval target %+v", a.Spec.Action.Target)
	}
	for _, ref := range a.Status.BlastRadius {
		if ref.Kind != resource.KindTemplate && ref.Kind != resource.KindTemplateVersion {
			t.Errorf("the blast radius reaches %s %s", ref.Kind, ref.ID)
		}
	}
	w.call(t, "tok-owner", http.MethodGet, "/v1/templates/"+tid, nil, http.StatusNotFound)

	if after := w.call(t, "tok-owner", http.MethodGet, path, nil, http.StatusOK); !bytes.Equal(before, after) {
		t.Errorf("the Application changed:\nbefore %s\nafter  %s", before, after)
	}
	var app resource.Application
	if err := json.Unmarshal(before, &app); err != nil {
		t.Fatal(err)
	}
	if o := app.Spec.CreatedFrom; o == nil || o.Template != tid || o.TemplateName != "short-lived" || o.Version != "1.0" {
		t.Errorf("provenance after the delete: %+v", o)
	}
	for _, c := range got.Components {
		w.call(t, "tok-owner", http.MethodGet, "/v1/components/"+c.Metadata.ID, nil, http.StatusOK)
	}
}

// TestSpec027Criterion11_OrdinaryAfterwards: a templated Component is
// edited, deployed, promoted and deleted through the ordinary routes.
func TestSpec027Criterion11_OrdinaryAfterwards(t *testing.T) {
	w := newWorld026(t)
	got := decodeCreated(t, mustUse(t, w, "tok-devops", template.WebServerID, "create",
		map[string]any{"application": w.app, "prefix": "o-", "environment": w.dev}, http.StatusCreated))
	comp, dev := got.Components[0], got.Deployments[0]

	// Edit.
	var stored resource.Component
	if err := json.Unmarshal(w.call(t, "tok-devops", http.MethodGet, "/v1/components/"+comp.Metadata.ID, nil, http.StatusOK), &stored); err != nil {
		t.Fatal(err)
	}
	stored.Spec.Image = "nginx:1.28-alpine"
	stored.Spec.Env = map[string]string{"MODE": "edited"}
	edited, _ := w.putComponent(t, "tok-devops", stored, http.StatusOK)
	if edited.Spec.Image != "nginx:1.28-alpine" || edited.Spec.CreatedFrom == nil {
		t.Errorf("edited %+v", edited.Spec)
	}

	// Deploy (a release in dev), then promote to staging.
	w.running(t, dev.Metadata.ID, "o-web-r1")
	staging := decodeDeployment(t, w.call(t, "tok-devops", http.MethodPost, "/v1/deployments/"+dev.Metadata.ID+"/promote", map[string]any{"to": w.staging}, http.StatusCreated))
	if staging.Spec.Component != comp.Metadata.ID || staging.Spec.Release != "o-web-r1" {
		t.Errorf("staging %+v", staging.Spec)
	}

	// Delete, each with its Approval.
	for _, p := range []string{"/v1/deployments/" + staging.Metadata.ID, "/v1/deployments/" + dev.Metadata.ID, "/v1/components/" + comp.Metadata.ID} {
		del := w.do("tok-devops", http.MethodDelete, p, nil)
		if del.Code != http.StatusNoContent || del.Header().Get("Serendip-Approval-Id") == "" {
			t.Errorf("delete %s: %d %s", p, del.Code, del.Body)
		}
		w.call(t, "tok-owner", http.MethodGet, p, nil, http.StatusNotFound)
	}
}

// TestSpec027Criterion13_Validation: each malformed version is refused
// with 400 or 422, naming the field, and isn't published.
func TestSpec027Criterion13_Validation(t *testing.T) {
	w := newWorld026(t)
	tid := w.mkAs("tok-owner", "/v1/templates", templateDoc("strict", w.proj))
	web := `{"name":"web","image":"nginx:1.27-alpine"}`

	many := func(n int, f func(i int) string) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = f(i)
		}
		return out
	}
	var props []string
	var env []string
	for i := range resource.MaxTemplateParameters + 1 {
		props = append(props, fmt.Sprintf(`"p%d":{"type":"string","default":"x"}`, i))
		env = append(env, fmt.Sprintf(`"P%d":"${p%d}"`, i, i))
	}
	tooManyParams := `{"type":"object","properties":{` + strings.Join(props, ",") + `}}`
	usesThemAll := `{"name":"web","image":"nginx:1.27-alpine","env":{` + strings.Join(env, ",") + `}}`

	for _, c := range []struct {
		name, params string
		comps        []string
		field        string
	}{
		{"unknown parameter reference", "", []string{`{"name":"web","image":{"$param":"nope"}}`}, "body.components[web].image"},
		{"unknown parameter in a string", "", []string{`{"name":"web","image":"nginx:${tag}"}`}, "body.components[web].image"},
		{"unused parameter", `{"type":"object","properties":{"extra":{"type":"string"}}}`, []string{web}, "parameters.extra"},
		{"duplicate parameter", `{"type":"object","properties":{"tag":{"type":"string"},"tag":{"type":"string"}}}`, []string{`{"name":"web","image":"nginx:${tag}"}`}, "parameters.properties.tag"},
		{"default outside its constraint", `{"type":"object","properties":{"port":{"type":"integer","minimum":1024,"default":80}}}`,
			[]string{`{"name":"web","image":"nginx:1.27-alpine","ports":[{"name":"http","port":{"$param":"port"}}]}`}, "parameters.port.default"},
		{"dependency outside the template", "", []string{`{"name":"web","image":"nginx:1.27-alpine","dependencies":[{"component":"db","port":"pg","env":"DB"}]}`},
			"body.components[web].dependencies[0].component"},
		{"duplicate Component", "", []string{web, web}, "body.components[1].name"},
		{"too many Components", "", many(resource.MaxTemplateComponents+1, func(i int) string {
			return fmt.Sprintf(`{"name":"c%d","image":"nginx:1.27-alpine"}`, i)
		}), "body.components"},
		{"too many parameters", tooManyParams, []string{usesThemAll}, "parameters.properties"},
	} {
		t.Run(c.name, func(t *testing.T) {
			code, body := w.publish("tok-owner", tid, "1.0", c.params, c.comps...)
			if code != http.StatusBadRequest && code != http.StatusUnprocessableEntity {
				t.Fatalf("%d %s, want 400 or 422", code, body)
			}
			if fields := problemFields(t, body); !slices.Contains(fields, c.field) {
				t.Errorf("errors name %v, want %s (%s)", fields, c.field, body)
			}
		})
	}
	var vs []listed
	if err := json.Unmarshal(w.call(t, "tok-owner", http.MethodGet, "/v1/templates/"+tid+"/versions", nil, http.StatusOK), &vs); err != nil {
		t.Fatal(err)
	}
	if len(vs) != 0 {
		t.Errorf("refused versions were published: %v", listedNames(vs))
	}
	// The same label publishes once the version is valid.
	w.mustPublish(t, tid, "1.0", "", web)
}
