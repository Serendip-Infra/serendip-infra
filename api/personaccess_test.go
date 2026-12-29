package api_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

func accessWriter(w *authzWorld, access *identity.Access) *reconcile.PersonAccessWriter {
	return reconcile.NewPersonAccessWriter(sqlite.NewStore[resource.PersonAccessSpec, resource.PersonAccessStatus](w.db, resource.KindPersonAccess), access)
}

// Spec 040 T008, criteria 4 and 5: a block and "sign out everywhere" count
// from the next request, whatever the person holds, and end what's open.
func TestPersonAccess_EveryWayIn(t *testing.T) {
	people["tok-owner-ai"] = identity.Principal{Subject: "sub-owner", Name: "owner", Via: "serendip-mcp"}
	t.Cleanup(func() { delete(people, "tok-owner-ai"); delete(people, "tok-owner-new") })
	access := identity.NewAccess(true)
	w := newTerminalWorld(t, false, api.WithPersonAccess(access), api.WithMCP())
	writer := accessWriter(w.authzWorld, access)
	expect := func(token string, want int, detail string) {
		t.Helper()
		if code, body := w.call(token, http.MethodGet, "/v1/session", nil); code != want || !strings.Contains(body, detail) {
			t.Errorf("%s = %d %s, want %d with %q", token, code, body, want, detail)
		}
	}
	// ends expects an open terminal to end well before its next check.
	ends := func(next func() shownLine) {
		t.Helper()
		began := time.Now()
		if l := next(); l.End != "signedOut" || time.Since(began) > 5*time.Second {
			t.Errorf("the terminal: %+v after %s", l, time.Since(began))
		}
	}

	next := w.read("tok-owner", w.open("tok-owner"))
	out, err := writer.SignOut(t.Context(), "sub-owner")
	if err != nil {
		t.Fatal(err)
	}
	ends(next)
	expect("tok-owner", http.StatusUnauthorized, "signed out everywhere")
	expect("tok-owner-ai", http.StatusUnauthorized, "signed out everywhere")
	if code, _ := w.call("tok-owner-ai", http.MethodPost, api.MCPPath, map[string]any{}); code != http.StatusUnauthorized {
		t.Errorf("MCP = %d", code)
	}
	expect("tok-reader", http.StatusOK, "")
	expect("key-ci", http.StatusOK, "")
	people["tok-owner-new"] = identity.Principal{Subject: "sub-owner", Name: "owner", SignInStamp: out.Spec.SignInStamp}
	expect("tok-owner-new", http.StatusOK, "")

	next = w.read("tok-owner-new", w.open("tok-owner-new"))
	if _, err := writer.Block(t.Context(), "sub-owner"); err != nil {
		t.Fatal(err)
	}
	ends(next)
	expect("tok-owner-new", http.StatusUnauthorized, "you're blocked")
	un, err := writer.Unblock(t.Context(), "sub-owner")
	if err != nil {
		t.Fatal(err)
	}
	expect("tok-owner-new", http.StatusUnauthorized, "signed out everywhere") // that sign-in ended with the block
	people["tok-owner-new"] = identity.Principal{Subject: "sub-owner", Name: "owner", SignInStamp: un.Spec.SignInStamp}
	expect("tok-owner-new", http.StatusOK, "")
	w.open("tok-owner-new") // the roles are as they were
}

// The console: its session ends with the block, and signing in again says why
// it isn't let in.
func TestPersonAccess_Console(t *testing.T) {
	access := identity.NewAccess(true)
	w := newTerminalWorld(t, false, api.WithPersonAccess(access))
	writer, h := accessWriter(w.authzWorld, access), w.consoleServer
	sc := signIn(t, h)
	if got := apiCall(h, "GET", "/v1/session", sc, nil); got.Code != http.StatusOK {
		t.Fatalf("signed in = %d", got.Code)
	}
	refused := func(what, reason string) {
		t.Helper()
		if got := apiCall(h, "GET", "/v1/session", sc, nil); got.Code != http.StatusUnauthorized {
			t.Errorf("%s: the session = %d", what, got.Code)
		}
		state, ck := startLogin(t, h, "/")
		if got := callback(h, state, "c2", ck); got.Header().Get("Location") != "/signin?error="+reason {
			t.Errorf("%s: signing in goes to %q", what, got.Header().Get("Location"))
		}
	}
	if _, err := writer.Block(t.Context(), "sub-1"); err != nil {
		t.Fatal(err)
	}
	refused("blocked", "blocked")
	if _, err := writer.Unblock(t.Context(), "sub-1"); err != nil {
		t.Fatal(err)
	}
	refused("the provider has no new stamp yet", "signed_out")
}

// A provider without stamps: console sessions end, tokens last.
func TestPersonAccess_WithoutStamps(t *testing.T) {
	access := identity.NewAccess(false)
	w := newTerminalWorld(t, false, api.WithPersonAccess(access))
	writer, h := accessWriter(w.authzWorld, access), w.consoleServer
	sc := signIn(t, h)
	for _, who := range []string{"sub-1", "sub-owner"} {
		if _, err := writer.SignOut(t.Context(), who); err != nil {
			t.Fatal(err)
		}
	}
	if got := apiCall(h, "GET", "/v1/session", sc, nil); got.Code != http.StatusUnauthorized {
		t.Errorf("the console session = %d", got.Code)
	}
	if code, _ := w.call("tok-owner", http.MethodGet, "/v1/session", nil); code != http.StatusOK {
		t.Errorf("a token = %d", code)
	}
	signIn(t, h)
}

// A run claimed by the person ends with their sign-in, and a claim under way
// when it ends gets no token.
func TestPersonAccess_Runs(t *testing.T) {
	access := identity.NewAccess(true)
	w := newRunWorld(t, api.WithPersonAccess(access))
	writer := reconcile.NewPersonAccessWriter(sqlite.NewStore[resource.PersonAccessSpec, resource.PersonAccessStatus](w.db, resource.KindPersonAccess), access)
	run := w.claim(t, "tok-responder", w.start(t))
	read := "/v1/incidents/" + w.incident
	if got := w.do(run, http.MethodGet, read, nil); got.Code != http.StatusOK {
		t.Fatalf("the run reads = %d %s", got.Code, got.Body)
	}
	if _, err := writer.SignOut(t.Context(), "sub-responder"); err != nil {
		t.Fatal(err)
	}
	if got := w.do(run, http.MethodGet, read, nil); got.Code != http.StatusUnauthorized {
		t.Errorf("after signing out = %d", got.Code)
	}
}
