package sqlite_test

import (
	"context"
	"os"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Only what Serendip wrote itself is reworded.
func TestMigration0031_RewordsItsOwnDescriptions(t *testing.T) {
	db := openMigrated(t)
	ctx := context.Background()
	s := sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](db, resource.KindRoleAssignment)
	script, err := os.ReadFile("migrations/0031_plain_descriptions.sql")
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for i, before := range []string{"bootstrap administrator (spec 017)", "the node's own agent (spec 031); written with its credential", "migrated from unscoped API key (spec 017)", "my own agent (spec 031); written by me"} {
		a, err := s.Create(ctx, resource.RoleAssignment{Metadata: resource.Metadata{Name: string(rune('a' + i))},
			Spec: resource.RoleAssignmentSpec{Principal: resource.PrincipalRef{Type: resource.PrincipalPerson, ID: string(rune('a' + i))}, RoleDefinitionID: "r", Description: before}})
		if err != nil {
			t.Fatal(err)
		}
		ids[a.Metadata.ID] = []string{"the first administrator, from the setup", "the node's own agent; written with its credential", "an API key from before keys had roles", before}[i]
	}
	if _, err := db.ExecContext(ctx, string(script)); err != nil {
		t.Fatal(err)
	}
	for id, want := range ids {
		if a, err := s.Get(ctx, id); err != nil || a.Spec.Description != want {
			t.Errorf("%q, %v; want %q", a.Spec.Description, err, want)
		}
	}
}
