package main

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/registry"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/profiles"
)

// wiredProviders are the providers this composition root wires for each
// required capability (wiring.go, networking.go). The catalogue marks
// exactly these as built: TestCatalogueMatchesWiring keeps the two in step
// (spec 033 plan decision 6).
var wiredProviders = map[string][]string{
	capCompute:     {"k3s"},
	capNetworking:  {"cilium", "external"},
	capStorage:     {"local-path"},
	capSecrets:     {"openbao"},
	capGateway:     {"kgateway"},
	capAppPlatform: {"openchoreo"},
	capIdentity:    {"thunderid"},
}

// seedCatalogue writes profiles' catalogue into the provider registry,
// audited as serendipd at startup. Idempotent: an unchanged catalogue
// writes nothing.
func seedCatalogue(ctx context.Context, db *sql.DB, bus event.Bus) error {
	c, err := profiles.Catalogue()
	if err != nil {
		return err
	}
	ctx = audit.WithInterface(audit.WithActor(ctx, "serendipd"), "bootstrap")
	caps := sqlite.NewStore[resource.CapabilitySpec, resource.CapabilityStatus](db, resource.KindCapability).SetBus(bus)
	provs := sqlite.NewStore[resource.ProviderSpec, resource.ProviderStatus](db, resource.KindProvider).SetBus(bus)
	if err := registry.Seed(ctx, caps, provs, c); err != nil {
		return fmt.Errorf("seed the capability catalogue: %w", err)
	}
	return nil
}
