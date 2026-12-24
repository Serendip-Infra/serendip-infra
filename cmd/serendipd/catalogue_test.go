package main

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/profiles"
)

// The catalogue says built for exactly the providers serendipd wires.
func TestCatalogueMatchesWiring(t *testing.T) {
	c, err := profiles.Catalogue()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, cc := range c.Capabilities {
		seen[cc.Name] = true
		var built []string
		for _, p := range cc.Providers {
			if p.Availability == resource.AvailabilityBuilt {
				built = append(built, p.Name)
			}
		}
		want := slices.Clone(wiredProviders[cc.Name])
		slices.Sort(built)
		slices.Sort(want)
		if !slices.Equal(built, want) {
			t.Errorf("%s: the catalogue says %v are built; serendipd wires %v", cc.Name, built, want)
		}
	}
	for name := range wiredProviders {
		if !seen[name] {
			t.Errorf("serendipd wires %s, which the catalogue doesn't list", name)
		}
	}
}

func TestSeedCatalogue_TwiceWritesOnce(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	bus := event.NewInProcessBus()
	for i := 0; i < 2; i++ {
		if err := seedCatalogue(ctx, db, bus); err != nil {
			t.Fatal(err)
		}
	}
	caps, err := sqlite.NewStore[resource.CapabilitySpec, resource.CapabilityStatus](db, resource.KindCapability).List(ctx, store.ListOptions{})
	if err != nil || len(caps) != len(wiredProviders) {
		t.Fatalf("capabilities = %d, %v; want %d", len(caps), err, len(wiredProviders))
	}
	for _, c := range caps {
		if c.Metadata.ResourceVersion != 1 {
			t.Errorf("%s written %d times", c.Metadata.Name, c.Metadata.ResourceVersion)
		}
	}
}
