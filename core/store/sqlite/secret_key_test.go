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

func secretIn(kind resource.Kind, owner, name string) resource.Secret {
	m := resource.Metadata{Name: name}
	if owner != "" {
		m.OwnerRefs = []resource.OwnerRef{{Kind: kind, ID: owner}}
	}
	return resource.Secret{Metadata: m, Spec: resource.SecretSpec{Path: "p"}}
}

// A store from before 0027 holding two Secrets of one name: the start works,
// the oldest is keyed, the other is named in a note and stays writable, and
// no third can be made (RP-360).
func TestMigration0027_SecretNamesUnique(t *testing.T) {
	ctx := context.Background()
	_, db := newTestStoreAndDB(t)
	plain := sqlite.NewStore[resource.SecretSpec, resource.SecretStatus](db, resource.KindSecret)
	var made []resource.Secret
	for _, s := range []resource.Secret{
		secretIn(resource.KindProject, "p1", "db"), secretIn(resource.KindProject, "p1", "db"),
		secretIn(resource.KindProject, "p2", "db"), secretIn("", "", "db"),
	} {
		r, err := plain.Create(ctx, s)
		if err != nil {
			t.Fatal(err)
		}
		made = append(made, r)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM schema_migrations WHERE version = 27`); err != nil {
		t.Fatal(err)
	}
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatalf("Migrate() = %v", err)
	}
	for i, want := range []string{"p1/db", "", "p2/db", "/db"} {
		var key string
		if err := db.QueryRow(`SELECT COALESCE(unique_key, '') FROM resources WHERE id = ?`, made[i].Metadata.ID).Scan(&key); err != nil {
			t.Fatal(err)
		}
		if key != want {
			t.Errorf("key of Secret %d = %q, want %q", i, key, want)
		}
		if want != "" && resource.SecretKey(made[i]) != want {
			t.Errorf("SecretKey of Secret %d = %q, want the migration's %q", i, resource.SecretKey(made[i]), want)
		}
	}
	var note string
	if err := db.QueryRow(`SELECT note FROM migration_notes WHERE migration = 27`).Scan(&note); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(note, made[0].Metadata.ID) || !strings.Contains(note, made[1].Metadata.ID) {
		t.Errorf("note = %q, want both IDs", note)
	}

	keyed := sqlite.NewStore[resource.SecretSpec, resource.SecretStatus](db, resource.KindSecret).SetResourceUniqueKey(resource.SecretKey)
	dup, err := keyed.Get(ctx, made[1].Metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := keyed.Update(ctx, dup); err != nil {
		t.Errorf("updating the older duplicate: %v", err)
	}
	for _, s := range []resource.Secret{secretIn(resource.KindProject, "p1", "db"), secretIn("", "", "db")} {
		if _, err := keyed.Create(ctx, s); !errors.Is(err, store.ErrDuplicate) {
			t.Errorf("another db: %v, want ErrDuplicate", err)
		}
	}
}
