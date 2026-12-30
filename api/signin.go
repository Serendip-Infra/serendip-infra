package api

import (
	"context"
	"errors"

	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// signIn is the credential a person's request came with, kept by what outlives
// the request (a terminal) to ask later whether they're still signed in, and
// as whom. It holds the credential itself, so it's never logged or stored.
type signIn struct {
	// bearer says it's a token, which its holder renews: a later request
	// brings the next one. A console session renews its own.
	bearer bool
	// still answers ok false once they're signed out. It doesn't count as the
	// person doing something.
	still func(ctx context.Context) (p identity.Principal, ok bool, err error)
	// active says that the person did something, where the request alone
	// doesn't (keepsItself). nil for a token, which has no idle time.
	active func()
	// person and access say when it ends early (whileSignedIn).
	person string
	access *identity.Access
}

// whileSignedIn is ctx until its person is blocked or signed out everywhere,
// for an answer that goes on for long. stop must be called.
func whileSignedIn(ctx context.Context) (_ context.Context, stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	s := signInFrom(ctx)
	if s == nil || s.access == nil {
		return ctx, cancel
	}
	unwatch := s.access.Watch(func(person string) {
		if person == s.person {
			cancel()
		}
	})
	// It may have ended since the request was let in.
	if _, ok, err := s.still(ctx); err == nil && !ok {
		cancel()
	}
	return ctx, func() { unwatch(); cancel() }
}

type signInKey struct{}

func withSignIn(ctx context.Context, s *signIn) context.Context {
	return context.WithValue(ctx, signInKey{}, s)
}

// signInFrom is the request's, nil for a caller that isn't a person or an
// agent signed in through the identity provider.
func signInFrom(ctx context.Context) *signIn {
	s, _ := ctx.Value(signInKey{}).(*signIn)
	return s
}

// bearerSignIn lasts as long as token is accepted.
func bearerSignIn(authn identity.Authenticator, token string) *signIn {
	return &signIn{bearer: true, still: func(ctx context.Context) (identity.Principal, bool, error) {
		p, err := authn.Authenticate(ctx, token)
		if errors.Is(err, identity.ErrInvalidCredential) {
			return identity.Principal{}, false, nil
		}
		return p, err == nil, err
	}}
}

// signInOf is the console session authenticateCookie put in ctx.
func (c *Console) signInOf(ctx context.Context) *signIn {
	sess, _ := ctx.Value(sessionContextKey{}).(*session)
	active := func() {
		if sess != nil {
			c.Sessions.touch(sess)
		}
	}
	return &signIn{active: active, still: func(ctx context.Context) (identity.Principal, bool, error) {
		if sess == nil || !c.Sessions.live(sess) {
			return identity.Principal{}, false, nil
		}
		p, err := c.ensureFresh(ctx, sess)
		if errors.Is(err, errSessionEnded) {
			c.Sessions.removeSession(sess)
			return identity.Principal{}, false, nil
		}
		return p, err == nil, err
	}}
}

// personPrincipal is a signed-in person as the policy sees them, and their
// groups with names. members may be nil.
func personPrincipal(ctx context.Context, members *identity.Memberships, p identity.Principal) (policy.Principal, []identity.DirectoryEntry) {
	groups, known := members.Of(ctx, p)
	out := policy.Principal{Type: resource.PrincipalPerson, ID: p.Subject, GroupsUnknown: !known, Via: p.Via}
	for _, g := range groups {
		out.Groups = append(out.Groups, g.ID)
	}
	return out, groups
}

// regrouped is caller, kept from an earlier request, with the groups they're
// in now.
func regrouped(ctx context.Context, members *identity.Memberships, caller policy.Principal) policy.Principal {
	if caller.Type != resource.PrincipalPerson || !members.IsByID() {
		return caller
	}
	now, _ := personPrincipal(ctx, members, identity.Principal{Subject: caller.ID})
	caller.Groups, caller.GroupsUnknown = now.Groups, now.GroupsUnknown
	return caller
}
