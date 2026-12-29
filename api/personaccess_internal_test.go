package api

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

type annSignedIn struct{}

func (annSignedIn) Authenticate(context.Context, string) (identity.Principal, error) {
	return identity.Principal{Subject: "ann"}, nil
}

// An answer that goes on for long ends with its person's sign-in, also when
// that ended just before it started.
func TestWhileSignedIn(t *testing.T) {
	access := identity.NewAccess(true)
	in := func() context.Context {
		s := bearerSignIn(access.Guard(annSignedIn{}), "tok")
		s.person, s.access = "ann", access
		return withSignIn(t.Context(), s)
	}
	during, stop := whileSignedIn(in())
	defer stop()
	access.Set("bob", identity.AccessState{Blocked: true, Version: 1})
	if during.Err() != nil {
		t.Fatal("somebody else's block ended it")
	}
	access.Set("ann", identity.AccessState{Blocked: true, Version: 1})
	if during.Err() == nil {
		t.Error("it goes on after the block")
	}
	late, stopLate := whileSignedIn(in())
	defer stopLate()
	if late.Err() == nil {
		t.Error("it started after the block")
	}
	key, stopKey := whileSignedIn(t.Context())
	if key.Err() != nil {
		t.Error("a caller without a sign-in was cut off")
	}
	stopKey()
}

// A claim is refused when its sign-in ended meanwhile, and one the server
// makes for a person when they're blocked.
func TestSignedOutSince(t *testing.T) {
	access := identity.NewAccess(true)
	runs := &runSessions{access: access}
	s := &runSession{caller: policy.Principal{Type: resource.PrincipalPerson, ID: "ann"}}
	held := withSignIn(t.Context(), bearerSignIn(access.Guard(annSignedIn{}), "tok"))
	expect := func(what string, own, forThem bool) {
		t.Helper()
		if got := runs.signedOutSince(held, s); got != own {
			t.Errorf("%s: their own claim: %v", what, got)
		}
		if got := runs.signedOutSince(t.Context(), s); got != forThem {
			t.Errorf("%s: a claim for them: %v", what, got)
		}
	}
	expect("signed in", false, false)
	access.Set("ann", identity.AccessState{SignInStamp: "new", Version: 1})
	expect("signed out", true, false)
	access.Set("ann", identity.AccessState{SignInStamp: "new", Blocked: true, Version: 2})
	expect("blocked", true, true)
	w := httptest.NewRecorder()
	if refuseSignedOut(w, "r"); w.Code != 401 {
		t.Errorf("answered %d", w.Code)
	}
}
