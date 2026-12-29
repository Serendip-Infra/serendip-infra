package api_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/api/catalog"
	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

type activityEntry struct {
	ID, Actor, ActorType, Sponsor, Interface, Verb, Result, Decision, Cause string
	StatusOnly                                                              bool
	Resource                                                                struct{ Kind, ID, Name string }
	Changes                                                                 []struct {
		Field    string
		From, To json.RawMessage
		Hidden   bool
	}
}

type activityPage struct {
	Entries []activityEntry
	Next    string
}

// activity reads a page, with its raw answer.
func (w *authzWorld) activity(token string, q ...string) (activityPage, string) {
	w.t.Helper()
	v := url.Values{}
	for i := 0; i < len(q); i += 2 {
		v.Set(q[i], q[i+1])
	}
	got := w.do(token, http.MethodGet, "/v1/activity?"+v.Encode(), nil)
	var p activityPage
	if err := json.Unmarshal(got.Body.Bytes(), &p); err != nil || got.Code != http.StatusOK {
		w.t.Fatalf("GET /v1/activity %v: %d %s", q, got.Code, got.Body)
	}
	return p, got.Body.String()
}

func (e activityEntry) String() string {
	return strings.Join([]string{e.Actor, e.Verb, e.Result, e.Resource.Kind, e.Resource.Name}, " ")
}

func lines(p activityPage) []string {
	out := []string{}
	for _, e := range p.Entries {
		out = append(out, e.String())
	}
	return out
}

func components(w *authzWorld) *sqlite.Store[resource.ComponentSpec, resource.ComponentStatus] {
	return sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](w.db, resource.KindComponent)
}

// Criteria 1 and 2: a person's, an agent's and Serendip's changes, a refused
// one and one that waits for a person.
func TestActivity_WhoDidWhat(t *testing.T) {
	withAgentTokens(t)
	w := newAuthzWorld(t, func(w *authzWorld) {
		w.grant("tok-contrib", policy.ContributorRoleID, "projA")
		w.grant("tok-reader", policy.ReaderRoleID, "projA")
		grantAgent(t, w, "am-dev/agent-1", policy.ContributorRoleID, "projA", "sub-owner")
	})
	path := "/v1/components/" + w.id["web"]
	for _, c := range []struct{ token, image string }{{"tok-contrib", "nginx:1"}, {"tok-agent", "nginx:2"}} {
		doc := w.current(path, "")
		doc["spec"] = map[string]any{"image": c.image}
		w.expect(c.token, http.MethodPut, path, doc, http.StatusOK)
	}
	own := audit.WithInterface(audit.WithActor(context.Background(), "system:reconciler"), "reconcile")
	comp, err := components(w).Get(own, w.id["web"])
	if err != nil {
		t.Fatal(err)
	}
	comp.Status.Image = "nginx:2"
	if _, err := components(w).Update(own, comp); err != nil {
		t.Fatal(err)
	}
	w.expect("tok-reader", http.MethodDelete, path, nil, http.StatusForbidden)
	w.expect("tok-agent", http.MethodDelete, path, nil, http.StatusForbidden)
	w.requestApproval("tok-agent", deleteRequest(w.scope("web"), false, "retired"), http.StatusCreated)

	scope := w.scope("web").String()
	// Serendip's status write is on the Component's page alone, whoever asks.
	status := func(token, scope string) int {
		p, _ := w.activity(token, "scope", scope, "includeSerendip", "true", "actor", "system:reconciler")
		return len(p.Entries)
	}
	for _, token := range []string{"tok-reader", "key-ci"} {
		if here, project, all := status(token, scope), status(token, w.scope("projA").String()), status(token, "/"); here != 1 || project != 0 || all != 0 {
			t.Errorf("%s: Serendip's status write %d times on its page, %d on its Project's, %d on the platform's", token, here, project, all)
		}
	}
	p, _ := w.activity("tok-reader", "scope", scope, "kind", "Component")
	want := []string{
		"agent:am-dev/agent-1 delete needsApproval Component web",
		"person:reader delete refused Component web",
		"agent:am-dev/agent-1 update done Component web",
		"person:contrib update done Component web",
	}
	if got := lines(p); !slices.Equal(got[:min(4, len(got))], want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	agent, person, refused := p.Entries[2], p.Entries[3], p.Entries[1]
	if agent.Sponsor != "sub-owner" || agent.ActorType != "agent" || person.Interface != "http" || !strings.HasPrefix(person.Decision, "allow: Contributor") {
		t.Errorf("agent %+v\nperson %+v", agent, person)
	}
	if len(agent.Changes) != 1 || agent.Changes[0].Field != "spec.image" || string(agent.Changes[0].From) != `"nginx:1"` || string(agent.Changes[0].To) != `"nginx:2"` {
		t.Errorf("the agent's changes: %+v", agent.Changes)
	}
	if !strings.Contains(refused.Decision, "missing serendip/components/delete at "+scope) || !strings.Contains(p.Entries[0].Decision, "needs an approval") {
		t.Errorf("the reasons: %q, %q", refused.Decision, p.Entries[0].Decision)
	}
	// The request itself, sent for approval, with its reason.
	asked, _ := w.activity("tok-reader", "scope", scope, "kind", "Approval")
	if len(asked.Entries) != 1 || asked.Entries[0].Result != "needsApproval" || !slices.ContainsFunc(asked.Entries[0].Changes, func(c struct {
		Field    string
		From, To json.RawMessage
		Hidden   bool
	}) bool {
		return c.Field == "spec.reason" && string(c.To) == `"retired"`
	}) {
		t.Errorf("the approval: %+v", asked)
	}
	// Serendip's own, only when asked for, and marked as status only.
	isOwn := func(e activityEntry) bool { return e.Actor == "system:reconciler" }
	if slices.ContainsFunc(p.Entries, isOwn) {
		t.Error("Serendip's own change shows by default")
	}
	for _, q := range [][]string{{"includeSerendip", "true"}, {"actorType", "serendip"}, {"actor", "system:reconciler"}} {
		with, _ := w.activity("tok-reader", append([]string{"scope", scope}, q...)...)
		i := slices.IndexFunc(with.Entries, isOwn)
		if i < 0 || !with.Entries[i].StatusOnly {
			t.Errorf("%v: %q", q, lines(with))
		}
	}
	// One entry alone is the same entry; the CLI and MCP ask for the same.
	one := w.do("tok-reader", http.MethodGet, "/v1/activity/"+agent.ID, nil)
	var alone activityEntry
	if json.Unmarshal(one.Body.Bytes(), &alone) != nil || alone.String() != agent.String() || len(alone.Changes) != 1 {
		t.Errorf("alone: %d %s", one.Code, one.Body)
	}
	op, _ := catalog.Lookup("activity_list")
	for _, o := range []catalog.Operation{op, op.ForMCP()} {
		r, err := o.Request(map[string]any{"scope": scope, "kind": "Component"})
		if err != nil {
			t.Fatal(err)
		}
		var same activityPage
		if got := w.do("tok-reader", r.Method, r.Path, nil); json.Unmarshal(got.Body.Bytes(), &same) != nil || !slices.Equal(lines(same), lines(p)) {
			t.Errorf("%s: %q", r.Path, lines(same))
		}
	}
}

// Criterion 3: nothing about what the caller can't read, in no way.
func TestActivity_OnlyWhatTheyMayRead(t *testing.T) {
	w := newAuthzWorld(t, func(w *authzWorld) {
		w.grant("tok-reader", policy.ReaderRoleID, "projA")
		w.grant("tok-mixed", policy.ReaderRoleID, "prod")
		w.grant("tok-member", policy.SecretsUserRoleID, "secret")
		w.grant("tok-contrib", policy.ContributorRoleID, "projA")
	})
	ctx := context.Background()
	// Many entries in B, so a page that counted them would end early.
	apps := sqlite.NewStore[resource.ApplicationSpec, resource.ApplicationStatus](w.db, resource.KindApplication)
	for range 30 {
		if _, err := apps.Create(ctx, resource.Application{Metadata: resource.Metadata{Name: "in-b", OwnerRefs: []resource.OwnerRef{{Kind: resource.KindProject, ID: w.id["projB"]}}}}); err != nil {
			t.Fatal(err)
		}
	}
	mustNotName := func(what, raw string, names ...string) {
		t.Helper()
		for _, n := range names {
			id := w.id[n]
			if strings.Contains(raw, id) || strings.Contains(raw, `"`+n+`"`) {
				t.Errorf("%s: names %s: %s", what, n, raw)
			}
		}
	}
	p, raw := w.activity("tok-reader", "limit", "5")
	if len(p.Entries) != 5 || p.Next == "" {
		t.Errorf("a page at / has %d entries, next %q", len(p.Entries), p.Next)
	}
	mustNotName("the reader of A", raw, "projB", "appB", "org")
	// The end of what they may read is the end of the log.
	p, raw = w.activity("tok-reader", "limit", "200")
	if p.Next != "" || !slices.Contains(lines(p), "unknown create done Project projA") {
		t.Errorf("all of A: next %q, %q", p.Next, lines(p))
	}
	mustNotName("all of A", raw, "projB", "appB", "org")

	// A role at one Environment, asked at the Project.
	p, raw = w.activity("tok-mixed", "scope", w.scope("projA").String())
	if !slices.Contains(lines(p), "unknown create done Component web") {
		t.Errorf("the Environment's reader: %q", lines(p))
	}
	mustNotName("the Environment's reader", raw, "dev", "devapp", "devweb", "projA", "org")
	// A role that can't read entries' kinds shows the ones it can.
	p, _ = w.activity("tok-member")
	if len(p.Entries) == 0 {
		t.Error("a Secrets User sees nothing of their Secret")
	}
	for _, l := range lines(p) {
		if !strings.Contains(l, " Secret ") {
			t.Errorf("a Secrets User sees %q", l)
		}
	}

	// B, a scope that isn't there and one refused look the same.
	want, wantRaw := w.activity("tok-reader", "scope", "Project/none")
	if len(want.Entries) != 0 || want.Next != "" {
		t.Errorf("nothing there: %s", wantRaw)
	}
	if _, raw := w.activity("tok-reader", "scope", w.scope("projB").String()); raw != wantRaw {
		t.Errorf("B: %s, want %s", raw, wantRaw)
	}
	if _, raw := w.activity("tok-nobody"); raw != wantRaw {
		t.Errorf("nobody: %s", raw)
	}
	inB, _ := w.activity("key-ci", "scope", w.scope("projB").String(), "limit", "1")
	if len(inB.Entries) != 1 {
		t.Fatal("the Owner sees nothing in B")
	}
	there := w.do("tok-reader", http.MethodGet, "/v1/activity/"+inB.Entries[0].ID, nil)
	missing := w.do("tok-reader", http.MethodGet, "/v1/activity/none", nil)
	requestID := regexp.MustCompile(`"instance":"[^"]*"`)
	words := func(r *httptest.ResponseRecorder, id string) string {
		return strings.ReplaceAll(requestID.ReplaceAllString(r.Body.String(), ""), id, "")
	}
	if there.Code != http.StatusNotFound || missing.Code != http.StatusNotFound || words(there, inB.Entries[0].ID) != words(missing, "none") || strings.Contains(there.Body.String(), inB.Entries[0].ID) {
		t.Errorf("one of B's entries: %d %s; none: %d", there.Code, there.Body, missing.Code)
	}

	// Moving into B is refused where it was asked, without naming B.
	w.put("tok-contrib", "/v1/applications", "app", "projB", http.StatusForbidden)
	p, raw = w.activity("tok-reader", "scope", w.scope("app").String(), "result", "refused")
	if len(p.Entries) != 1 || !strings.Contains(p.Entries[0].Decision, "Project/(hidden)") {
		t.Errorf("the refused move: %s", raw)
	}
	mustNotName("the refused move", raw, "projB")
	// Moved from B: the reader of A sees the move, not where from.
	b, err := apps.Get(ctx, w.id["appB"])
	if err != nil {
		t.Fatal(err)
	}
	b.Metadata.OwnerRefs[0].ID = w.id["projA"]
	if _, err := sqlite.NewStore[resource.ApplicationSpec, resource.ApplicationStatus](w.db, resource.KindApplication).SetBus(w.bus).Update(ctx, b); err != nil {
		t.Fatal(err)
	}
	p, raw = w.activity("tok-reader", "scope", w.scope("projA").String(), "kind", "Application", "limit", "1")
	if got := lines(p); len(got) != 1 || got[0] != "unknown update done Application appB" {
		t.Errorf("moved: %q", got)
	}
	mustNotName("moved", raw, "projB")
	if !strings.Contains(raw, w.id["projA"]) {
		t.Errorf("moved: not where to: %s", raw)
	}
}

// Criterion 3: a deleted resource's entries stay readable at its Project, and
// not by whoever takes its ID: a client chooses an Application's.
func TestActivity_Deleted(t *testing.T) {
	w := newAuthzWorld(t, func(w *authzWorld) {
		w.grant("tok-reader", policy.ReaderRoleID, "projA")
		w.grant("tok-contrib", policy.ContributorRoleID, "projA")
		w.grant("tok-mixed", policy.ContributorRoleID, "projB")
	})
	app, web := w.scope("app"), w.scope("web")
	check := func(when string) {
		t.Helper()
		for _, of := range []resource.Scope{app, web} {
			name := map[resource.Scope]string{app: "app", web: "web"}[of]
			want := []string{"person:contrib delete done " + string(of.Kind) + " " + name, "unknown create done " + string(of.Kind) + " " + name}
			for _, scope := range []string{of.String(), w.scope("projA").String(), "/"} {
				p, _ := w.activity("tok-reader", "scope", scope, "resource", of.ID)
				if got := lines(p); !slices.Equal(got, want) {
					t.Errorf("%s, at %s: %q, want %q", when, scope, got, want)
				}
			}
			for _, scope := range []string{"/", of.String(), app.String(), w.scope("projB").String()} {
				p, raw := w.activity("tok-mixed", "scope", scope)
				if strings.Contains(raw, web.ID) || slices.ContainsFunc(p.Entries, func(e activityEntry) bool { return e.Resource.Name == name }) {
					t.Errorf("%s: B's Contributor sees it at %s: %q", when, scope, lines(p))
				}
			}
		}
	}
	w.expect("tok-contrib", http.MethodDelete, "/v1/applications/"+app.ID+"?cascade=true", nil, http.StatusNoContent)
	check("deleted")
	time.Sleep(2 * time.Millisecond) // the clock's grain, on Windows
	doc := component("theirs", w.scope("projB"))
	doc["metadata"].(map[string]any)["id"] = app.ID
	w.expect("tok-mixed", http.MethodPost, "/v1/applications", doc, http.StatusCreated)
	p, _ := w.activity("tok-mixed", "scope", app.String())
	if got := lines(p); !slices.Equal(got, []string{"person:mixed create done Application theirs"}) {
		t.Errorf("B's Contributor, at the ID they took: %q", got)
	}
	// A's reader keeps what was A's, at A.
	p, _ = w.activity("tok-reader", "scope", w.scope("projA").String(), "resource", app.ID)
	if got := lines(p); len(got) != 2 || strings.Contains(got[0], "theirs") {
		t.Errorf("A's reader, once the ID is taken: %q", got)
	}
}

// Criterion 5: what must never show, planted in rows as they were written
// before this spec, shows in no answer; and conversations aren't there.
func TestActivity_NeverASecret(t *testing.T) {
	const planted = "PLANTED-s3cr3t"
	w := newAuthzWorld(t, func(*authzWorld) {})
	rows := []struct{ kind, doc, shown string }{
		{"NotificationChannel", `{"metadata":{"name":"hook"},"spec":{"type":"webhook","webhook":{"url":"https://hooks.example.com/PLANTED-s3cr3t"}}}`, "hooks.example.com"},
		{"NotificationChannel", `{"metadata":{"name":"tg"},"spec":{"type":"telegram","telegram":{"botToken":"PLANTED-s3cr3t","chatId":"PLANTED-s3cr3t"}}}`, "spec.telegram.botToken"},
		{"Component", `{"metadata":{"name":"env"},"spec":{"env":{"DB_PASSWORD":"PLANTED-s3cr3t"},"source":{"repository":"https://x:PLANTED-s3cr3t@github.com/o/r"}}}`, "spec.env.DB_PASSWORD"},
		{"Deployment", `{"metadata":{"name":"over"},"spec":{"overrides":{"env":{"TOKEN":"PLANTED-s3cr3t"},"config":{"key":"PLANTED-s3cr3t"},"traits":{"t":{"key":"PLANTED-s3cr3t"}}}}}`, "spec.overrides.env.TOKEN"},
		{"JoinInvitation", `{"metadata":{"name":"join"},"spec":{"role":"worker","note":"PLANTED-s3cr3t"},"status":{"phase":"Open","codeHash":"PLANTED-s3cr3t"}}`, "status.codeHash"},
		{"ProviderInstance", `{"metadata":{"name":"pi"},"spec":{"config":{"password":"PLANTED-s3cr3t"},"settings":{"adminPassword":"PLANTED-s3cr3t"}}}`, "spec.settings.adminPassword"},
		{"Provider", `{"metadata":{"name":"p"},"spec":{"healthCheck":{"config":{"token":"PLANTED-s3cr3t"}}}}`, "spec.healthCheck"},
		{"Heartbeat", `{"metadata":{"name":"hb"},"spec":{"host":"hc.example.com","url":"https://hc.example.com/PLANTED-s3cr3t"}}`, "spec.url"},
		{"AIConnection", `{"metadata":{"name":"ai"},"spec":{"baseURL":"https://u:PLANTED-s3cr3t@ai.example.com/PLANTED-s3cr3t","apiKey":"PLANTED-s3cr3t"}}`, "ai.example.com"},
		{"PlatformHTTPS", `{"spec":{"acme":{"directory":"https://acme.example.com/d?k=PLANTED-s3cr3t","dns":{"settings":{"token":"PLANTED-s3cr3t"}}}},"credentials":{"token":"PLANTED-s3cr3t"}}`, "https://acme.example.com/d"},
		{"Setup", `{"setup":{"state":"done","codeHash":"PLANTED-s3cr3t"}}`, "setup.codeHash"},
		{"Secret", `{"metadata":{"name":"s"},"spec":{"path":"a/b"},"data":{"k":"PLANTED-s3cr3t"},"status":{"value":"PLANTED-s3cr3t"}}`, "status.value"},
		{"BackupVault", `{"metadata":{"name":"v"},"spec":{"endpoint":"https://k:PLANTED-s3cr3t@s3.example.com","secretKey":"PLANTED-s3cr3t"}}`, "spec.secretKey"},
		{"TemplateVersion", `{"metadata":{"name":"tv"},"spec":{"version":"1","body":{"components":[{"env":{"K":"PLANTED-s3cr3t"}}]}}}`, "spec.body"},
		{"Application", `{"metadata":{"name":"from","labels":{"l":"PLANTED-s3cr3t"}},"spec":{"createdFrom":{"templateName":"t","parameters":{"pw":"PLANTED-s3cr3t"}}}}`, "spec.createdFrom.parameters"},
		{"IncidentComment", `{"metadata":{"name":"c"},"spec":{"text":"PLANTED-s3cr3t"}}`, "spec.text"},
		{"Investigation", `{"metadata":{"name":"i"},"spec":{"notes":"PLANTED-s3cr3t"},"status":{"state":"Done","report":{"summary":"PLANTED-s3cr3t"}}}`, "status.report"},
		{"NodeOperation", `{"metadata":{"name":"op"},"spec":{"type":"join","params":{"token":"PLANTED-s3cr3t"}},"status":{"result":{"token":"PLANTED-s3cr3t"}}}`, "spec.params"},
		{"Gadget", `{"metadata":{"name":"g"},"spec":{"x":"PLANTED-s3cr3t"},"note":"PLANTED-s3cr3t"}`, "spec.x"},
		{"IncidentMessage", `{"metadata":{"name":"never-listed"},"spec":{"text":"PLANTED-s3cr3t"}}`, ""},
		{"IncidentConversation", `{"metadata":{"name":"never-listed"},"spec":{"title":"PLANTED-s3cr3t"}}`, ""},
	}
	// As an older Serendip left them, each written, changed and deleted, then
	// filled in as after an upgrade.
	for i, r := range rows {
		id := "planted-" + string(rune('a'+i))
		changed := strings.ReplaceAll(r.doc, planted, planted+"2")
		for j, v := range [][2]any{{nil, r.doc}, {r.doc, changed}, {changed, nil}} {
			if _, err := w.db.Exec(`INSERT INTO audit_log (id, actor, interface, kind, resource_id, before, after, at, cause) VALUES (?, 'person:old', 'http', ?, ?, ?, ?, ?, 'conversation:PLANTED-s3cr3t')`,
				id+string(rune('0'+j)), r.kind, id, v[0], v[1], "2026-01-01T00:00:00.00000000"+string(rune('0'+j))+"Z"); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, raw := w.activity("key-ci"); !strings.Contains(raw, `"olderPending":true`) {
		t.Errorf("older entries are missing and the answer doesn't say so: %s", raw)
	}
	if _, err := sqlite.FillActivity(context.Background(), w.db); err != nil {
		t.Fatal(err)
	}
	p, raw := w.activity("key-ci", "limit", "200", "includeSerendip", "true", "actor", "person:old")
	if want := 3 * (len(rows) - 2); len(p.Entries) != want || p.Next != "" {
		t.Errorf("%d entries, want %d", len(p.Entries), want)
	}
	for _, e := range p.Entries {
		raw += w.do("key-ci", http.MethodGet, "/v1/activity/"+e.ID, nil).Body.String()
	}
	if i := strings.Index(raw, planted); i >= 0 {
		t.Errorf("a planted value shows: …%s", raw[max(0, i-300):min(len(raw), i+60)])
	}
	if strings.Contains(raw, "never-listed") {
		t.Error("a conversation shows")
	}
	for _, r := range rows {
		if !strings.Contains(raw, r.shown) {
			t.Errorf("%s: doesn't show %s", r.kind, r.shown)
		}
	}
	for _, r := range rows[len(rows)-2:] {
		w.expect("key-ci", http.MethodGet, "/v1/activity/planted-"+string(rune('a'+slices.Index(rows, r)))+"0", nil, http.StatusNotFound)
	}
}

func TestActivity_Query(t *testing.T) {
	w := newAuthzWorld(t, func(*authzWorld) {})
	for _, q := range []string{"scope=x", "scope=Project/", "scope=/x", "scope=Project/a/b", "from=yesterday", "to=1", "from=2026-02-01&to=2026-01-01", "actorType=robot",
		"result=maybe", "includeSerendip=perhaps", "limit=0", "limit=201", "limit=x", "after=%21"} {
		w.expect("key-ci", http.MethodGet, "/v1/activity?"+q, nil, http.StatusBadRequest)
	}
	for _, q := range []string{"scope=%2F", "from=2026-01-01&to=2026-01-01", "from=2026-01-01T00:00:00Z&to=2026-01-01T06:00:00%2B05:30"} {
		w.expect("key-ci", http.MethodGet, "/v1/activity?"+q, nil, http.StatusOK)
	}
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		if got := w.do("key-ci", m, "/v1/activity/x", nil); got.Code < 400 {
			t.Errorf("%s: %d", m, got.Code)
		}
	}
}

// ownReader reads the log on its own connection, as serendipd does, and keeps
// the scopes and the position of the last page.
type ownReader struct {
	*sqlite.Activity
	scopes []resource.Scope
	next   audit.Cursor
}

func (r *ownReader) Page(ctx context.Context, q audit.ActivityQuery) (audit.ActivityPage, error) {
	r.scopes = q.Scopes
	p, err := r.Activity.Page(ctx, q)
	r.next = p.Next
	return p, err
}

// Only scopes with a role are read, whoever asks for what; and where a page
// ended says nothing.
func TestActivity_ScopesReadAndSealedCursor(t *testing.T) {
	log := &ownReader{}
	w := newAuthzWorld(t, func(w *authzWorld) {
		w.grant("tok-reader", policy.ReaderRoleID, "projA")
		w.grant("tok-mixed", policy.ReaderRoleID, "prod")
		var seq int
		var name, path string
		if err := w.db.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &path); err != nil {
			t.Fatal(err)
		}
		db, err := sqlite.OpenReader(context.Background(), path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		log.Activity = sqlite.NewActivity(db)
	}, api.WithActivity(log))
	projA, prod, web := w.scope("projA"), w.scope("prod"), w.scope("web")
	for _, tt := range []struct {
		token, at string
		want      []resource.Scope
	}{
		{"key-ci", "/", []resource.Scope{resource.RootScope}},
		{"tok-reader", "/", []resource.Scope{projA}},
		{"tok-reader", web.String(), []resource.Scope{web}},
		{"tok-reader", w.scope("projB").String(), nil},
		{"tok-mixed", projA.String(), []resource.Scope{prod}},
		{"tok-mixed", w.scope("dev").String(), nil},
		{"tok-nobody", "/", nil},
	} {
		w.activity(tt.token, "scope", tt.at)
		if !slices.Equal(log.scopes, tt.want) {
			t.Errorf("%s at %s reads %v, want %v", tt.token, tt.at, log.scopes, tt.want)
		}
	}
	p, _ := w.activity("tok-reader", "limit", "1")
	raw, err := base64.RawURLEncoding.DecodeString(p.Next)
	if err != nil || log.next.IsZero() || strings.Contains(string(raw), log.next.ID) || strings.Contains(p.Next, log.next.String()) {
		t.Errorf("next %q tells its position (%v)", p.Next, err)
	}
	second, _ := w.activity("tok-reader", "limit", "1", "after", p.Next)
	if len(second.Entries) != 1 || second.Entries[0].ID == p.Entries[0].ID {
		t.Errorf("the second page: %q", lines(second))
	}
	w.expect("tok-reader", http.MethodGet, "/v1/activity?after="+log.next.String(), nil, http.StatusBadRequest)
}

// What led to an entry, and how many resources it hides, are told only to
// those who may read them.
func TestActivity_CauseAndHiddenReferences(t *testing.T) {
	w := newAuthzWorld(t, func(w *authzWorld) { w.grant("tok-reader", policy.ReaderRoleID, "projA") })
	ctx := context.Background()
	inv, err := sqlite.NewStore[resource.InvestigationSpec, resource.InvestigationStatus](w.db, resource.KindInvestigation).Create(ctx,
		resource.Investigation{Metadata: resource.Metadata{Name: "inv", OwnerRefs: []resource.OwnerRef{{Kind: resource.KindProject, ID: w.id["projB"]}}}})
	if err != nil {
		t.Fatal(err)
	}
	projects := sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](w.db, resource.KindProject)
	write := func(cause, title string) {
		t.Helper()
		p, err := projects.Get(ctx, w.id["projA"])
		if err != nil {
			t.Fatal(err)
		}
		p.Metadata.Name = title
		if err := func() error { _, err := projects.Update(audit.WithCause(ctx, cause), p); return err }(); err != nil {
			t.Fatal(err)
		}
	}
	whole := "investigation:" + inv.Metadata.ID + "/recommendation:r1"
	for i, tt := range []struct{ cause, reader, owner string }{
		{whole, "investigation", whole}, {"chat:message-1", "chat", "chat"}, {"conversation:c/message:m/action:1", "conversation", "conversation"},
	} {
		write(tt.cause, "a"+strconv.Itoa(i))
		for token, want := range map[string]string{"tok-reader": tt.reader, "key-ci": tt.owner} {
			p, _ := w.activity(token, "scope", w.scope("projA").String(), "limit", "1")
			if len(p.Entries) != 1 || p.Entries[0].Cause != want {
				t.Errorf("%s: %+v, want cause %q", token, p.Entries, want)
			}
		}
	}
	write("", "key ghp_"+strings.Repeat("a1B2", 9))
	if p, raw := w.activity("tok-reader", "scope", w.scope("projA").String(), "kind", "Project", "limit", "1"); len(p.Entries) != 1 || len(p.Entries[0].Changes) != 1 || !p.Entries[0].Changes[0].Hidden {
		t.Errorf("a token in a name: %s", raw)
	}

	incident := `{"metadata":{"name":"i"},"spec":{"affected":[` + strings.Join([]string{
		`{"kind":"Project","id":"` + w.id["projB"] + `"}`, `{"kind":"Application","id":"` + w.id["appB"] + `"}`, `{"kind":"Component","id":"` + w.id["web"] + `"}`}, ",") + `]}}`
	if _, err := w.db.Exec(`INSERT INTO audit_log (id, actor, interface, kind, resource_id, after, at) VALUES ('inc', 'person:x', 'http', 'Incident', 'i1', ?, '2026-01-01T00:00:00Z')`, incident); err != nil {
		t.Fatal(err)
	}
	if _, err := w.db.Exec(`UPDATE audit_log SET owner_path = NULL WHERE id = 'inc'`); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlite.FillActivity(ctx, w.db); err != nil {
		t.Fatal(err)
	}
	count := func(token, id string) (hidden, shown int) {
		var e activityEntry
		got := w.do(token, http.MethodGet, "/v1/activity/"+id, nil)
		if err := json.Unmarshal(got.Body.Bytes(), &e); err != nil || got.Code != http.StatusOK {
			t.Fatalf("%d %s", got.Code, got.Body)
		}
		for _, c := range e.Changes {
			if c.Field == "spec.affected" {
				if c.Hidden {
					hidden++
				} else {
					shown++
				}
			}
		}
		return
	}
	if h, s := count("key-ci", "inc"); h != 0 || s != 3 {
		t.Errorf("the Owner: %d hidden, %d shown", h, s)
	}
	// Read by someone who may read Incidents at "/", but not Project B: a
	// custom role.
	role, err := sqlite.NewStore[resource.RoleDefinitionSpec, resource.RoleDefinitionStatus](w.db, resource.KindRoleDefinition).SetBus(w.bus).Create(ctx, resource.RoleDefinition{
		Metadata: resource.Metadata{Name: "incidents"},
		Spec:     resource.RoleDefinitionSpec{RoleName: "incidents", Permissions: []resource.Permission{{Actions: []string{"serendip/incidents/read"}}}, AssignableScopes: []resource.Scope{{}}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](w.db, resource.KindRoleAssignment).SetBus(w.bus).Create(ctx, resource.RoleAssignment{
		Metadata: resource.Metadata{Name: "g"},
		Spec:     resource.RoleAssignmentSpec{Principal: resource.PrincipalRef{Type: resource.PrincipalPerson, ID: people["tok-reader"].Subject}, RoleDefinitionID: role.Metadata.ID}}); err != nil {
		t.Fatal(err)
	}
	if h, s := count("tok-reader", "inc"); h != 1 || s != 1 {
		t.Errorf("the reader of A: %d hidden, %d shown; want one line for both hidden, and web", h, s)
	}
}

// A read of a Secret's value leaves one entry, without the value, and no
// value is given when the entry can't be written.
func TestActivity_SecretValueRead(t *testing.T) {
	const value = "s3cr3t-value"
	w := newAuthzWorld(t, func(w *authzWorld) {
		w.grant("tok-mixed", policy.SecretsUserRoleID, "secret")
		w.grant("tok-admin", policy.SecretsOfficerRoleID, "/")
		w.grant("tok-reader", policy.ReaderRoleID, "projA")
	})
	secret := "/v1/secrets/" + w.id["secret"]
	w.expect("tok-admin", http.MethodPost, secret+"/value", map[string]any{"data": map[string]any{"password": value}}, http.StatusOK)
	version := w.current(secret, "")["metadata"].(map[string]any)["resourceVersion"]
	reads := func(scope string) ([]activityEntry, string) {
		p, raw := w.activity("tok-reader", "scope", w.scope(scope).String(), "kind", "Secret")
		var out []activityEntry
		for _, e := range p.Entries {
			if e.Verb == "read" {
				out = append(out, e)
			}
		}
		return out, raw
	}

	// Refused, and a Secret that isn't there: nothing was read.
	w.expect("tok-reader", http.MethodGet, secret+"/value", nil, http.StatusForbidden)
	w.expect("tok-admin", http.MethodGet, "/v1/secrets/nothing/value", nil, http.StatusNotFound)
	if got, _ := reads("secret"); len(got) != 0 {
		t.Fatalf("entries before any read: %+v", got)
	}

	if got := w.do("tok-mixed", http.MethodGet, secret+"/value", nil); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), value) {
		t.Fatalf("read the value: %d %s", got.Code, got.Body)
	}
	// On the Secret's page and its Project's.
	for _, scope := range []string{"secret", "projA"} {
		got, raw := reads(scope)
		if len(got) != 1 {
			t.Fatalf("%s: %d entries for one read: %+v", scope, len(got), got)
		}
		e := got[0]
		if e.String() != "person:mixed read done Secret secret" || e.Interface != "http" || len(e.Changes) != 0 || !strings.HasPrefix(e.Decision, "allow: ") {
			t.Errorf("%s: %+v", scope, e)
		}
		if strings.Contains(raw, value) {
			t.Errorf("%s: the page holds the value: %s", scope, raw)
		}
	}
	var held int
	if err := w.db.QueryRow(`SELECT count(*) FROM audit_log WHERE verb = 'read' AND (before IS NOT NULL OR after IS NOT NULL)`).Scan(&held); err != nil || held != 0 {
		t.Errorf("%d read rows hold a document (%v)", held, err)
	}
	// The Incident timeline's rows are changes: no read takes a place among them.
	rows, err := sqlite.AuditRowsFor(context.Background(), w.db, "Secret", w.id["secret"], time.Time{}, time.Time{}, 0)
	if err != nil || len(rows) != 2 { // its create and its value's write
		t.Errorf("%d rows for the timeline (%v), want 2", len(rows), err)
	}
	if now := w.current(secret, "")["metadata"].(map[string]any)["resourceVersion"]; now != version {
		t.Errorf("the read moved the Secret's version from %v to %v", version, now)
	}

	if _, err := w.db.Exec(`CREATE TRIGGER no_reads BEFORE INSERT ON audit_log WHEN NEW.verb = 'read' BEGIN SELECT RAISE(ABORT, 'disk full'); END`); err != nil {
		t.Fatal(err)
	}
	got := w.do("tok-mixed", http.MethodGet, secret+"/value", nil)
	if got.Code != http.StatusServiceUnavailable || strings.Contains(got.Body.String(), value) || strings.Contains(got.Body.String(), "disk full") {
		t.Errorf("with the log refusing writes: %d %s", got.Code, got.Body)
	}
	if got, _ := reads("secret"); len(got) != 1 {
		t.Errorf("entries after the refused write: %+v", got)
	}
}
