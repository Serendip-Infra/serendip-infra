package sqlite_test

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

func TestPlatformNames(t *testing.T) {
	ctx := context.Background()
	db := openMigrated(t)
	comps := sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent)
	add := func(name string) string {
		t.Helper()
		c, err := comps.Create(ctx, resource.Component{Metadata: resource.Metadata{Name: name}})
		if err != nil {
			t.Fatal(err)
		}
		return c.Metadata.ID
	}
	names, err := sqlite.LoadPlatformNames(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	valid := regexp.MustCompile(`^[a-z][a-z0-9-]*[a-z0-9]-[0-9a-f]{4,}$|^[a-z]-[0-9a-f]{4,}$`)
	seen := map[string]bool{}
	for own, want := range map[string]string{
		"web": "web-", "openritidemo": "openritidemo-", "a-very-long-service-name": "a-very-long-serv-",
		"abcdefghijklmno-pq": "abcdefghijklmno-", "3scale": "app-3scale-", "My App": "my-app-", "...": "app-",
	} {
		id := add(own)
		if err := names.Give(ctx, id, "app", 21); err != nil {
			t.Fatal(err)
		}
		got := names.Of(id)
		if !strings.HasPrefix(got, want) || len(got) != len(want)+4 || len(got) > 21 || !valid.MatchString(got) || seen[got] {
			t.Errorf("%q is named %q, want %s and a code", own, got, want)
		}
		seen[got] = true
	}

	// Two of one name differ, and a rename, a second asking or a restart changes nothing.
	a, b := add("shop"), add("shop")
	for _, id := range []string{a, b, a} {
		if err := names.Give(ctx, id, "app", 21); err != nil {
			t.Fatal(err)
		}
	}
	first := names.Of(a)
	if first == names.Of(b) {
		t.Errorf("both are %s", first)
	}
	c, _ := comps.Get(ctx, a)
	c.Metadata.Name = "store"
	if _, err := comps.Update(ctx, c); err != nil {
		t.Fatal(err)
	}
	if again, err := sqlite.LoadPlatformNames(ctx, db); err != nil || again.Give(ctx, a, "app", 21) != nil || again.Of(a) != first {
		t.Errorf("after a rename and a restart: %v, %v", again.Of(a), err)
	}
	// It outlives its resource: the clean-up needs it, and nobody else gets it.
	var in store.ApprovalIntent
	in.Approval.Spec.Action = resource.ApprovalAction{Verb: "delete", Target: resource.Scope{Kind: resource.KindComponent, ID: a}}
	in.Approval.Status.Phase = resource.ApprovalApproved
	if err := comps.Delete(store.WithApproval(ctx, in), a, false); err != nil {
		t.Fatal(err)
	}
	if names.Of(a) != first {
		t.Error("a deleted resource lost its name")
	}

	// A code that's taken makes the next one longer.
	d := add("twin")
	probe, err := sqlite.LoadPlatformNames(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if err := probe.Give(ctx, d, "app", 21); err != nil {
		t.Fatal(err)
	}
	code := strings.TrimPrefix(probe.Of(d), "twin-")
	if _, err := db.ExecContext(ctx, `UPDATE platform_name SET resource_id = 'other' WHERE resource_id = ?`, d); err != nil {
		t.Fatal(err)
	}
	if err := names.Give(ctx, d, "app", 21); err != nil || !strings.HasPrefix(names.Of(d), "twin-"+code) || len(names.Of(d)) != len("twin-")+5 {
		t.Errorf("with %s taken: %q, %v", code, names.Of(d), err)
	}

	// One that's gone, or from before names were given, stays without.
	old := add("old")
	if _, err := db.ExecContext(ctx, `INSERT INTO platform_name (resource_id, name) VALUES (?, '')`, old); err != nil {
		t.Fatal(err)
	}
	if names, err = sqlite.LoadPlatformNames(ctx, db); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{old, "no-such-id"} {
		if err := names.Give(ctx, id, "app", 21); err != nil || names.Of(id) != "" {
			t.Errorf("%s: %q, %v; want none", id, names.Of(id), err)
		}
	}
}

// A name stored by a write that looked failed is found, not given twice.
func TestPlatformNames_StoredButNotKnown(t *testing.T) {
	ctx := context.Background()
	db := openMigrated(t)
	c, err := sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent).
		Create(ctx, resource.Component{Metadata: resource.Metadata{Name: "web"}})
	if err != nil {
		t.Fatal(err)
	}
	behind, err := sqlite.LoadPlatformNames(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	names, _ := sqlite.LoadPlatformNames(ctx, db)
	id := c.Metadata.ID
	if err := names.Give(ctx, id, "app", 21); err != nil {
		t.Fatal(err)
	}
	if err := behind.Give(ctx, id, "app", 21); err != nil || behind.Of(id) != names.Of(id) || names.Of(id) == "" {
		t.Errorf("%q, %v; want %q", behind.Of(id), err, names.Of(id))
	}
}

// What ran before migration 0023 never gets a new name: that would start a
// second copy beside it.
func TestPlatformNames_OldAppsKeepTheirs(t *testing.T) {
	ctx := context.Background()
	db := openMigrated(t)
	var old []string
	add := func(id string, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		old = append(old, id)
	}
	meta := resource.Metadata{Name: "old"}
	a, err := sqlite.NewStore[resource.ApplicationSpec, resource.ApplicationStatus](db, resource.KindApplication).Create(ctx, resource.Application{Metadata: meta})
	add(a.Metadata.ID, err)
	c, err := sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent).Create(ctx, resource.Component{Metadata: meta})
	add(c.Metadata.ID, err)
	e, err := sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment).Create(ctx, resource.Environment{Metadata: meta})
	add(e.Metadata.ID, err)
	for _, q := range []string{`DROP TABLE platform_name`, `DELETE FROM schema_migrations WHERE version = 23`} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	names, err := sqlite.LoadPlatformNames(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range old {
		if err := names.Give(ctx, id, "app", 21); err != nil || names.Of(id) != "" {
			t.Errorf("%s got %q, %v", id, names.Of(id), err)
		}
	}
}
