package oidc_test

import (
	"errors"
	"net/url"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/providers/identity/oidc"
)

func TestConfirmer(t *testing.T) {
	is := newIssuer(t)
	s := newRPServer(t, is)
	now := time.Now()
	c, err := oidc.NewConfirmer(oidc.RPConfig{
		Issuer: is.url(), BackChannelURL: s.srv.URL, ClientID: "confirming", RedirectURL: "http://localhost:8080/auth/callback",
		Verifier: newVerifier(t, oidc.Config{Issuer: is.url(), Audience: "confirming", Now: func() time.Time { return now }}),
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.ConfirmURL(t.Context(), "st", "no", "ch")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(got)
	for k, want := range map[string]string{"client_id": "confirming", "prompt": "login", "max_age": "0", "state": "st", "nonce": "no", "code_challenge_method": "S256"} {
		if u.Query().Get(k) != want {
			t.Errorf("%s = %q, want %q", k, u.Query().Get(k), want)
		}
	}
	if _, err := c.ConfirmURL(t.Context(), "st", "", "ch"); err == nil {
		t.Error("a confirm without a nonce started")
	}

	for name, tc := range map[string]struct {
		over  map[string]any
		nonce string
		ok    bool
	}{
		"proved":              {map[string]any{}, "no", true},
		"without a time":      {map[string]any{"auth_time": nil}, "no", false},
		"a time in words":     {map[string]any{"auth_time": "now"}, "no", false},
		"an ordinary sign-in": {map[string]any{"aud": "serendip"}, "no", false},
		"another confirm's":   {map[string]any{"nonce": "other"}, "no", false},
		"no nonce to check":   {map[string]any{}, "", false},
		"expired":             {map[string]any{"exp": now.Add(-10 * time.Minute).Unix()}, "no", false},
	} {
		t.Run(name, func(t *testing.T) {
			claims := is.claims(now, map[string]any{"client_id": nil, "aud": "confirming", "nonce": "no", "auth_time": now.Add(-3 * time.Second).Unix()})
			for k, v := range tc.over {
				claims[k] = v
				if v == nil {
					delete(claims, k)
				}
			}
			s.set(func(s *rpServer) { s.tokenBody["id_token"] = is.sign("RS256", "rsa1", claims) })
			// The same for a proof its person's own client got, but for the nonce.
			byToken := tc.ok || name == "another confirm's" || name == "no nonce to check"
			if sub, at, err := c.Proved(t.Context(), is.sign("RS256", "rsa1", claims)); byToken != (err == nil && sub == "0190-0030" && at.Unix() == now.Add(-3*time.Second).Unix()) ||
				!byToken && !errors.Is(err, identity.ErrInvalidCredential) {
				t.Errorf("Proved = %q, %v, %v", sub, at, err)
			}
			sub, at, err := c.Confirmed(t.Context(), "code", "verifier", tc.nonce)
			if tc.ok {
				if err != nil || sub != "0190-0030" || at.Unix() != now.Add(-3*time.Second).Unix() {
					t.Errorf("Confirmed = %q, %v, %v", sub, at, err)
				}
				return
			}
			if !errors.Is(err, identity.ErrInvalidCredential) || sub != "" {
				t.Errorf("Confirmed = %q, %v; want refused", sub, err)
			}
		})
	}
}
