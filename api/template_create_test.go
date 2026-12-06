package api_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/provider"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/template"
)

// Spec 027 T007: using a template, preview and create (plan decision 4).

type created027 struct {
	Application *resource.Application `json:"application"`
	Components  []resource.Component  `json:"components"`
	Deployments []resource.Deployment `json:"deployments"`
}

func usePath(templateID, verb string) string { return "/v1/templates/" + templateID + "/" + verb }

// use calls preview or create as token, wanting want, and returns the
// body and the request's ID.
func (w *world026) use(t *testing.T, token, templateID, verb string, body any, want int) ([]byte, string) {
	t.Helper()
	got := w.do(token, http.MethodPost, usePath(templateID, verb), body)
	if got.Code != want {
		t.Fatalf("%s %s %s: %d, want %d (%s)", people[token].Name, verb, templateID, got.Code, want, strings.TrimSpace(got.Body.String()))
	}
	return got.Body.Bytes(), got.Header().Get("X-Request-Id")
}

func (w *world026) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := w.db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// named counts stored resources of kind called name.
func (w *world026) named(t *testing.T, kind resource.Kind, name string) int {
	t.Helper()
	return w.count(t, `SELECT COUNT(*) FROM resources WHERE kind = ? AND name = ?`, string(kind), name)
}

// templateDenials counts audited refusals of a template's create.
func (w *world026) templateDenials(t *testing.T) int {
	t.Helper()
	return w.count(t, `SELECT COUNT(*) FROM audit_log WHERE kind = 'Template' AND policy_decision LIKE 'deny:%'`)
}

// secretTemplate is a Project template whose second Component names a
// Secret parameter, so its check is the batch's last.
func (w *world026) secretTemplate(t *testing.T) string {
	t.Helper()
	tid := w.mkAs("key-ci", "/v1/templates", templateDoc("billing", w.proj))
	w.call(t, "key-ci", http.MethodPost, "/v1/templates/"+tid+"/versions", map[string]any{
		"metadata": map[string]any{"name": "1.0"},
		"spec": map[string]any{
			"parameters": json.RawMessage(`{"type":"object","required":["dbSecret"],"properties":{"dbSecret":{"type":"string","x-serendip-ref":"Secret"}}}`),
			"body": map[string]any{"components": []json.RawMessage{
				json.RawMessage(`{"name":"api","image":"nginx:1.27-alpine","ports":[{"name":"http","port":80}]}`),
				json.RawMessage(`{"name":"worker","image":"nginx:1.27-alpine","dependencies":[{"component":"api","port":"http","env":"API_URL"}],
					"secretEnv":[{"env":"DB_PASSWORD","secret":{"$param":"dbSecret"},"key":"password"}]}`),
			}},
		},
	}, http.StatusCreated)
	return tid
}

// normalized decodes a preview or create answer, replaces each ID in ids
// by its "new:<Kind>/<name>" stand-in, and drops what's set at write time.
func normalized(t *testing.T, body []byte, ids map[string]string) any {
	t.Helper()
	var tree any
	if err := json.Unmarshal(body, &tree); err != nil {
		t.Fatal(err)
	}
	var walk func(any) any
	walk = func(x any) any {
		switch v := x.(type) {
		case map[string]any:
			for _, k := range []string{"createdAt", "updatedAt", "resourceVersion", "at"} {
				delete(v, k)
			}
			for k, e := range v {
				v[k] = walk(e)
			}
		case []any:
			for i, e := range v {
				v[i] = walk(e)
			}
		case string:
			if n, ok := ids[v]; ok {
				return n
			}
		}
		return x
	}
	return walk(tree)
}

// TestTemplateCreate_PreviewMatchesCreate: criteria 2, 4 and 9. The
// two-Component starter, into a new Application, deployed to dev.
func TestTemplateCreate_PreviewMatchesCreate(t *testing.T) {
	w := newWorld026(t)
	body := map[string]any{"parameters": map[string]any{"apiPort": 8080}, "project": w.proj,
		"applicationName": "storefront", "prefix": "sf-", "environment": w.dev}

	preview, _ := w.use(t, "tok-devops", template.WebAndAPIID, "preview", body, http.StatusOK)
	if n := w.named(t, resource.KindApplication, "storefront"); n != 0 {
		t.Fatalf("preview stored %d Applications", n)
	}
	raw, reqID := w.use(t, "tok-devops", template.WebAndAPIID, "create", body, http.StatusCreated)
	var got created027
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}

	app := got.Application
	if app == nil || app.Metadata.Name != "storefront" || owner(app.Metadata, resource.KindProject) != w.proj {
		t.Fatalf("application = %+v", app)
	}
	o := app.Spec.CreatedFrom
	if o == nil || o.Template != template.WebAndAPIID || o.TemplateName != "web-and-api" || o.Version != "1.0" ||
		o.VersionID == "" || !strings.Contains(o.By, "devops") || o.At.IsZero() {
		t.Fatalf("createdFrom = %+v", o)
	}
	if o.Parameters["apiPort"] != float64(8080) || o.Parameters["webImage"] != "nginx:1.27-alpine" {
		t.Errorf("parameters = %v, want the values used, defaults included", o.Parameters)
	}
	if len(got.Components) != 2 || got.Components[0].Metadata.Name != "sf-api" || got.Components[1].Metadata.Name != "sf-web" {
		t.Fatalf("components = %+v", got.Components)
	}
	api, web := got.Components[0], got.Components[1]
	if d := web.Spec.Dependencies; len(d) != 1 || d[0].Component != api.Metadata.ID || d[0].Env != "API_URL" {
		t.Errorf("web's dependencies = %+v, want api's ID", d)
	}
	for _, c := range got.Components {
		if owner(c.Metadata, resource.KindApplication) != app.Metadata.ID || c.Spec.CreatedFrom == nil || c.Spec.CreatedFrom.Parameters != nil {
			t.Errorf("component %s: owners %v, createdFrom %+v", c.Metadata.Name, c.Metadata.OwnerRefs, c.Spec.CreatedFrom)
		}
	}
	if len(got.Deployments) != 2 {
		t.Fatalf("deployments = %+v", got.Deployments)
	}
	for i, d := range got.Deployments {
		if d.Spec.Component != got.Components[i].Metadata.ID || owner(d.Metadata, resource.KindEnvironment) != w.dev || d.Spec.Release != "" {
			t.Errorf("deployments[%d] = %+v", i, d)
		}
		// Spec 030 T013: each opens one delivery record, via the template.
		if n := w.count(t, `SELECT COUNT(*) FROM delivery WHERE deployment_id = ? AND via = 'template'
			AND application_id = ? AND project_id = ? AND environment_id = ? AND deployment_version = 1`,
			d.Metadata.ID, app.Metadata.ID, w.proj, w.dev); n != 1 {
			t.Errorf("deployments[%d] has %d delivery records via the template, want 1", i, n)
		}
	}
	// What's stored is what was answered, with web's depends-on edge.
	var storedApp resource.Application
	if err := json.Unmarshal(w.call(t, "tok-devops", http.MethodGet, "/v1/applications/"+app.Metadata.ID, nil, http.StatusOK), &storedApp); err != nil {
		t.Fatal(err)
	}
	if a, b := mustJSON(t, storedApp.Spec), mustJSON(t, app.Spec); a != b {
		t.Errorf("stored Application spec %s, answered %s", a, b)
	}
	if n := w.count(t, `SELECT COUNT(*) FROM edges WHERE from_id = ? AND to_id = ?`, web.Metadata.ID, api.Metadata.ID); n != 1 {
		t.Errorf("%d edges from web to api, want its depends-on", n)
	}

	// The preview is what was made, with the IDs shown by name.
	ids := map[string]string{app.Metadata.ID: "new:Application/storefront"}
	for _, c := range got.Components {
		ids[c.Metadata.ID] = "new:Component/" + c.Metadata.Name
	}
	for _, d := range got.Deployments {
		ids[d.Metadata.ID] = "new:Deployment/" + d.Metadata.Name
	}
	if p, c := normalized(t, preview, nil), normalized(t, raw, ids); !reflect.DeepEqual(p, c) {
		pj, _ := json.Marshal(p)
		cj, _ := json.Marshal(c)
		t.Errorf("preview differs from create:\npreview %s\ncreate  %s", pj, cj)
	}

	// One record set: a row per resource, all with the request's ID, the
	// parameters in the Application's.
	if n := w.count(t, `SELECT COUNT(*) FROM audit_log WHERE request_id = ?`, reqID); n != 5 {
		t.Errorf("%d audit rows for the request, want 5", n)
	}
	if n := w.count(t, `SELECT COUNT(*) FROM audit_log WHERE request_id = ? AND kind = 'Application' AND after LIKE '%"apiPort":8080%'`, reqID); n != 1 {
		t.Errorf("the Application's audit row doesn't hold the parameters")
	}
	if n := w.count(t, `SELECT COUNT(*) FROM audit_log WHERE request_id = ? AND kind = 'Component' AND policy_decision LIKE '%serendip/components/write%'`, reqID); n != 2 {
		t.Errorf("%d Component rows name their write decision, want 2", n)
	}
}

func problemFields(t *testing.T, body []byte) []string {
	t.Helper()
	var p api.Problem
	if err := json.Unmarshal(body, &p); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range p.Errors {
		out = append(out, e.Field)
	}
	return out
}

// TestTemplateCreate_ReportsEveryProblem: criterion 4, every problem at
// once, the same from preview and create, and nothing made.
func TestTemplateCreate_ReportsEveryProblem(t *testing.T) {
	w := newWorld026(t)
	body := map[string]any{"parameters": map[string]any{"apiPort": "eighty", "webImage": 5, "prot": 1}, "prefix": "Bad_"}
	want := []string{"application", "parameters.apiPort", "parameters.prot", "parameters.webImage", "prefix"}
	resources := w.count(t, `SELECT COUNT(*) FROM resources`)
	for _, verb := range []string{"preview", "create"} {
		raw, _ := w.use(t, "tok-devops", template.WebAndAPIID, verb, body, http.StatusBadRequest)
		if got := slices.Sorted(slices.Values(problemFields(t, raw))); !slices.Equal(got, want) {
			t.Errorf("%s: errors for %v, want exactly %v", verb, got, want)
		}
	}
	if n := w.count(t, `SELECT COUNT(*) FROM resources`); n != resources {
		t.Errorf("a refused create stored %d resources", n-resources)
	}
	// A version that doesn't exist, and a body field that doesn't.
	w.use(t, "tok-devops", template.WebAndAPIID, "preview", map[string]any{"version": "9.9", "application": w.app}, http.StatusNotFound)
	w.use(t, "tok-devops", template.WebAndAPIID, "preview", map[string]any{"aplication": w.app}, http.StatusBadRequest)
	// The Application and the Project must agree.
	webs := w.named(t, resource.KindComponent, "web")
	w.use(t, "tok-owner", template.WebServerID, "create", map[string]any{"application": w.app, "project": w.other}, http.StatusBadRequest)
	if n := w.named(t, resource.KindComponent, "web"); n != webs {
		t.Errorf("a refused create made %d Components", n-webs)
	}
}

// TestTemplateCreate_AllOrNothing: criterion 3. A refusal on the last
// Component, and a store failure while writing, each leave nothing.
func TestTemplateCreate_AllOrNothing(t *testing.T) {
	w := newWorld026(t)
	tid := w.secretTemplate(t)
	body := map[string]any{"parameters": map[string]any{"dbSecret": w.orgSecret}, "project": w.proj, "applicationName": "billing", "prefix": "b-"}

	before := w.templateDenials(t)
	raw, _ := w.use(t, "tok-devops", tid, "preview", body, http.StatusForbidden)
	if !strings.Contains(string(raw), "serendip/secrets/value/read") {
		t.Errorf("preview's refusal doesn't name the value read: %s", raw)
	}
	if n := w.templateDenials(t); n != before {
		t.Errorf("a preview's refusal was audited (%d rows)", n-before)
	}
	w.use(t, "tok-devops", tid, "create", body, http.StatusForbidden)
	if n := w.templateDenials(t); n != before+1 {
		t.Errorf("%d audited refusals of the create, want 1", n-before)
	}
	for _, n := range []struct {
		kind resource.Kind
		name string
	}{{resource.KindApplication, "billing"}, {resource.KindComponent, "b-api"}, {resource.KindComponent, "b-worker"}} {
		if got := w.named(t, n.kind, n.name); got != 0 {
			t.Errorf("a refused create left %s %s", n.kind, n.name)
		}
	}

	// A failure inside the transaction, on the last insert.
	if _, err := w.db.Exec(`CREATE TRIGGER fail_deployments BEFORE INSERT ON resources WHEN NEW.kind = 'Deployment'
		BEGIN SELECT RAISE(ABORT, 'injected'); END`); err != nil {
		t.Fatal(err)
	}
	dropped := false
	drop := func() {
		if !dropped {
			dropped = true
			if _, err := w.db.Exec(`DROP TRIGGER fail_deployments`); err != nil {
				t.Error(err)
			}
		}
	}
	t.Cleanup(drop)
	broken := map[string]any{"project": w.proj, "applicationName": "broken", "prefix": "broken-", "environment": w.dev}
	raw, reqID := w.use(t, "tok-owner", template.WebServerID, "create", broken, http.StatusInternalServerError)
	drop()
	if strings.Contains(string(raw), "injected") {
		t.Errorf("a 500 carries the store's error: %s", raw)
	}
	if w.named(t, resource.KindApplication, "broken")+w.named(t, resource.KindComponent, "broken-web") != 0 {
		t.Error("a failed write left resources behind")
	}
	if n := w.count(t, `SELECT COUNT(*) FROM audit_log WHERE request_id = ?`, reqID); n != 0 {
		t.Errorf("a failed write left %d audit rows", n)
	}
	if n := w.count(t, `SELECT COUNT(*) FROM edges e LEFT JOIN resources r ON r.id = e.from_id WHERE r.id IS NULL`); n != 0 {
		t.Errorf("a failed write left %d edges", n)
	}
	if n := w.count(t, `SELECT COUNT(*) FROM delivery`); n != 0 {
		t.Errorf("a failed write left %d delivery records", n)
	}
	// The same request succeeds afterwards.
	w.use(t, "tok-owner", template.WebServerID, "create", broken, http.StatusCreated)
}

// TestTemplateCreate_NoEscalation: criterion 7. Reading the template is
// not enough: each missing permission is a 403, audited, that makes
// nothing; with the roles, the same request succeeds.
func TestTemplateCreate_NoEscalation(t *testing.T) {
	people["tok-builder"] = identity.Principal{Subject: "sub-builder", Name: "builder"}
	t.Cleanup(func() { delete(people, "tok-builder") })
	w := newWorld026(t)
	tid := w.secretTemplate(t)
	w.assignRole(t, "sub-builder", policy.ReaderRoleID, resource.Scope{Kind: resource.KindProject, ID: w.proj})

	denied := w.templateDenials(t)
	refused := func(templateID string, body map[string]any, action string) {
		t.Helper()
		raw, _ := w.use(t, "tok-builder", templateID, "create", body, http.StatusForbidden)
		if !strings.Contains(string(raw), action) {
			t.Errorf("refusal doesn't name %s: %s", action, raw)
		}
		denied++
		if n := w.templateDenials(t); n != denied {
			t.Errorf("%d audited refusals, want %d", n, denied)
		}
	}
	comps := w.count(t, `SELECT COUNT(*) FROM resources WHERE kind = 'Component'`)

	// No Application write in the Project.
	refused(template.WebServerID, map[string]any{"project": w.proj, "applicationName": "mine"}, "serendip/applications/write at Project/"+w.proj)
	// Component write in the Application, but no deploying to dev.
	w.assignRole(t, "sub-builder", policy.ContributorRoleID, resource.Scope{Kind: resource.KindApplication, ID: w.app})
	refused(template.WebServerID, map[string]any{"application": w.app, "prefix": "x-", "environment": w.dev}, "serendip/deployments/write at Environment/"+w.dev)
	deploy := map[string]any{"parameters": map[string]any{"dbSecret": w.orgSecret}, "application": w.app, "prefix": "x-", "environment": w.dev}
	// May deploy, but not read the Secret's value.
	w.assignRole(t, "sub-builder", policy.ContributorRoleID, resource.Scope{Kind: resource.KindEnvironment, ID: w.dev})
	refused(tid, deploy, "serendip/secrets/value/read at Secret/"+w.orgSecret)
	if n := w.count(t, `SELECT COUNT(*) FROM resources WHERE kind = 'Component'`); n != comps {
		t.Errorf("refusals made %d Components", n-comps)
	}

	w.assignRole(t, "sub-builder", policy.SecretsUserRoleID, resource.Scope{Kind: resource.KindSecret, ID: w.orgSecret})
	raw, _ := w.use(t, "tok-builder", tid, "create", deploy, http.StatusCreated)
	var got created027
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Application != nil || len(got.Components) != 2 || len(got.Deployments) != 2 {
		t.Fatalf("created %+v", got)
	}
	// No Secret value anywhere: the answer holds only its ID.
	if !strings.Contains(string(raw), w.orgSecret) || strings.Contains(string(raw), "password\":\"") {
		t.Errorf("answer: %s", raw)
	}
}

// TestTemplateCreate_NeedsItsPackage: criterion 1's other half. Without
// the builds package, preview and create say so and make nothing.
func TestTemplateCreate_NeedsItsPackage(t *testing.T) {
	w := newWorld026(t)
	body := map[string]any{"parameters": map[string]any{"repository": "https://github.com/example/app.git"},
		"project": w.proj, "applicationName": "built"}
	for _, verb := range []string{"preview", "create"} {
		raw, _ := w.use(t, "tok-owner", template.ServiceFromSourceID, verb, body, http.StatusConflict)
		if !strings.Contains(string(raw), "builds package") {
			t.Errorf("%s: %s, want the package named", verb, raw)
		}
	}
	if n := w.named(t, resource.KindApplication, "built"); n != 0 {
		t.Errorf("%d Applications made without the package", n)
	}
	// Whether it's ready isn't told to a caller who may write nowhere.
	w.use(t, "tok-nobody", template.ServiceFromSourceID, "preview", body, http.StatusForbidden)
	// A package the server doesn't know.
	tid := w.mkAs("key-ci", "/v1/templates", templateDoc("needs-db", w.proj))
	w.call(t, "key-ci", http.MethodPost, "/v1/templates/"+tid+"/versions", map[string]any{
		"metadata": map[string]any{"name": "1.0"},
		"spec": map[string]any{"parameters": json.RawMessage(`{"type":"object","properties":{}}`),
			"body": map[string]any{"requires": []string{"databases"}, "components": []json.RawMessage{json.RawMessage(`{"name":"web","image":"nginx:1.27-alpine"}`)}}},
	}, http.StatusCreated)
	raw, _ := w.use(t, "tok-owner", tid, "create", map[string]any{"application": w.app, "prefix": "db-"}, http.StatusConflict)
	if !strings.Contains(string(raw), "databases package") {
		t.Errorf("unknown package: %s", raw)
	}
	// Once the package is ready, the same request creates.
	w.registry.SetReadiness("build", provider.Readiness{Ready: true, Reason: reconcile.ReasonInstalled})
	w.use(t, "tok-owner", template.ServiceFromSourceID, "create", body, http.StatusCreated)
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestTemplateCreate_Refusals: the request's other problems, each named,
// a permission decided before what it names is looked up.
func TestTemplateCreate_Refusals(t *testing.T) {
	w := newWorld026(t)
	empty := w.mkAs("key-ci", "/v1/templates", templateDoc("empty", w.proj))
	missing := "01a222a7-0000-7000-8000-00000000dead"
	for _, c := range []struct {
		name, token, template string
		body                  map[string]any
		want                  int
		says                  string
	}{
		{"no such template", "tok-owner", missing, map[string]any{"application": w.app}, http.StatusNotFound, ""},
		{"no versions yet", "tok-owner", empty, map[string]any{"application": w.app}, http.StatusNotFound, "no versions yet"},
		{"no read on the template", "tok-nobody", empty, map[string]any{"application": w.app}, http.StatusForbidden, "serendip/templates/versions/read"},
		{"both Applications", "tok-owner", template.WebServerID, map[string]any{"application": w.app, "applicationName": "x", "project": w.proj}, http.StatusBadRequest, "not both"},
		{"new without a Project", "tok-owner", template.WebServerID, map[string]any{"applicationName": "x"}, http.StatusBadRequest, "project"},
		{"missing Application", "tok-owner", template.WebServerID, map[string]any{"application": missing}, http.StatusBadRequest, "not found"},
		{"missing Project, may write", "tok-owner", template.WebServerID, map[string]any{"applicationName": "x", "project": missing}, http.StatusBadRequest, "not found"},
		{"missing Project, decided first", "tok-devops", template.WebServerID, map[string]any{"applicationName": "x", "project": missing}, http.StatusForbidden, "serendip/applications/write"},
		{"missing Environment", "tok-owner", template.WebServerID, map[string]any{"application": w.app, "prefix": "e-", "environment": missing}, http.StatusBadRequest, "not found"},
		{"another Project's Environment", "tok-owner", template.WebServerID, map[string]any{"application": w.app, "prefix": "e-", "environment": w.elsewhere}, http.StatusBadRequest, "same Project"},
	} {
		t.Run(c.name, func(t *testing.T) {
			raw, _ := w.use(t, c.token, c.template, "create", c.body, c.want)
			if !strings.Contains(string(raw), c.says) {
				t.Errorf("answer %s doesn't say %q", raw, c.says)
			}
		})
	}
	if n := w.named(t, resource.KindComponent, "e-web"); n != 0 {
		t.Errorf("refusals made %d Components", n)
	}
	// No body at all (the CLI and MCP send none without fields): the
	// request's own problems, as for an empty object.
	for _, verb := range []string{"preview", "create"} {
		raw, _ := w.use(t, "tok-owner", template.WebServerID, verb, nil, http.StatusBadRequest)
		if !strings.Contains(string(raw), `"errors"`) || !strings.Contains(string(raw), `"field":"application"`) {
			t.Errorf("%s with no body: %s", verb, raw)
		}
	}
}

// TestTemplateCreate_IntoExistingApplication: the Components join the
// Application, each recording the parameters, and no Application is made.
func TestTemplateCreate_IntoExistingApplication(t *testing.T) {
	w := newWorld026(t)
	raw, reqID := w.use(t, "tok-devops", template.WebServerID, "create",
		map[string]any{"application": w.app, "prefix": "extra-", "parameters": map[string]any{"port": 8080}}, http.StatusCreated)
	var got created027
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Application != nil || len(got.Components) != 1 || len(got.Deployments) != 0 {
		t.Fatalf("created %+v", got)
	}
	c := got.Components[0]
	if c.Metadata.Name != "extra-web" || owner(c.Metadata, resource.KindApplication) != w.app || c.Spec.Image != "nginx:1.27-alpine" || c.Spec.Ports[0].Port != 8080 {
		t.Errorf("component = %+v", c)
	}
	if o := c.Spec.CreatedFrom; o == nil || o.TemplateName != "web-server" || o.Parameters["port"] != float64(8080) {
		t.Errorf("createdFrom = %+v, want the parameters on the Component", o)
	}
	if n := w.count(t, `SELECT COUNT(*) FROM audit_log WHERE request_id = ?`, reqID); n != 1 {
		t.Errorf("%d audit rows, want 1", n)
	}
	// It's an ordinary Component afterwards: its createdFrom stays.
	var stored resource.Component
	if err := json.Unmarshal(w.call(t, "tok-devops", http.MethodGet, "/v1/components/"+c.Metadata.ID, nil, http.StatusOK), &stored); err != nil {
		t.Fatal(err)
	}
	stored.Spec.CreatedFrom = nil
	stored.Spec.Env = map[string]string{"MODE": "edited"}
	updated, _ := w.putComponent(t, "tok-devops", stored, http.StatusOK)
	if updated.Spec.CreatedFrom == nil {
		t.Error("an edit dropped createdFrom")
	}
}

// owner is m's owner of kind, or "".
func owner(m resource.Metadata, kind resource.Kind) string {
	for _, o := range m.OwnerRefs {
		if o.Kind == kind {
			return o.ID
		}
	}
	return ""
}

// Spec 030 T013: a template's Deployments in an existing Application open
// records under it and its Project; a record that can't be written undoes
// the whole batch.
func TestTemplateCreate_DeliveryRecords(t *testing.T) {
	w := newWorld026(t)
	body := map[string]any{"application": w.app, "prefix": "rec-", "environment": w.dev}
	raw, _ := w.use(t, "tok-owner", template.WebServerID, "create", body, http.StatusCreated)
	var got created027
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Deployments) != 1 {
		t.Fatalf("deployments = %+v", got.Deployments)
	}
	if n := w.count(t, `SELECT COUNT(*) FROM delivery WHERE deployment_id = ? AND via = 'template' AND application_id = ? AND project_id = ?`,
		got.Deployments[0].Metadata.ID, w.app, w.proj); n != 1 {
		t.Errorf("%d records under the existing Application and its Project, want 1", n)
	}

	if _, err := w.db.Exec(`CREATE TRIGGER fail_delivery BEFORE INSERT ON delivery BEGIN SELECT RAISE(ABORT, 'injected'); END`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = w.db.Exec(`DROP TRIGGER IF EXISTS fail_delivery`) })
	broken := map[string]any{"project": w.proj, "applicationName": "norecord", "prefix": "nr-", "environment": w.dev}
	w.use(t, "tok-owner", template.WebServerID, "create", broken, http.StatusInternalServerError)
	if n := w.named(t, resource.KindApplication, "norecord") + w.named(t, resource.KindComponent, "nr-web"); n != 0 {
		t.Errorf("a failed record left %d resources", n)
	}
}
