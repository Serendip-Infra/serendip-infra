package sqlite_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/core/store/storetest"
)

func all(audit.Entry) (bool, error) { return true, nil }

// pages reads q to its end and returns the entries, failing on one that
// repeats. between runs after each page.
func pages(t *testing.T, read func(audit.ActivityQuery) (audit.ActivityPage, error), q audit.ActivityQuery, between func()) []audit.Entry {
	t.Helper()
	var out []audit.Entry
	seen := map[string]bool{}
	for range 10_000 {
		p, err := read(q)
		if err != nil {
			t.Fatal(err)
		}
		if q.Limit > 0 && len(p.Entries) > q.Limit {
			t.Fatalf("a page of %d, asked for %d", len(p.Entries), q.Limit)
		}
		for _, e := range p.Entries {
			if seen[e.ID] {
				t.Fatalf("entry %s twice", e.ID)
			}
			seen[e.ID] = true
			out = append(out, e)
		}
		if p.Next.IsZero() {
			return out
		}
		if between != nil {
			between()
		}
		q.After = p.Next
	}
	t.Fatal("the log never ends")
	return nil
}

func ids(entries []audit.Entry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.ID
	}
	return out
}

// Every filter alone and combined gives what reading everything and picking
// would, whatever the page size and however little a page may look at, while
// new entries arrive (criterion 4).
func TestActivity_FiltersAndPaging(t *testing.T) {
	db := openMigrated(t)
	projects := sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject)
	envs := sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment)
	as := func(actor, through string) context.Context {
		return audit.WithInterface(audit.WithActor(context.Background(), actor), through)
	}
	actors := [][2]string{{"person:ann", "console"}, {"agent:x/bot", "mcp (declared)"}, {"system:reconciler", "reconcile"}, {"ci", "http"}}
	var project, env string
	for i := range 48 {
		a := actors[i%len(actors)]
		p, err := projects.Create(as(a[0], a[1]), resource.Project{Metadata: resource.Metadata{Name: fmt.Sprintf("p%d", i)}})
		if err != nil {
			t.Fatal(err)
		}
		e, err := envs.Create(as(a[0], a[1]), resource.Environment{Metadata: resource.Metadata{Name: "e", OwnerRefs: []resource.OwnerRef{{Kind: resource.KindProject, ID: p.Metadata.ID}}}})
		if err != nil {
			t.Fatal(err)
		}
		if i%5 == 0 {
			if err := sqlite.RecordDenied(as(a[0], a[1]), db, resource.KindEnvironment, e.Metadata.ID, "deny: missing serendip/environments/write at Environment/"+e.Metadata.ID); err != nil {
				t.Fatal(err)
			}
		}
		project, env = p.Metadata.ID, e.Metadata.ID
	}
	log := sqlite.NewActivity(db)
	ctx := context.Background()
	read := func(q audit.ActivityQuery) (audit.ActivityPage, error) { return log.Page(ctx, q) }
	root := []resource.Scope{resource.RootScope}
	everything := pages(t, read, audit.ActivityQuery{Scopes: root, IncludeSerendip: true, Allow: all}, nil)
	if len(everything) != 48*2+10 {
		t.Fatalf("%d entries, want %d", len(everything), 48*2+10)
	}
	if !slices.IsSortedFunc(everything, func(a, b audit.Entry) int { return b.At.Compare(a.At) }) {
		t.Error("not newest first")
	}
	middle := everything[len(everything)/2].At

	filters := []struct {
		name string
		set  func(*audit.ActivityQuery)
		keep func(audit.Entry) bool
	}{
		{"actor", func(q *audit.ActivityQuery) { q.Actor = "person:ann" }, func(e audit.Entry) bool { return e.Actor == "person:ann" }},
		{"actor type", func(q *audit.ActivityQuery) { q.ActorType = audit.ActorAgent }, func(e audit.Entry) bool { return e.ActorType == audit.ActorAgent }},
		{"interface, declared", func(q *audit.ActivityQuery) { q.Interface = "mcp" }, func(e audit.Entry) bool { return e.Interface == "mcp (declared)" }},
		{"kind", func(q *audit.ActivityQuery) { q.Kind = "Environment" }, func(e audit.Entry) bool { return e.Kind == "Environment" }},
		{"resource", func(q *audit.ActivityQuery) { q.ResourceID = env }, func(e audit.Entry) bool { return e.ResourceID == env }},
		{"result", func(q *audit.ActivityQuery) { q.Result = audit.ResultRefused }, func(e audit.Entry) bool { return e.Result == audit.ResultRefused }},
		{"from", func(q *audit.ActivityQuery) { q.From = middle }, func(e audit.Entry) bool { return !e.At.Before(middle) }},
		{"to", func(q *audit.ActivityQuery) { q.To = middle }, func(e audit.Entry) bool { return e.At.Before(middle) }},
		{"without Serendip's own", func(q *audit.ActivityQuery) { q.IncludeSerendip = false }, func(e audit.Entry) bool { return !e.Own() }},
		{"what may be read", func(q *audit.ActivityQuery) {
			q.Allow = func(e audit.Entry) (bool, error) { return e.Kind == "Project", nil }
		}, func(e audit.Entry) bool { return e.Kind == "Project" }},
	}
	// Alone, and each with every other.
	for i, f := range filters {
		for _, g := range filters[i:] {
			q := audit.ActivityQuery{Scopes: root, IncludeSerendip: true, Allow: all}
			f.set(&q)
			g.set(&q)
			var want []string
			for _, e := range everything {
				if f.keep(e) && g.keep(e) {
					want = append(want, e.ID)
				}
			}
			for _, limit := range []int{1, 7, 200} {
				q.Limit = limit
				if got := ids(pages(t, read, q, nil)); !slices.Equal(got, want) {
					t.Errorf("%s + %s, %d a page: %d entries, want %d", f.name, g.name, limit, len(got), len(want))
				}
				short := func(q audit.ActivityQuery) (audit.ActivityPage, error) { return log.PageScanning(ctx, q, 5) }
				if got := ids(pages(t, short, q, nil)); !slices.Equal(got, want) {
					t.Errorf("%s + %s, %d a page, looking at 5: %d entries, want %d", f.name, g.name, limit, len(got), len(want))
				}
			}
		}
	}

	// Out of time after every look: short pages, and still everything.
	hurried := func(q audit.ActivityQuery) (audit.ActivityPage, error) { return log.PageWithin(ctx, q, 0) }
	if got := ids(pages(t, hurried, audit.ActivityQuery{Scopes: root, IncludeSerendip: true, Allow: all, Limit: 200}, nil)); !slices.Equal(got, ids(everything)) {
		t.Errorf("out of time: %d entries, want %d", len(got), len(everything))
	}

	// New entries while paging: the rest neither repeats nor skips one.
	n := 0
	got := ids(pages(t, read, audit.ActivityQuery{Scopes: root, IncludeSerendip: true, Allow: all, Limit: 9}, func() {
		n++
		if _, err := projects.Create(as("person:ann", "console"), resource.Project{Metadata: resource.Metadata{Name: fmt.Sprintf("new%d", n)}}); err != nil {
			t.Fatal(err)
		}
	}))
	if !slices.Equal(got, ids(everything)) || n == 0 {
		t.Errorf("with %d arriving: %d entries, want the %d there were", n, len(got), len(everything))
	}

	// A scope has what's under it; scopes that overlap give each entry once.
	p := resource.Scope{Kind: resource.KindProject, ID: project}
	under := pages(t, read, audit.ActivityQuery{Scopes: []resource.Scope{p}, IncludeSerendip: true, Allow: all}, nil)
	if len(under) != 2 {
		t.Errorf("a Project's page has %d entries, want its own and its Environment's", len(under))
	}
	many := []resource.Scope{p, {Kind: resource.KindEnvironment, ID: env}}
	for i := range 450 { // more than one statement takes
		many = append(many, resource.Scope{Kind: resource.KindProject, ID: fmt.Sprintf("none-%d", i)})
	}
	many = append(many, p)
	if both := pages(t, read, audit.ActivityQuery{Scopes: many, IncludeSerendip: true, Allow: all, Limit: 1}, nil); !slices.Equal(ids(both), ids(under)) {
		t.Errorf("overlapping scopes: %d entries, want %d", len(both), len(under))
	}
	if none := pages(t, read, audit.ActivityQuery{Allow: all}, nil); len(none) != 0 {
		t.Errorf("no scopes gave %d entries", len(none))
	}
}

// Serendip's status writes are on the page of the resource they changed, with
// its other entries and in their order, and on no other (T021).
func TestActivity_StatusWritesOnTheirResourcesPage(t *testing.T) {
	db := openMigrated(t)
	person := audit.WithActor(context.Background(), "person:ann")
	own := audit.WithActor(context.Background(), "system:reconciler")
	p, err := sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject).Create(person, resource.Project{Metadata: resource.Metadata{Name: "shop"}})
	if err != nil {
		t.Fatal(err)
	}
	envs := sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment)
	e, err := envs.Create(person, resource.Environment{Metadata: resource.Metadata{Name: "e", OwnerRefs: []resource.OwnerRef{{Kind: resource.KindProject, ID: p.Metadata.ID}}}})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 20 {
		ctx := own
		if i%5 == 4 {
			ctx = person
		}
		e.Status.Conditions = []resource.Condition{{Type: "Ready", Status: resource.ConditionTrue, Reason: fmt.Sprintf("R%d", i)}}
		if e, err = envs.Update(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	log := sqlite.NewActivity(db)
	env := resource.Scope{Kind: resource.KindEnvironment, ID: e.Metadata.ID}
	at := func(kind resource.Kind, id string) []resource.Scope { return []resource.Scope{{Kind: kind, ID: id}} }
	for _, c := range []struct {
		name  string
		at    []resource.Scope
		page  resource.Scope
		own   bool
		count int
	}{
		{"its page", at(resource.KindEnvironment, e.Metadata.ID), env, true, 21},
		{"its page without Serendip's", at(resource.KindEnvironment, e.Metadata.ID), env, false, 5},
		{"its Project's", at(resource.KindProject, p.Metadata.ID), at(resource.KindProject, p.Metadata.ID)[0], true, 6},
		{"the platform's", []resource.Scope{resource.RootScope}, resource.RootScope, true, 6},
		{"the platform's, for someone with a role on it alone", at(resource.KindEnvironment, e.Metadata.ID), resource.RootScope, true, 5},
		{"its page and its Project's", append(at(resource.KindEnvironment, e.Metadata.ID), at(resource.KindProject, p.Metadata.ID)...), env, true, 22},
	} {
		for _, limit := range []int{1, 7, 200} {
			got := pages(t, func(q audit.ActivityQuery) (audit.ActivityPage, error) { return log.PageScanning(person, q, 5) },
				audit.ActivityQuery{Scopes: c.at, Page: c.page, IncludeSerendip: c.own, Allow: all, Limit: limit}, nil)
			if len(got) != c.count || !slices.IsSortedFunc(got, func(a, b audit.Entry) int { return b.At.Compare(a.At) }) {
				t.Errorf("%s, %d a page: %d entries, want %d, newest first", c.name, limit, len(got), c.count)
			}
			if got := len(slices.DeleteFunc(got, func(e audit.Entry) bool { return !e.Own() })); !c.own && got != 0 {
				t.Errorf("%s: %d of Serendip's own", c.name, got)
			}
		}
	}
}

// Entries are found by ID, whatever the filter: found by kind, one look read
// every entry of that kind (T021).
func TestActivity_FiltersFindByID(t *testing.T) {
	db := openMigrated(t)
	for _, q := range []audit.ActivityQuery{{Kind: "Deployment"}, {Kind: "Deployment", ResourceID: "d"}, {Actor: "a", ActorType: "person", Interface: "mcp", Result: "done"}} {
		query, args := sqlite.ActivityEntriesSQL(q, `["x"]`)
		rows, err := db.Query(`EXPLAIN QUERY PLAN `+query, args...)
		if err != nil {
			t.Fatal(err)
		}
		plan := ""
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			plan += detail + "\n"
		}
		rows.Close()
		if !strings.Contains(plan, "sqlite_autoindex_audit_log_1 (id=?)") {
			t.Errorf("%+v: found by\n%s", q, plan)
		}
	}
}

// Where an entry is decided once its resource is gone, and when another has
// taken its ID since.
func TestActivity_Place(t *testing.T) {
	db := openMigrated(t)
	ctx := audit.WithActor(context.Background(), "person:ann")
	projects := sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject)
	apps := sqlite.NewStore[resource.ApplicationSpec, resource.ApplicationStatus](db, resource.KindApplication)
	log := sqlite.NewActivity(db)
	mk := func(name string) resource.Scope {
		p, err := projects.Create(ctx, resource.Project{Metadata: resource.Metadata{Name: name}})
		if err != nil {
			t.Fatal(err)
		}
		return resource.Scope{Kind: resource.KindProject, ID: p.Metadata.ID}
	}
	a, b := mk("a"), mk("b")
	app := func(at resource.Scope) {
		if _, err := apps.Create(ctx, resource.Application{Metadata: resource.Metadata{ID: "app-1", Name: "app", OwnerRefs: []resource.OwnerRef{{Kind: at.Kind, ID: at.ID}}}}); err != nil {
			t.Fatal(err)
		}
	}
	self := resource.Scope{Kind: resource.KindApplication, ID: "app-1"}
	// The entries about app-1, oldest first, by where they're decided.
	places := func() []string {
		var out []string
		for _, e := range pages(t, func(q audit.ActivityQuery) (audit.ActivityPage, error) { return log.Page(ctx, q) },
			audit.ActivityQuery{Scopes: []resource.Scope{self}, Kind: "Application", Allow: all}, nil) {
			out = append([]string{e.Place.String()}, out...)
		}
		return out
	}
	expect := func(when string, placeOf resource.Scope, want ...resource.Scope) {
		t.Helper()
		var names []string
		for _, w := range want {
			names = append(names, w.String())
		}
		if got := places(); !slices.Equal(got, names) {
			t.Errorf("%s: decided at %v, want %v", when, got, names)
		}
		if got, err := log.PlaceOf(ctx, self); err != nil || got != placeOf {
			t.Errorf("%s: the page is decided at %v (%v), want %v", when, got, err, placeOf)
		}
	}
	app(a)
	expect("there", self, self)
	if err := apps.Delete(storetest.Approved(ctx, resource.KindApplication, "app-1", false), "app-1", false); err != nil {
		t.Fatal(err)
	}
	expect("deleted", a, a, a)
	time.Sleep(2 * time.Millisecond) // the clock's grain, on Windows
	app(b)
	expect("its ID taken in b", self, a, a, self)
	if err := apps.Delete(storetest.Approved(ctx, resource.KindApplication, "app-1", false), "app-1", false); err != nil {
		t.Fatal(err)
	}
	if err := projects.Delete(storetest.Approved(ctx, resource.KindProject, a.ID, false), a.ID, false); err != nil {
		t.Fatal(err)
	}
	expect("a's owner gone too", b, resource.RootScope, resource.RootScope, b, b)
	if got, err := log.PlaceOf(ctx, resource.Scope{Kind: resource.KindProject, ID: "never"}); err != nil || got != resource.RootScope {
		t.Errorf("never there: %v %v", got, err)
	}
}

func TestActivity_Entry(t *testing.T) {
	db := openMigrated(t)
	ctx := audit.WithActor(context.Background(), "person:ann")
	log := sqlite.NewActivity(db)
	p, err := sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject).Create(ctx, resource.Project{Metadata: resource.Metadata{Name: "shop"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlite.RecordDenied(ctx, db, resource.KindProject, p.Metadata.ID, "deny: missing serendip/projects/write at Project/"+p.Metadata.ID); err != nil {
		t.Fatal(err)
	}
	// A conversation's row, an unfilled one and one without a readable time.
	if _, err := db.Exec(`INSERT INTO audit_log (id, actor, interface, kind, resource_id, at, verb, result, actor_type) VALUES
		('conv', 'x', 'http', 'IncidentMessage', 'm', '2026-01-01T00:00:00Z', 'create', 'done', 'person'),
		('old', 'x', 'http', 'Project', 'p', '2026-01-01T00:00:00Z', NULL, NULL, NULL),
		('undated', 'x', 'http', 'Project', 'p', 'yesterday', 'create', 'done', 'person')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO audit_scopes VALUES ('/', 0, 'yesterday', 'undated')`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"conv", "old", "none"} {
		if _, err := log.Entry(ctx, id); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s: %v, want not found", id, err)
		}
	}
	if pending, err := log.Pending(ctx); err != nil || !pending {
		t.Errorf("pending = %t, %v with an unfilled row", pending, err)
	}
	got := pages(t, func(q audit.ActivityQuery) (audit.ActivityPage, error) { return log.Page(ctx, q) },
		audit.ActivityQuery{Scopes: []resource.Scope{resource.RootScope}, Allow: all, Limit: 1}, nil)
	if len(got) != 3 {
		t.Fatalf("%d entries, want 3", len(got))
	}
	for _, e := range got {
		// The refusal's row doesn't hold the name; the resource does.
		if e.ID != "undated" && e.Name != "shop" {
			t.Errorf("%s %s: name %q", e.Verb, e.Result, e.Name)
		}
		one, err := log.Entry(ctx, e.ID)
		if err != nil || one.Name != e.Name || one.Place != e.Place || string(one.After) != string(e.After) {
			t.Errorf("entry %s alone: %+v, %v", e.ID, one, err)
		}
	}
}

// The log's own connection reads what's committed, writes nothing, and a read
// left open on it doesn't hold up a write.
func TestOpenReader(t *testing.T) {
	ctx := audit.WithActor(context.Background(), "person:ann")
	path := filepath.Join(t.TempDir(), "a store #1.db")
	if db, err := sqlite.OpenReader(ctx, path); err == nil {
		db.Close()
		t.Error("opened a store that isn't there")
	}
	db, err := sqlite.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	reader, err := sqlite.OpenReader(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if _, err := reader.Exec(`DELETE FROM audit_log`); err == nil {
		t.Error("the reading connection wrote")
	}
	projects := sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject)
	create := func(name string) {
		t.Helper()
		if _, err := projects.Create(ctx, resource.Project{Metadata: resource.Metadata{Name: name}}); err != nil {
			t.Fatal(err)
		}
	}
	create("one")
	create("two")
	rows, err := reader.Query(`SELECT id FROM audit_log`)
	if err != nil {
		t.Fatal(err)
	}
	rows.Next()
	wctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if _, err := projects.Create(wctx, resource.Project{Metadata: resource.Metadata{Name: "three"}}); err != nil {
		t.Errorf("a write during a read: %v", err)
	}
	rows.Close()
	p, err := sqlite.NewActivity(reader).Page(ctx, audit.ActivityQuery{Scopes: []resource.Scope{resource.RootScope}, Allow: all})
	if err != nil || len(p.Entries) != 3 {
		t.Errorf("%d entries, %v; want 3", len(p.Entries), err)
	}
}
