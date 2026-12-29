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
	ensure func(ctx context.Context, issuer string, want thunderid.SetupWanted) error
	// want reads what of it is chosen in Serendip.
	want func(ctx context.Context) (thunderid.SetupWanted, error)
	now  func() time.Time

	// mu is held from reading what's chosen until it's written, or links set
	// meanwhile could be undone.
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
	want, err := s.want(ctx)
	if err == nil {
		err = s.ensure(ctx, issuer, want)
	}
	if err != nil {
		s.next = s.now().Add(identitySetupRetry)
		log.Printf("serendipd: what people and sign-in need in the identity provider isn't all there, trying again in %s: %v", identitySetupRetry, err)
		return
	}
	s.next = s.now().Add(identitySetupRecheck)
}

// signInPage gives the sign-in page the links set in Serendip.
type signInPage struct {
	setup *identitySetup
	// issuer is the provider's current one, "" while it's being set up.
	issuer func() string
	show   func(ctx context.Context, issuer string, links resource.SignInSettingsSpec, record thunderid.SetupRecorder) (bool, error)
	record thunderid.SetupRecorder
}

var _ reconcile.SignInPage = (*signInPage)(nil)

func (p *signInPage) ShowLinks(ctx context.Context, links resource.SignInSettingsSpec) (bool, error) {
	issuer := p.issuer()
	if issuer == "" || !p.setup.mu.TryLock() { // the reconciler doesn't wait for the hourly look
		return false, reconcile.ErrProviderNotReady
	}
	defer p.setup.mu.Unlock()
	return p.show(ctx, issuer, links, p.record)
}

func newSignInPage(db *sql.DB, setup *identitySetup, issuer func() string, show func(ctx context.Context, issuer string, links resource.SignInSettingsSpec, record thunderid.SetupRecorder) (bool, error)) *signInPage {
	return &signInPage{setup: setup, issuer: issuer, show: show, record: recordIdentitySetup(db)}
}

func recordIdentitySetup(db *sql.DB) thunderid.SetupRecorder {
	return func(ctx context.Context, what string, done bool) error {
		return sqlite.RecordIdentitySetup(audit.WithInterface(audit.WithActor(ctx, reconcile.ActorName), reconcile.InterfaceName), db, what, done)
	}
}

func newIdentitySetup(db *sql.DB, ensure func(ctx context.Context, issuer string, want thunderid.SetupWanted, record thunderid.SetupRecorder) error) *identitySetup {
	record := recordIdentitySetup(db)
	settings := sqlite.NewStore[resource.SignInSettingsSpec, resource.SignInSettingsStatus](db, resource.KindSignInSettings)
	orgs := sqlite.NewStore[resource.OrganizationSpec, resource.OrganizationStatus](db, resource.KindOrganization)
	return &identitySetup{now: time.Now,
		ensure: func(ctx context.Context, issuer string, want thunderid.SetupWanted) error {
			return ensure(ctx, issuer, want, record)
		},
		want: func(ctx context.Context) (want thunderid.SetupWanted, err error) {
			links, err := settings.List(ctx, store.ListOptions{})
			if err != nil {
				return want, fmt.Errorf("read the sign-in page's links: %w", err)
			}
			if len(links) > 0 {
				want.Links = links[0].Spec
			}
			all, err := orgs.List(ctx, store.ListOptions{})
			if err != nil {
				return want, fmt.Errorf("read the organisation's name: %w", err)
			}
			// One organisation per install, for now: with none, or several
			// made through the API, the provider's keeps the name it has.
			if len(all) == 1 {
				want.Organization = all[0].Metadata.Name
			}
			return want, nil
		},
	}
}
