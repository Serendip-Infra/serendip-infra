package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/providers/identity/thunderid"
)

const (
	// identitySetupRecheck is how often what Serendip set up in the identity
	// provider is looked at again, identitySetupRetry how soon after a
	// failure.
	identitySetupRecheck = time.Hour
	identitySetupRetry   = time.Minute
	// identitySetupTimeout bounds one try: the foundations wait for it.
	identitySetupTimeout = 30 * time.Second
)

// identitySetup keeps what Serendip sets up in the identity provider for
// people and sign-in as it should be (spec 040 plan decision 2). A failure
// is logged and tried again: sign-in works without it, as it did before.
type identitySetup struct {
	// ensure puts it right, with an entry in Activity for each change.
	ensure func(ctx context.Context, issuer, organization string) error
	// organization names the organisation, "" when there's no one name.
	organization func(ctx context.Context) (string, error)
	now          func() time.Time

	mu   sync.Mutex
	next time.Time
}

// keep looks, when it's time to, and puts right what isn't.
func (s *identitySetup) keep(ctx context.Context, issuer string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.now().Before(s.next) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, identitySetupTimeout)
	defer cancel()
	organization, err := s.organization(ctx)
	if err == nil {
		err = s.ensure(ctx, issuer, organization)
	}
	if err != nil {
		s.next = s.now().Add(identitySetupRetry)
		log.Printf("serendipd: what people and sign-in need in the identity provider isn't all there, trying again in %s: %v", identitySetupRetry, err)
		return
	}
	s.next = s.now().Add(identitySetupRecheck)
}

func newIdentitySetup(db *sql.DB, ensure func(ctx context.Context, issuer, organization string, record thunderid.SetupRecorder) error) *identitySetup {
	record := func(ctx context.Context, what string, done bool) error {
		return sqlite.RecordIdentitySetup(audit.WithInterface(audit.WithActor(ctx, reconcile.ActorName), reconcile.InterfaceName), db, what, done)
	}
	orgs := sqlite.NewStore[resource.OrganizationSpec, resource.OrganizationStatus](db, resource.KindOrganization)
	return &identitySetup{now: time.Now,
		ensure: func(ctx context.Context, issuer, organization string) error {
			return ensure(ctx, issuer, organization, record)
		},
		organization: func(ctx context.Context) (string, error) {
			all, err := orgs.List(ctx, store.ListOptions{})
			if err != nil {
				return "", fmt.Errorf("read the organisation's name: %w", err)
			}
			// One organisation per install, for now: with none, or several
			// made through the API, the provider's keeps the name it has.
			if len(all) != 1 {
				return "", nil
			}
			return all[0].Metadata.Name, nil
		},
	}
}
