package api_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// fakeConfirmer is an identity.Confirmer whose provider is simulated.
type fakeConfirmer struct {
	subject string
	at      time.Time
	err     error
	nonce   string
}

func (f *fakeConfirmer) ConfirmURL(_ context.Context, state, nonce, _ string) (string, error) {
	f.nonce = nonce
	return "http://idp.test/confirm?state=" + url.QueryEscape(state), nil
}

func (f *fakeConfirmer) Confirmed(_ context.Context, _, _, nonce string) (string, time.Time, error) {
	if nonce != f.nonce {
		return "", time.Time{}, errors.New("nonce")
	}
	return f.subject, f.at, f.err
}

// Proved takes "proof:<subject>" for that person's, just made or as old as f.at
// says, and nothing else.
func (f *fakeConfirmer) Proved(_ context.Context, proof string) (string, time.Time, error) {
	sub, ok := strings.CutPrefix(proof, "proof:")
	if f.err != nil {
		return "", time.Time{}, f.err
	}
	if !ok {
		return "", time.Time{}, identity.ErrInvalidCredential
	}
	return sub, f.at, nil
}

// Spec 035 T054: the console is given a secret's value only within five
// minutes of its person entering their password again.
func TestConsole_SecretValueNeedsThePasswordAgain(t *testing.T) {
	const secret = "s3cr3t"
	const back = "/projects/p/apps/a/c/variables"
	type world struct {
		h     http.Handler
		clk   *clock
		cf    *fakeConfirmer
		sc    *http.Cookie
		value string
		off   bool // the provider's side isn't ready
	}
	setup := func(t *testing.T) *world {
		clk := &clock{t: time.Unix(1_800_000_000, 0)}
		origin, _ := api.ParseOrigin(testOrigin, false)
		fl := &fakeLogin{clk: clk}
		w := &world{clk: clk, cf: &fakeConfirmer{subject: "sub-1", at: clk.Now()}}
		c := &api.Console{Handler: http.NotFoundHandler(), Origin: origin, Login: func() identity.LoginClient { return fl },
			Confirm: func() identity.Confirmer {
				if w.off {
					return nil
				}
				return w.cf
			},
			Sessions: api.NewSessions(api.SessionConfig{Now: clk.Now}), Now: clk.Now}
		db := newTestDB(t)
		grant(t, db, resource.PrincipalPerson, "sub-1", policy.OwnerRoleID, resource.RootScope)
		grant(t, db, resource.PrincipalPerson, "sub-1", policy.SecretsOfficerRoleID, resource.RootScope)
		grant(t, db, resource.PrincipalAPIKey, "alice", policy.SecretsOfficerRoleID, resource.RootScope)
		secrets := sqlite.NewStore[resource.SecretSpec, resource.SecretStatus](db, resource.KindSecret)
		made, err := secrets.Create(t.Context(), resource.Secret{Metadata: resource.Metadata{Name: "db"}})
		if err != nil {
			t.Fatal(err)
		}
		w.value = "/v1/secrets/" + made.Metadata.ID + "/value"
		w.h = api.NewServer(db, event.NewInProcessBus(), map[string]string{"key-alice": "alice"}, consoleAuthn{},
			reconcile.NewSecretReconciler(secrets, newFakeSecretsProvider()), nil, c).Handler
		w.sc = signIn(t, w.h)
		if got := apiCall(w.h, "POST", w.value, w.sc, []byte(`{"data":{"value":"`+secret+`"}}`)); got.Code != http.StatusOK {
			t.Fatalf("setting a value: %d %s", got.Code, got.Body)
		}
		return w
	}
	shown := func(t *testing.T, w *world) bool {
		t.Helper()
		got := apiCall(w.h, "GET", w.value, w.sc, nil)
		switch {
		case got.Code == http.StatusOK && strings.Contains(got.Body.String(), secret):
			return true
		case got.Code == http.StatusForbidden && strings.Contains(got.Body.String(), api.ProblemConfirmSignIn) && !strings.Contains(got.Body.String(), secret):
			return false
		}
		t.Fatalf("reading the value: %d %s", got.Code, got.Body)
		return false
	}
	start := func(t *testing.T, w *world, ret string) (string, *http.Cookie) {
		t.Helper()
		r := req("GET", "/auth/confirm?return="+url.QueryEscape(ret), nil)
		r.AddCookie(w.sc)
		got := serve(w.h, r)
		loc, _ := url.Parse(got.Header().Get("Location"))
		if got.Code != http.StatusFound || loc.Path != "/confirm" {
			t.Fatalf("confirm: %d to %s", got.Code, loc)
		}
		return loc.Query().Get("state"), cookieFrom(got, "serendip_login")
	}
	// The browser comes back from another site, without the session cookie.
	finish := func(t *testing.T, w *world, ret string) {
		t.Helper()
		state, ck := start(t, w, ret)
		got := callback(w.h, state, "c", ck)
		if got.Code != http.StatusSeeOther || cookieFrom(got, api.SessionCookie) != nil {
			t.Fatalf("callback: %d, session cookie %v", got.Code, cookieFrom(got, api.SessionCookie))
		}
		want := ret
		if strings.HasPrefix(ret, "//") {
			want = "/"
		}
		if loc := got.Header().Get("Location"); loc != want {
			t.Errorf("sent to %q, want %q", loc, want)
		}
	}

	t.Run("proved, for five minutes", func(t *testing.T) {
		w := setup(t)
		if shown(t, w) {
			t.Fatal("signing in was enough")
		}
		finish(t, w, back)
		if !shown(t, w) {
			t.Fatal("refused after the password")
		}
		other := *w
		other.sc = signIn(t, w.h)
		if shown(t, &other) {
			t.Error("one browser's proof let another in")
		}
		w.clk.Advance(5*time.Minute - time.Second)
		if !shown(t, w) {
			t.Error("refused within five minutes")
		}
		w.clk.Advance(time.Second)
		if shown(t, w) {
			t.Error("still shown after five minutes")
		}
	})
	t.Run("a token is its own proof", func(t *testing.T) {
		w := setup(t)
		r := req("GET", w.value, nil)
		r.Header.Set("Authorization", "Bearer key-alice")
		if got := serve(w.h, r); got.Code != http.StatusOK {
			t.Errorf("%d %s", got.Code, got.Body)
		}
	})
	for name, change := range map[string]func(w *world){
		"someone else signed in":  func(w *world) { w.cf.subject = "sub-2" },
		"an earlier sign-in":      func(w *world) { w.cf.at = w.clk.Now().Add(-2 * time.Minute) },
		"a sign-in yet to come":   func(w *world) { w.cf.at = w.clk.Now().Add(2 * time.Minute) },
		"the provider refused it": func(w *world) { w.cf.err = identity.ErrInvalidCredential },
	} {
		t.Run(name, func(t *testing.T) {
			w := setup(t)
			change(w)
			finish(t, w, back)
			if shown(t, w) {
				t.Error("shown")
			}
			got := apiCall(w.h, "GET", w.value, w.sc, nil).Body.String()
			for in, want := range map[string]string{"someone else": "Someone else signed in", "earlier": "clock differs", "yet to": "clock differs", "refused": "wasn't confirmed"} {
				if strings.Contains(name, in) && !strings.Contains(got, want) {
					t.Errorf("says %s, want %q", got, want)
				}
			}
		})
	}
	t.Run("signed out meanwhile", func(t *testing.T) {
		w := setup(t)
		state, ck := start(t, w, back)
		apiCall(w.h, "POST", "/auth/logout", w.sc, nil)
		callback(w.h, state, "c", ck)
		if got := apiCall(w.h, "GET", w.value, w.sc, nil); got.Code != http.StatusUnauthorized {
			t.Errorf("%d, want 401", got.Code)
		}
	})
	t.Run("another browser finishes it", func(t *testing.T) {
		w := setup(t)
		state, _ := start(t, w, back)
		callback(w.h, state, "c", nil)
		if shown(t, w) {
			t.Error("shown")
		}
	})
	t.Run("not ready", func(t *testing.T) {
		w := setup(t)
		w.off = true
		r := req("GET", "/auth/confirm?return=/x", nil)
		r.AddCookie(w.sc)
		if got := serve(w.h, r); got.Header().Get("Location") != "/x" {
			t.Errorf("sent to %q", got.Header().Get("Location"))
		}
		if got := apiCall(w.h, "GET", w.value, w.sc, nil); got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), "isn't ready yet") {
			t.Errorf("%d %s", got.Code, got.Body)
		}
	})
	t.Run("not signed in", func(t *testing.T) {
		w := setup(t)
		if got := serve(w.h, req("GET", "/auth/confirm?return=/x", nil)); got.Code != http.StatusSeeOther || got.Header().Get("Location") != "/signin?error=expired" {
			t.Errorf("%d to %q", got.Code, got.Header().Get("Location"))
		}
	})
	t.Run("asked for by another app's page", func(t *testing.T) {
		w := setup(t)
		for from, want := range map[string]int{"same-origin": http.StatusFound, "none": http.StatusFound, "same-site": http.StatusSeeOther, "cross-site": http.StatusSeeOther} {
			r := req("GET", "/auth/confirm?return=/", nil)
			r.AddCookie(w.sc)
			r.Header.Set("Sec-Fetch-Site", from)
			if got := serve(w.h, r); got.Code != want {
				t.Errorf("%s: %d to %q, want %d", from, got.Code, got.Header().Get("Location"), want)
			}
		}
	})
	t.Run("an answer isn't used twice", func(t *testing.T) {
		w := setup(t)
		state, ck := start(t, w, back)
		callback(w.h, state, "c", ck)
		w.clk.Advance(5 * time.Minute)
		w.cf.at = w.clk.Now()
		callback(w.h, state, "c", ck)
		if shown(t, w) {
			t.Error("shown")
		}
	})
	t.Run("the recovery kit too", func(t *testing.T) {
		w := setup(t)
		const kit = "/v1/platformbackup/policy/kit"
		if got := apiCall(w.h, "POST", kit, w.sc, nil); got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), api.ProblemConfirmSignIn) {
			t.Errorf("before the password: %d %s", got.Code, got.Body)
		}
		finish(t, w, "/platform/backup")
		if got := apiCall(w.h, "POST", kit, w.sc, nil); strings.Contains(got.Body.String(), api.ProblemConfirmSignIn) {
			t.Errorf("after it: %d %s", got.Code, got.Body)
		}
	})
	t.Run("only back to the console", func(t *testing.T) { finish(t, setup(t), "//evil.test/") })
}
