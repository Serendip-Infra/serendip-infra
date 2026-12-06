package sqlite_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// T021: ResourcesExisting answers for many IDs, across batches, only for
// the kind asked.
func TestResourcesExisting(t *testing.T) {
	db := openMigrated(t)
	ctx := context.Background()
	projects := sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject)
	var ids []string
	for i := range 3 {
		p, err := projects.Create(ctx, resource.Project{Metadata: resource.Metadata{Name: fmt.Sprintf("p%d", i)}})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, p.Metadata.ID)
	}
	// Over one batch of 500, with the stored IDs at both ends.
	ask := []string{ids[0]}
	for i := range 600 {
		ask = append(ask, fmt.Sprintf("gone-%d", i))
	}
	ask = append(ask, ids[1], ids[2])
	got, err := sqlite.ResourcesExisting(ctx, db, resource.KindProject, ask)
	if err != nil || len(got) != 3 || !got[ids[0]] || !got[ids[1]] || !got[ids[2]] {
		t.Fatalf("ResourcesExisting = %v, %v; want the 3 Projects", got, err)
	}
	if got, err := sqlite.ResourcesExisting(ctx, db, resource.KindApplication, ids); err != nil || len(got) != 0 {
		t.Fatalf("another kind = %v, %v; want none", got, err)
	}
	if got, err := sqlite.ResourcesExisting(ctx, db, resource.KindProject, nil); err != nil || len(got) != 0 {
		t.Fatalf("no IDs = %v, %v", got, err)
	}
}
