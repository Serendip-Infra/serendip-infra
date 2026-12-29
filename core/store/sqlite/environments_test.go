package sqlite_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/core/store/storetest"
)

func TestEnvironmentDeleteGuard(t *testing.T) {
	ctx := context.Background()
	_, db := newTestStoreAndDB(t)
	projects := sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject)
	envs := sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment)
	p, err := projects.Create(ctx, resource.Project{Metadata: resource.Metadata{Name: "shop"}})
	if err != nil {
		t.Fatal(err)
	}
	id := map[string]string{}
	for _, name := range []string{"start", "dev", "qa", "prod"} {
		e, err := envs.Create(ctx, resource.Environment{Metadata: resource.Metadata{Name: name, OwnerRefs: []resource.OwnerRef{{Kind: resource.KindProject, ID: p.Metadata.ID}}}})
		if err != nil {
			t.Fatal(err)
		}
		id[name] = e.Metadata.ID
	}
	p.Spec.Pipeline.Paths = []resource.PromotionPath{{From: id["start"], To: []string{id["dev"]}}, {From: id["dev"], To: []string{id["prod"], id["qa"]}}}
	if p, err = projects.Update(ctx, p); err != nil {
		t.Fatal(err)
	}
	del := func(kind resource.Kind, target string) error {
		return sqlite.NewStore[json.RawMessage, json.RawMessage](db, kind).SetDeleteGuard(map[resource.Kind]sqlite.DeleteGuard{resource.KindEnvironment: sqlite.EnvironmentDeleteGuard}[kind]).
			Delete(storetest.Approved(ctx, kind, target, true), target, true)
	}
	// The order still names start when dev's delete comes: nothing has
	// taken it out yet.
	if err := del(resource.KindEnvironment, id["start"]); err != nil {
		t.Errorf("the first, before one = %v", err)
	}
	if err := del(resource.KindEnvironment, id["dev"]); !errors.Is(err, store.ErrInUse) {
		t.Errorf("the first, before two = %v, want ErrInUse", err)
	}
	if err := del(resource.KindEnvironment, id["qa"]); err != nil {
		t.Errorf("one of the two = %v", err)
	}
	// The Project takes its Environments with it, whatever their order.
	if err := del(resource.KindProject, p.Metadata.ID); err != nil {
		t.Errorf("the Project = %v", err)
	}
}
