package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 028 T008: the timeline. Criteria 5 (what changed), 6 (related
// resources) and 9 (what a reader sees).

type tlEntry struct {
	At       time.Time       `json:"at"`
	Type     string          `json:"type"`
	Actor    string          `json:"actor"`
	AlertID  string          `json:"alertId"`
	Text     string          `json:"text"`
	Resource *resource.Scope `json:"resource"`
	Name     string          `json:"name"`
	Relation string          `json:"relation"`
	Change   string          `json:"change"`
	Hidden   bool            `json:"hidden"`
	Detail   string          `json:"detail"`
	Fields   []struct {
		Field string          `json:"field"`
		From  json.RawMessage `json:"from"`
		To    json.RawMessage `json:"to"`
	} `json:"fields"`
}

type tlView struct {
	Related []resource.Scope `json:"related"`
	Entries []tlEntry        `json:"entries"`
}

func (w *world028) timeline(t *testing.T, token, id string) (tlView, string) {
	t.Helper()
	raw := w.send(t, token, http.MethodGet, "/v1/incidents/"+id+"/timeline", nil, http.StatusOK)
	var v tlView
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return v, string(raw)
}

func changesOf(v tlView, kind resource.Kind, id string) []tlEntry {
	var out []tlEntry
	for _, e := range v.Entries {
		if e.Type == "change" && e.Resource != nil && e.Resource.Kind == kind && e.Resource.ID == id {
			out = append(out, e)
		}
	}
	return out
}

func TestIncidentTimeline(t *testing.T) {
	w := newWorld028(t)
	ctx := context.Background()
	as := func(actor string) context.Context { return audit.WithActor(ctx, actor) }
	comps := sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](w.db, resource.KindComponent)
	deps := sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](w.db, resource.KindDeployment)
	secrets := sqlite.NewStore[resource.SecretSpec, resource.SecretStatus](w.db, resource.KindSecret)
	apps := sqlite.NewStore[resource.ApplicationSpec, resource.ApplicationStatus](w.db, resource.KindApplication)

	// The API web calls lives in the other Project, which the Reader
	// can't read; web also reads a Secret. admin is unrelated.
	theirs, err := apps.Create(ctx, resource.Application{Metadata: resource.Metadata{Name: "backend",
		OwnerRefs: []resource.OwnerRef{{Kind: resource.KindProject, ID: w.other}}}})
	if err != nil {
		t.Fatal(err)
	}
	api, err := comps.Create(as("person:owner"), resource.Component{Metadata: resource.Metadata{Name: "api",
		OwnerRefs: []resource.OwnerRef{{Kind: resource.KindApplication, ID: theirs.Metadata.ID}}}, Spec: resource.ComponentSpec{Image: "api:1"}})
	if err != nil {
		t.Fatal(err)
	}
	sec, err := secrets.Create(ctx, resource.Secret{Metadata: resource.Metadata{Name: "db",
		OwnerRefs: []resource.OwnerRef{{Kind: resource.KindProject, ID: w.proj}}}, Spec: resource.SecretSpec{Path: "shop/db"}})
	if err != nil {
		t.Fatal(err)
	}
	admin, err := comps.Create(ctx, resource.Component{Metadata: resource.Metadata{Name: "admin",
		OwnerRefs: []resource.OwnerRef{{Kind: resource.KindApplication, ID: w.app}}}, Spec: resource.ComponentSpec{Image: "admin:1"}})
	if err != nil {
		t.Fatal(err)
	}
	web, err := comps.Get(ctx, w.web)
	if err != nil {
		t.Fatal(err)
	}
	web.Metadata.Relationships = []resource.Relationship{
		{Type: resource.EdgeDependsOn, TargetKind: resource.KindComponent, TargetID: api.Metadata.ID},
		{Type: resource.EdgeDependsOn, TargetKind: resource.KindSecret, TargetID: sec.Metadata.ID},
	}
	if _, err := comps.Update(ctx, web); err != nil {
		t.Fatal(err)
	}

	// A release before the Alert, by devops; then the server's own
	// status write, which isn't a change.
	dep, err := deps.Create(as("person:devops"), resource.Deployment{Metadata: resource.Metadata{Name: "web",
		OwnerRefs:     []resource.OwnerRef{{Kind: resource.KindEnvironment, ID: w.dev}},
		Relationships: resource.DeploymentRelationships(resource.DeploymentSpec{Component: w.web})},
		Spec: resource.DeploymentSpec{Component: w.web, Release: "web-1"}})
	if err != nil {
		t.Fatal(err)
	}
	dep.Spec.Release = "web-2"
	if dep, err = deps.Update(as("person:devops"), dep); err != nil {
		t.Fatal(err)
	}
	dep.Status.Conditions = []resource.Condition{{Type: "Ready", Status: resource.ConditionTrue, LastTransitionTime: time.Now()}}
	if _, err := deps.Update(as("system:reconciler"), dep); err != nil {
		t.Fatal(err)
	}

	a := w.alert(t, w.rule, w.web, resource.SeverityCritical, resource.AlertFiring)
	inc := w.open(t, "tok-owner", map[string]any{"title": "web down", "severity": "high"}, a)

	// During it: web edited through the API, the Secret's value written,
	// the API's image changed, admin changed, a comment, taken.
	// (Through the store: an API PUT re-derives web's edges from its
	// spec, and admission refuses a dependency in another Project.)
	wc, err := comps.Get(ctx, w.web)
	if err != nil {
		t.Fatal(err)
	}
	wc.Spec.Image = "nginx:1.27"
	if _, err := comps.Update(as("person:devops"), wc); err != nil {
		t.Fatal(err)
	}
	s, _ := secrets.Get(ctx, sec.Metadata.ID)
	synced := time.Now().UTC()
	s.Status.LastSyncedAt = &synced
	if _, err := secrets.Update(as("person:devops"), s); err != nil {
		t.Fatal(err)
	}
	api.Spec.Image = "api:2"
	if _, err := comps.Update(as("person:owner"), api); err != nil {
		t.Fatal(err)
	}
	admin.Spec.Image = "admin:2"
	if _, err := comps.Update(as("person:owner"), admin); err != nil {
		t.Fatal(err)
	}
	w.send(t, "tok-responder", http.MethodPost, "/v1/incidents/"+inc.Metadata.ID+"/comments", map[string]any{"text": "rolling back"}, http.StatusCreated)
	w.status(t, "tok-responder", inc.Metadata.ID, map[string]any{"take": true}, http.StatusOK)

	v, raw := w.timeline(t, "tok-owner", inc.Metadata.ID)
	if !slices.IsSortedFunc(v.Entries, func(a, b tlEntry) int { return a.At.Compare(b.At) }) {
		t.Fatalf("not in order: %s", raw)
	}

	t.Run("criterion 5: the release before and the edit during, with who", func(t *testing.T) {
		dc := changesOf(v, resource.KindDeployment, dep.Metadata.ID)
		if len(dc) != 2 || dc[0].Change != "created" || dc[1].Change != "updated" || dc[1].Actor != "person:devops" {
			t.Fatalf("deployment changes: %+v", dc)
		}
		if f := dc[1].Fields; len(f) != 1 || f[0].Field != "release" || string(f[0].From) != `"web-1"` || string(f[0].To) != `"web-2"` {
			t.Fatalf("release fields: %+v", f)
		}
		wc := changesOf(v, resource.KindComponent, w.web)
		i := slices.IndexFunc(wc, func(e tlEntry) bool {
			return e.Actor == "person:devops" && len(e.Fields) > 0 && e.Fields[0].Field == "image"
		})
		if i < 0 || wc[i].Relation != "affected" || !wc[i].At.After(inc.Status.OpenedAt) {
			t.Fatalf("web's edit: %+v", wc)
		}
		if c := changesOf(v, resource.KindComponent, admin.Metadata.ID); len(c) != 0 {
			t.Fatalf("unrelated admin on the timeline: %+v", c)
		}
		sc := changesOf(v, resource.KindSecret, sec.Metadata.ID)
		if len(sc) != 1 || sc[0].Change != "valueWritten" || sc[0].Fields != nil || sc[0].Actor != "person:devops" {
			t.Fatalf("secret changes (only its value write): %+v", sc)
		}
	})

	t.Run("the Incident's own entries", func(t *testing.T) {
		types := map[string]tlEntry{}
		for _, e := range v.Entries {
			types[e.Type] = e
		}
		for _, want := range []string{"opened", "alertFired", "alertAdded", "comment", "changed"} {
			if _, ok := types[want]; !ok {
				t.Fatalf("no %s entry: %s", want, raw)
			}
		}
		if c := types["comment"]; c.Text != "rolling back" || c.Actor != "person:responder" {
			t.Fatalf("comment: %+v", c)
		}
		if c := types["changed"]; c.Actor != "person:responder" || !slices.ContainsFunc(c.Fields, func(f struct {
			Field string          `json:"field"`
			From  json.RawMessage `json:"from"`
			To    json.RawMessage `json:"to"`
		}) bool {
			return f.Field == "owner" && string(f.To) == `"person:responder"`
		}) {
			t.Fatalf("taken: %+v", c)
		}
		if a := types["alertAdded"]; a.AlertID != inc.Status.Alerts[0].AlertID || a.Actor != "person:owner" {
			t.Fatalf("alertAdded: %+v", a)
		}
	})

	t.Run("criterion 6: the API is related and its changes appear", func(t *testing.T) {
		if !slices.Contains(v.Related, resource.Scope{Kind: resource.KindComponent, ID: api.Metadata.ID}) {
			t.Fatalf("related: %+v", v.Related)
		}
		ac := changesOf(v, resource.KindComponent, api.Metadata.ID)
		if len(ac) == 0 || ac[len(ac)-1].Relation != "related" || ac[len(ac)-1].Name != "api" {
			t.Fatalf("api changes: %+v", ac)
		}
	})

	t.Run("criterion 9: a change the reader can't read has no details", func(t *testing.T) {
		rv, rraw := w.timeline(t, "tok-reader", inc.Metadata.ID)
		if strings.Contains(rraw, api.Metadata.ID) || strings.Contains(rraw, `"api:2"`) || strings.Contains(rraw, `"name":"api"`) {
			t.Fatalf("the API shows through: %s", rraw)
		}
		if slices.Contains(rv.Related, resource.Scope{Kind: resource.KindComponent, ID: api.Metadata.ID}) {
			t.Fatalf("unreadable related listed: %+v", rv.Related)
		}
		hidden := 0
		for _, e := range rv.Entries {
			if e.Hidden {
				hidden++
				if e.Resource == nil || e.Resource.Kind != resource.KindComponent || e.Resource.ID != "" || e.Actor != "" || e.Fields != nil ||
					e.Detail != "a resource you can't read" {
					t.Fatalf("hidden entry: %+v", e)
				}
			}
		}
		if hidden == 0 {
			t.Fatalf("no hidden entry for the API's changes: %s", rraw)
		}
		// The rest is as the owner sees it.
		if c := changesOf(rv, resource.KindDeployment, dep.Metadata.ID); len(c) != 2 {
			t.Fatalf("reader's deployment changes: %+v", c)
		}
	})

	t.Run("read access", func(t *testing.T) {
		w.send(t, "tok-nobody", http.MethodGet, "/v1/incidents/"+inc.Metadata.ID+"/timeline", nil, http.StatusForbidden)
		w.send(t, "tok-owner", http.MethodGet, "/v1/incidents/nope/timeline", nil, http.StatusNotFound)
	})
}
