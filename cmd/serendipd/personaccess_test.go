package main

import (
	"errors"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// A restart lets in nobody who was blocked or signed out, and serendipd
// doesn't start when it can't tell who that is.
func TestPersonAccess_AtStart(t *testing.T) {
	db, _ := openStore(t)
	bus := event.NewInProcessBus()
	load := func() (*identity.Access, error) {
		return newPersonAccess(t.Context(), db, bus, reconcile.NewEngine(bus, time.Second, time.Second), &lazyDirectory{})
	}
	access, err := load()
	if err != nil {
		t.Fatal(err)
	}
	w := reconcile.NewPersonAccessWriter(sqlite.NewStore[resource.PersonAccessSpec, resource.PersonAccessStatus](db, resource.KindPersonAccess), access)
	if _, err := w.Block(t.Context(), "ann"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.SignOut(t.Context(), "bob"); err != nil {
		t.Fatal(err)
	}
	if access, err = load(); err != nil {
		t.Fatal(err)
	}
	for person, want := range map[string]error{"ann": identity.ErrBlocked, "bob": identity.ErrSignedOut, "cy": nil} {
		if err := access.Check(identity.Principal{Subject: person, SignInStamp: "old"}); !errors.Is(err, want) {
			t.Errorf("%s after a restart: %v, want %v", person, err, want)
		}
	}
	db.Close()
	if _, err := load(); err == nil {
		t.Error("it starts without knowing who is blocked")
	}
}
