package sqlite_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

func componentIn(app, name string) resource.Component {
	m := resource.Metadata{Name: name}
	if app != "" {
		m.OwnerRefs = []resource.OwnerRef{{Kind: resource.KindApplication, ID: app}}
	}
	return resource.Component{Metadata: m, Spec: resource.ComponentSpec{Image: "nginx"}}
}

// A Component's name is unique within its Application (bug #399): the
// store refuses a second one, whatever the API checked first.
func TestComponentKey_NameUniqueInApplication(t *testing.T) {
	ctx := context.Background()
	_, db := newTestStoreAndDB(t)
	s := sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent).
		SetResourceUniqueKey(resource.ComponentKey)

	web, err := s.Create(ctx, componentIn("app-1", "web"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, componentIn("app-1", "web")); !errors.Is(err, store.ErrDuplicate) {
		t.Errorf("a second web in app-1: %v, want ErrDuplicate", err)
	}
	if _, err := s.Create(ctx, componentIn("app-2", "web")); err != nil {
		t.Errorf("web in another Application: %v", err)
	}
	api, err := s.Create(ctx, componentIn("app-1", "api"))
	if err != nil {
		t.Fatal(err)
	}
	// Renaming onto a taken name is refused; renaming away frees it.
	api.Metadata.Name = "web"
	if _, err := s.Update(ctx, api); !errors.Is(err, store.ErrDuplicate) {
		t.Errorf("renaming api to web: %v, want ErrDuplicate", err)
	}
	web.Metadata.Name = "front"
	if _, err := s.Update(ctx, web); err != nil {
		t.Fatalf("renaming web to front: %v", err)
	}
	if _, err := s.Create(ctx, componentIn("app-1", "web")); err != nil {
		t.Errorf("web after the rename: %v", err)
	}
	// A status write through a store without the key keeps the key.
	plain := sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent)
	got, err := plain.Get(ctx, web.Metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plain.Update(ctx, got); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, componentIn("app-1", "front")); !errors.Is(err, store.ErrDuplicate) {
		t.Errorf("front after a keyless update: %v, want ErrDuplicate", err)
	}
	if got := resource.ComponentKey(componentIn("", "web")); got != "" {
		t.Errorf("ComponentKey without an Application = %q, want none", got)
	}
}

// A store from before 0010 holding duplicate names: only the oldest of
// each is keyed, and each other one gets a note naming both.
func TestMigration0010_KeysOnlyTheOldest(t *testing.T) {
	ctx := context.Background()
	_, db := newTestStoreAndDB(t)
	plain := sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent)
	var ids []string
	for _, c := range []resource.Component{componentIn("app-1", "web"), componentIn("app-1", "web"), componentIn("app-2", "web"), componentIn("", "loose")} {
		r, err := plain.Create(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.Metadata.ID)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM schema_migrations WHERE version = 10`); err != nil {
		t.Fatal(err)
	}
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatalf("Migrate() = %v", err)
	}

	keys := map[string]string{}
	rows, err := db.Query(`SELECT id, COALESCE(unique_key, '') FROM resources WHERE kind = 'Component'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id, key string
		if err := rows.Scan(&id, &key); err != nil {
			t.Fatal(err)
		}
		keys[id] = key
	}
	rows.Close()
	want := map[string]string{ids[0]: "app-1/web", ids[1]: "", ids[2]: "app-2/web", ids[3]: ""}
	for id, k := range want {
		if keys[id] != k {
			t.Errorf("unique_key of %s = %q, want %q", id, keys[id], k)
		}
	}

	var notes []string
	nrows, err := db.Query(`SELECT note FROM migration_notes WHERE migration = 10`)
	if err != nil {
		t.Fatal(err)
	}
	for nrows.Next() {
		var n string
		if err := nrows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		notes = append(notes, n)
	}
	nrows.Close()
	if len(notes) != 1 || !strings.Contains(notes[0], ids[1]) || !strings.Contains(notes[0], ids[0]) {
		t.Errorf("notes = %q, want one naming %s as a duplicate of %s", notes, ids[1], ids[0])
	}

	// The unkeyed duplicate stays writable, and the key now holds.
	keyed := sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent).
		SetResourceUniqueKey(resource.ComponentKey)
	dup, err := keyed.Get(ctx, ids[1])
	if err != nil {
		t.Fatal(err)
	}
	dup.Spec.Image = "nginx:2"
	if _, err := keyed.Update(ctx, dup); err != nil {
		t.Errorf("updating the unkeyed duplicate: %v", err)
	}
	if _, err := keyed.Create(ctx, componentIn("app-1", "web")); !errors.Is(err, store.ErrDuplicate) {
		t.Errorf("a new web in app-1: %v, want ErrDuplicate", err)
	}
	// Renamed to a free name, the duplicate gets its key, so the store
	// protects the new name too.
	dup, err = keyed.Get(ctx, ids[1])
	if err != nil {
		t.Fatal(err)
	}
	dup.Metadata.Name = "web-old"
	if _, err := keyed.Update(ctx, dup); err != nil {
		t.Fatalf("renaming the duplicate: %v", err)
	}
	if _, err := keyed.Create(ctx, componentIn("app-1", "web-old")); !errors.Is(err, store.ErrDuplicate) {
		t.Errorf("web-old after the rename: %v, want ErrDuplicate", err)
	}
}
