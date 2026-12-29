package main

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// newPersonAccess reads who is blocked or was signed out everywhere (spec 040
// plan decision 4), and has the identity provider follow. It fails when that
// can't be read: serendipd lets nobody in without knowing.
func newPersonAccess(ctx context.Context, db *sql.DB, bus event.Bus, engine *reconcile.Engine, sign reconcile.SignInEnder) (*identity.Access, error) {
	people := sqlite.NewStore[resource.PersonAccessSpec, resource.PersonAccessStatus](db, resource.KindPersonAccess).SetBus(bus)
	all, err := people.List(ctx, store.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("read who is blocked: %w", err)
	}
	access := identity.NewAccess(true) // ThunderID's tokens carry the stamp
	for _, pa := range all {
		access.Set(pa.Metadata.ID, reconcile.AccessStateOf(pa))
	}
	engine.Register(resource.KindPersonAccess, reconcile.NewPersonAccessReconciler(people, access, sign), lister(people, resource.KindPersonAccess))
	return access, nil
}
