package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/providers/identity/thunderid"
)

// It looks at the start and each hour, sooner after a failure, and what it
// changes is in Activity.
func TestIdentitySetup(t *testing.T) {
	db, _ := openStore(t)
	var asked []string
	var fails error
	s := newIdentitySetup(db, func(ctx context.Context, issuer string, want thunderid.SetupWanted, record thunderid.SetupRecorder) error {
		asked = append(asked, strings.TrimSuffix(issuer+" "+want.Organization+" "+want.Links.TermsURL, " "))
		if fails != nil {
			return errors.Join(fails, record(ctx, "a flow", false))
		}
		return nil
	})
	now := time.Unix(1_800_000_000, 0)
	s.now = func() time.Time { return now }
	step := func(what string, wait time.Duration, want ...string) {
		t.Helper()
		now, asked = now.Add(wait), nil
		s.keep(t.Context(), "iss")
		if !slices.Equal(asked, want) {
			t.Errorf("%s: asked %q, want %q", what, asked, want)
		}
	}
	fails = errors.New("down")
	step("down", 0, "iss ")
	step("too soon", identitySetupRetry-1)
	fails = nil
	step("up again", 1, "iss ")
	step("within the hour", identitySetupRecheck-1)
	rows, err := sqlite.AuditRowsFor(t.Context(), db, string(audit.KindIdentitySetup), "platform", time.Time{}, time.Time{}, 0)
	if err != nil || len(rows) != 1 || rows[0].Actor != reconcile.ActorName || string(rows[0].After) != `{"state":"being changed","what":"a flow"}` {
		t.Errorf("rows = %+v, %v", rows, err)
	}

	// The organisation's name goes along, while there's just one.
	orgs := sqlite.NewStore[resource.OrganizationSpec, resource.OrganizationStatus](db, resource.KindOrganization)
	for _, name := range []string{"acme", "other"} {
		org := resource.Organization{}
		org.Metadata.Name = name
		if _, err := orgs.Create(t.Context(), org); err != nil {
			t.Fatal(err)
		}
		want := "iss acme"
		if name == "other" {
			want = "iss "
		}
		step("with "+name, identitySetupRecheck, want)
	}
}

// The hourly look and the reconciler write the same links, one at a time.
func TestSignInPage(t *testing.T) {
	db, _ := openStore(t)
	links := resource.SignInSettingsSpec{TermsURL: "https://example.com/t"}
	settings := sqlite.NewStore[resource.SignInSettingsSpec, resource.SignInSettingsStatus](db, resource.KindSignInSettings)
	if _, err := settings.Create(t.Context(), resource.SignInSettings{Metadata: resource.Metadata{Name: "signin", Kind: resource.KindSignInSettings}, Spec: links}); err != nil {
		t.Fatal(err)
	}
	var page *signInPage
	issuer, shown := "", 0
	s := newIdentitySetup(db, func(ctx context.Context, _ string, want thunderid.SetupWanted, _ thunderid.SetupRecorder) error {
		if want.Links != links {
			t.Errorf("the keeper has %+v", want.Links)
		}
		if _, err := page.ShowLinks(ctx, links); !errors.Is(err, reconcile.ErrProviderNotReady) || shown != 0 {
			t.Errorf("written beside the keeper: %v", err)
		}
		return nil
	})
	page = newSignInPage(db, s, func() string { return issuer }, func(_ context.Context, iss string, got resource.SignInSettingsSpec, _ thunderid.SetupRecorder) (bool, error) {
		shown++
		return iss == "iss" && got == links, nil
	})
	if _, err := page.ShowLinks(t.Context(), links); !errors.Is(err, reconcile.ErrProviderNotReady) || shown != 0 {
		t.Errorf("before the provider is there: %v", err)
	}
	issuer = "iss"
	s.keep(t.Context(), "iss")
	if ok, err := page.ShowLinks(t.Context(), links); !ok || err != nil || shown != 1 {
		t.Errorf("%v, %v", ok, err)
	}
}
