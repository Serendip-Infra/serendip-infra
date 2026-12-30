package reconcile_test

import (
	"context"
	"errors"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

type fakeSignInPage struct {
	asked []resource.SignInSettingsSpec
	own   bool
	err   error
}

func (p *fakeSignInPage) ShowLinks(_ context.Context, links resource.SignInSettingsSpec) (bool, error) {
	p.asked = append(p.asked, links)
	return !p.own && p.err == nil, p.err
}

func TestSignInSettings(t *testing.T) {
	ctx := t.Context()
	settings := sqlite.NewStore[resource.SignInSettingsSpec, resource.SignInSettingsStatus](accessDB(t), resource.KindSignInSettings)
	links := resource.SignInSettingsSpec{PrivacyURL: "https://example.com/p"}
	s, err := settings.Create(ctx, resource.SignInSettings{Metadata: resource.Metadata{Name: "signin", Kind: resource.KindSignInSettings}, Spec: links})
	if err != nil {
		t.Fatal(err)
	}
	page := &fakeSignInPage{}
	r := reconcile.NewSignInSettingsReconciler(settings, page)
	for _, step := range []struct {
		name    string
		spec    resource.SignInSettingsSpec
		own     bool
		err     error
		reason  string
		status  resource.ConditionStatus
		retries bool
		asks    int
	}{
		{"not ready", links, false, reconcile.ErrProviderNotReady, reconcile.ReasonProviderNotReady, resource.ConditionFalse, true, 1},
		{"still not", links, false, errors.New("down"), reconcile.ReasonProviderNotReady, resource.ConditionFalse, true, 1},
		{"ready", links, false, nil, reconcile.ReasonSignInLinksShown, resource.ConditionTrue, false, 1},
		{"again", links, false, nil, reconcile.ReasonSignInLinksShown, resource.ConditionTrue, false, 0},
		{"changed, on a page of their own", resource.SignInSettingsSpec{TermsURL: "https://example.com/t"}, true, nil, reconcile.ReasonSignInLinksOwnPage, resource.ConditionFalse, false, 1},
		{"cleared", resource.SignInSettingsSpec{}, false, nil, reconcile.ReasonSignInLinksNone, resource.ConditionTrue, false, 1},
		{"another provider", links, false, identity.ErrUnsupported, reconcile.ReasonSignInLinksNotSupported, resource.ConditionFalse, false, 1},
	} {
		t.Run(step.name, func(t *testing.T) {
			if s, err = settings.Get(ctx, s.Metadata.ID); err != nil {
				t.Fatal(err)
			}
			if s.Spec != step.spec {
				s.Spec = step.spec
				if s, err = settings.Update(ctx, s); err != nil {
					t.Fatal(err)
				}
			}
			page.own, page.err, page.asked = step.own, step.err, nil
			before := s.Metadata.ResourceVersion
			err := r.Reconcile(ctx, graph.ResourceRef{Kind: resource.KindSignInSettings, ID: s.Metadata.ID})
			var again reconcile.RequeueAfter
			if errors.As(err, &again) != step.retries || (err != nil && !step.retries) {
				t.Errorf("answered %v", err)
			}
			if s, err = settings.Get(ctx, s.Metadata.ID); err != nil {
				t.Fatal(err)
			}
			c := s.Status.Conditions
			if len(c) != 1 || c[0].Type != resource.SignInLinksShown || c[0].Reason != step.reason || c[0].Status != step.status || s.Status.Observed != step.spec {
				t.Errorf("status = %+v", s.Status)
			}
			if len(page.asked) != step.asks || (step.asks > 0 && page.asked[0] != step.spec) {
				t.Errorf("asked for %+v", page.asked)
			}
			if (step.name == "again" || step.name == "still not") && s.Metadata.ResourceVersion != before {
				t.Error("wrote with nothing new")
			}
		})
	}

	// Changed and changed back before the reconciler looked: the page may
	// have been given what was there in between.
	page.err, page.asked = nil, nil
	for _, spec := range []resource.SignInSettingsSpec{{}, links} {
		s.Spec = spec
		if s, err = settings.Update(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Reconcile(ctx, graph.ResourceRef{Kind: resource.KindSignInSettings, ID: s.Metadata.ID}); err != nil || len(page.asked) != 1 {
		t.Errorf("changed back: %v, asked for %+v", err, page.asked)
	}
	if err := r.Reconcile(ctx, graph.ResourceRef{Kind: resource.KindSignInSettings, ID: "gone"}); err != nil {
		t.Errorf("gone: %v", err)
	}
}
