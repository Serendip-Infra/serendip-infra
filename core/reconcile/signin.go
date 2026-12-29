package reconcile

import (
	"context"
	"errors"
	"fmt"
	"log"
	"reflect"
	"slices"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// signInPageRecheck is how often the provider is asked again whether its page
// has the links.
const signInPageRecheck = time.Hour

// SignInPage is the identity provider's sign-in page (spec 040 plan decision
// 10).
type SignInPage interface {
	// ShowLinks has the page link to exactly these, and answers false when
	// people sign in through a page of the operator's own, which is left as
	// it is. identity.ErrUnsupported says that the provider's page can't be
	// changed from here.
	ShowLinks(ctx context.Context, links resource.SignInSettingsSpec) (shown bool, err error)
}

// Reasons on SignInLinksShown.
const (
	ReasonSignInLinksShown        = "Shown"
	ReasonSignInLinksNone         = "NoLinks"
	ReasonSignInLinksOwnPage      = "OwnSignInPage"
	ReasonSignInLinksNotSupported = "NotSupported"
)

// SignInSettingsStore keeps the SignInSettings resource.
type SignInSettingsStore = store.Store[resource.SignInSettingsSpec, resource.SignInSettingsStatus]

// SignInSettingsReconciler has the sign-in page show the privacy and terms
// links that are set, and none that aren't.
type SignInSettingsReconciler struct {
	store   SignInSettingsStore
	page    SignInPage
	now     func() time.Time
	checked time.Time // when the page was last seen as it should be
	// version is the settings' then. Links changed and changed back have
	// another, and the page may have been given the ones in between.
	version int64
}

func NewSignInSettingsReconciler(s SignInSettingsStore, page SignInPage) *SignInSettingsReconciler {
	return &SignInSettingsReconciler{store: s, page: page, now: time.Now}
}

func (r *SignInSettingsReconciler) Reconcile(ctx context.Context, ref graph.ResourceRef) error {
	s, err := r.store.Get(ctx, ref.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("sign-in settings: read: %w", err)
	}
	old := findCondition(s.Status.Conditions, resource.SignInLinksShown)
	settled := s.Metadata.ResourceVersion == r.version && old != nil && old.Reason != ReasonProviderNotReady
	if settled && r.now().Sub(r.checked) < signInPageRecheck {
		return nil
	}

	shown, err := r.page.ShowLinks(ctx, s.Spec)
	var res stepResult
	retry := false
	switch {
	case errors.Is(err, identity.ErrUnsupported):
		res = stepFalse(ReasonSignInLinksNotSupported, "the identity provider's sign-in page is changed at the provider, not here")
	case settled && errors.Is(err, ErrProviderNotReady):
		return RequeueAfter{} // it wasn't asked, so nothing was found wrong
	case err != nil:
		retry = true
		res = stepFalse(ReasonProviderNotReady, "the identity provider couldn't be asked or told yet: its sign-in page may have other links than these")
	case s.Spec == (resource.SignInSettingsSpec{}) && !shown:
		res = stepTrue(ReasonSignInLinksNone, "no links are set here. People sign in through a sign-in flow of your own, which may have some")
	case s.Spec == (resource.SignInSettingsSpec{}):
		res = stepTrue(ReasonSignInLinksNone, "no links are set, and the sign-in page shows none")
	case !shown:
		res = stepFalse(ReasonSignInLinksOwnPage, "people sign in through a sign-in flow of your own, which Serendip leaves as it is: add the links there")
	default:
		res = stepTrue(ReasonSignInLinksShown, "the sign-in page shows the links")
	}

	next := s.Status
	next.Observed = s.Spec
	next.Conditions = setCondition(slices.Clone(s.Status.Conditions), resource.SignInLinksShown, res.status, res.reason, res.message, r.now())
	if !reflect.DeepEqual(next, s.Status) {
		if retry {
			log.Printf("sign-in settings: the sign-in page can't be given its links, trying again: %v", err)
		}
		s.Status = next
		if s, err = r.store.Update(ctx, s); err != nil {
			return fmt.Errorf("sign-in settings: write the status: %w", err)
		}
	}
	if !retry {
		r.checked, r.version = r.now(), s.Metadata.ResourceVersion
	}
	return requeueWhen(nil, retry)
}
