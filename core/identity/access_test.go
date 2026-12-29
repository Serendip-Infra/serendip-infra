package identity

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestAccess_Check(t *testing.T) {
	ann := func(stamp string) Principal { return Principal{Subject: "ann", SignInStamp: stamp} }
	assistant := ann("old")
	assistant.Via = "assistant"
	for name, tt := range map[string]struct {
		state   *AccessState
		who     Principal
		stamped bool
		want    error
	}{
		"nothing known":             {nil, ann("any"), true, nil},
		"never signed out":          {&AccessState{Version: 1}, ann("any"), true, nil},
		"blocked":                   {&AccessState{Blocked: true, SignInStamp: "new", Version: 1}, ann("new"), true, ErrBlocked},
		"blocked, without stamps":   {&AccessState{Blocked: true, Version: 1}, ann(""), false, ErrBlocked},
		"an earlier sign-in":        {&AccessState{SignInStamp: "new", Version: 1}, ann("old"), true, ErrSignedOut},
		"a token without a stamp":   {&AccessState{SignInStamp: "new", Version: 1}, ann(""), true, ErrSignedOut},
		"a new sign-in":             {&AccessState{SignInStamp: "new", Version: 1}, ann("new"), true, nil},
		"through an assistant":      {&AccessState{SignInStamp: "new", Version: 1}, assistant, true, ErrSignedOut},
		"a provider without stamps": {&AccessState{SignInStamp: "new", Version: 1}, ann(""), false, nil},
		"an agent of that name":     {&AccessState{Blocked: true, Version: 1}, Principal{Kind: KindAgent, Subject: "ann"}, true, nil},
		"somebody else":             {&AccessState{Blocked: true, Version: 1}, Principal{Subject: "bob"}, true, nil},
	} {
		t.Run(name, func(t *testing.T) {
			a := NewAccess(tt.stamped)
			if tt.state != nil {
				a.Set("ann", *tt.state)
			}
			err := a.Check(tt.who)
			if !errors.Is(err, tt.want) || err != nil && !errors.Is(err, ErrInvalidCredential) {
				t.Errorf("Check = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestAccess_SetAndWatch(t *testing.T) {
	a := NewAccess(true)
	var told []string
	stop := a.Watch(func(p string) {
		if a.Check(Principal{Subject: p}) == nil {
			t.Error("told before it's refused")
		}
		told = append(told, p)
	})
	expect := func(what string, want ...string) {
		t.Helper()
		if !slices.Equal(told, want) {
			t.Errorf("%s: told %q, want %q", what, told, want)
		}
		told = nil
	}
	a.Set("ann", AccessState{Blocked: true, SignInStamp: "1", Version: 2})
	expect("blocked", "ann")
	a.Set("ann", AccessState{Version: 1})
	if !a.Blocked("ann") {
		t.Error("an older state replaced a newer one")
	}
	a.Set("ann", AccessState{SignInStamp: "1", Version: 3})
	expect("unblocked")
	a.Set("ann", AccessState{SignInStamp: "2", Version: 4})
	expect("signed out", "ann")
	stop()
	a.Set("ann", AccessState{SignInStamp: "3", Version: 5})
	expect("no longer watching")
}

type anyone struct{}

func (anyone) Authenticate(context.Context, string) (Principal, error) {
	return Principal{Subject: "ann"}, nil
}

func TestAccess_Guard(t *testing.T) {
	var none *Access
	if none.Guard(anyone{}) != (anyone{}) || NewAccess(true).Guard(nil) != nil || none.Check(Principal{}) != nil || none.Blocked("ann") {
		t.Error("without an Access or an Authenticator something changed")
	}
	none.Watch(nil)()
	a := NewAccess(true)
	g := a.Guard(anyone{})
	if p, err := g.Authenticate(t.Context(), "x"); err != nil || p.Subject != "ann" {
		t.Errorf("%+v, %v", p, err)
	}
	a.Set("ann", AccessState{Blocked: true, Version: 1})
	if p, err := g.Authenticate(t.Context(), "x"); !errors.Is(err, ErrBlocked) || p.Subject != "" {
		t.Errorf("blocked: %+v, %v", p, err)
	}
}
