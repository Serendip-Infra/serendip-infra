package api_test

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// The console's TLS listener (spec 034 plan decision 11): the same handler
// as the plain one, told apart by the connection.
const (
	tlsDomain = "console.test"
	tlsOrigin = "https://" + tlsDomain
)

// tlsReq is req as it reaches the console's TLS listener: through the
// gateway's passthrough, which on Docker Desktop can look like loopback.
func tlsReq(method, target string, body []byte) *http.Request {
	r := req(method, target, body)
	r.Host = tlsDomain
	r.TLS = &tls.ConnectionState{ServerName: tlsDomain}
	return r
}

// tlsIDP is the TLS listener's login client's provider: its redirects
// are https://D's (spec 034 T012).
const tlsIDP = "https://identity." + tlsDomain

func newTLSConsole(t *testing.T) (http.Handler, *api.Console) {
	t.Helper()
	h, clk, _, _, c := newConsoleParts(t, consoleAuthn{})
	if err := c.SetTLSOrigin(tlsDomain); err != nil {
		t.Fatal(err)
	}
	tl := &fakeLogin{clk: clk, idp: tlsIDP}
	c.TLSLogin = func() identity.LoginClient { return tl }
	return h, c
}

// signInTLS signs in over the TLS listener and returns the session cookie,
// checking both cookies are __Host- ones.
func signInTLS(t *testing.T, h http.Handler) *http.Cookie {
	t.Helper()
	w := serve(h, tlsReq("GET", "/auth/login?return=/applications", nil))
	if w.Code != http.StatusFound {
		t.Fatalf("login over TLS: %d %s", w.Code, w.Body)
	}
	lc := cookieFrom(w, "__Host-serendip_login")
	if lc == nil || !lc.Secure || !lc.HttpOnly || lc.Path != "/" || lc.Domain != "" || lc.SameSite != http.SameSiteLaxMode {
		t.Fatalf("pre-login cookie over TLS = %+v", lc)
	}
	if cookieFrom(w, "serendip_login") != nil {
		t.Error("the plain pre-login cookie was set over TLS")
	}
	loc, _ := url.Parse(w.Header().Get("Location"))
	r := tlsReq("GET", "/auth/callback?code=c1&state="+url.QueryEscape(loc.Query().Get("state")), nil)
	r.AddCookie(lc)
	w = serve(h, r)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/applications" {
		t.Fatalf("callback over TLS: %d to %q", w.Code, w.Header().Get("Location"))
	}
	sc := cookieFrom(w, api.TLSSessionCookie)
	if sc == nil || !sc.Secure || !sc.HttpOnly || sc.Path != "/" || sc.Domain != "" || sc.SameSite != http.SameSiteStrictMode {
		t.Fatalf("session cookie over TLS = %+v", sc)
	}
	if cookieFrom(w, api.SessionCookie) != nil {
		t.Error("the plain session cookie was set over TLS")
	}
	return sc
}

// tlsCall is a console fetch over TLS.
func tlsCall(h http.Handler, method, path string, sc *http.Cookie, origin string, body []byte) int {
	r := tlsReq(method, path, body)
	if sc != nil {
		r.AddCookie(sc)
	}
	r.Header.Set(api.CSRFHeader, "1")
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	return serve(h, r).Code
}

func TestConsoleTLS_SignInAndHostCookies(t *testing.T) {
	h, _ := newTLSConsole(t)
	sc := signInTLS(t, h)
	if code := tlsCall(h, "GET", "/v1/session", sc, "", nil); code != http.StatusOK {
		t.Errorf("a session over TLS: %d", code)
	}
	// Logging out over TLS clears the __Host- cookie.
	r := tlsReq("POST", "/auth/logout", nil)
	r.AddCookie(sc)
	r.Header.Set(api.CSRFHeader, "1")
	r.Header.Set("Origin", tlsOrigin)
	w := serve(h, r)
	if gone := cookieFrom(w, api.TLSSessionCookie); w.Code != http.StatusOK || gone == nil || gone.MaxAge >= 0 || !gone.Secure || gone.Path != "/" {
		t.Errorf("logout over TLS: %d, cookie %+v", w.Code, gone)
	}
	if code := tlsCall(h, "GET", "/v1/session", sc, "", nil); code != http.StatusUnauthorized {
		t.Errorf("after logout: %d, want 401", code)
	}
}

// Each listener takes its own origin, so together exactly the two:
// loopback's on the plain listener, https://D on the TLS one.
func TestConsoleTLS_OriginCheckTakesExactlyTheTwoOrigins(t *testing.T) {
	h, _ := newTLSConsole(t)
	plain, secure := signIn(t, h), signInTLS(t, h)
	n := 0
	create := func(overTLS bool, origin string) int {
		n++
		body, _ := json.Marshal(resource.Application{Metadata: resource.Metadata{Name: fmt.Sprintf("app-%d", n)}})
		if overTLS {
			return tlsCall(h, "POST", "/v1/applications", secure, origin, body)
		}
		r := req("POST", "/v1/applications", body)
		r.AddCookie(plain)
		r.Header.Set(api.CSRFHeader, "1")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		return serve(h, r).Code
	}
	for _, c := range []struct {
		overTLS bool
		origin  string
		want    int
	}{
		{false, testOrigin, http.StatusCreated},
		{false, tlsOrigin, http.StatusForbidden},
		{true, tlsOrigin, http.StatusCreated},
		{true, testOrigin, http.StatusForbidden},
		{true, "", http.StatusForbidden},
		{true, "http://" + tlsDomain, http.StatusForbidden},
		{true, tlsOrigin + ":8443", http.StatusForbidden},
		{true, "https://app." + tlsDomain, http.StatusForbidden},
		{true, "https://" + tlsDomain + ".evil.example", http.StatusForbidden},
	} {
		if got := create(c.overTLS, c.origin); got != c.want {
			t.Errorf("over TLS %v, Origin %q: %d, want %d", c.overTLS, c.origin, got, c.want)
		}
	}
}

// A cookie is read only under its own listener's name: a plain-named
// cookie over TLS (which an app under D could plant, RP-307) is no
// credential there, even with a live session's ID, and the other way
// round.
func TestConsoleTLS_CookiesStayOnTheirListener(t *testing.T) {
	h, _ := newTLSConsole(t)
	plain, secure := signIn(t, h), signInTLS(t, h)
	planted := &http.Cookie{Name: api.SessionCookie, Value: secure.Value}
	if code := tlsCall(h, "GET", "/v1/session", planted, "", nil); code != http.StatusUnauthorized {
		t.Errorf("a plain-named cookie over TLS: %d, want 401", code)
	}
	if code := tlsCall(h, "GET", "/v1/session", &http.Cookie{Name: api.SessionCookie, Value: plain.Value}, "", nil); code != http.StatusUnauthorized {
		t.Errorf("the loopback session's cookie over TLS: %d, want 401", code)
	}
	r := req("GET", "/v1/session", nil)
	r.AddCookie(&http.Cookie{Name: api.TLSSessionCookie, Value: secure.Value})
	r.Header.Set(api.CSRFHeader, "1")
	if w := serve(h, r); w.Code != http.StatusUnauthorized {
		t.Errorf("the __Host- cookie on the plain listener: %d, want 401", w.Code)
	}
}

// Reached at a machine's address instead of the domain, the TLS listener
// sends the browser to the domain, as the plain one does to its origin.
func TestConsoleTLS_OtherHostIsRedirectedToTheDomain(t *testing.T) {
	h, _ := newTLSConsole(t)
	r := tlsReq("GET", "/applications?x=1", nil)
	r.Host = "192.168.1.22:8443"
	w := serve(h, r)
	if w.Code != http.StatusTemporaryRedirect || w.Header().Get("Location") != tlsOrigin+"/applications?x=1" {
		t.Errorf("got %d to %q", w.Code, w.Header().Get("Location"))
	}
}

// Over TLS with no origin (the listener is closing), browser routes answer
// 503 and no cookie request changes anything.
func TestConsoleTLS_NoOriginServesNothing(t *testing.T) {
	h, c := newTLSConsole(t)
	sc := signInTLS(t, h)
	if err := c.SetTLSOrigin(""); err != nil {
		t.Fatal(err)
	}
	if c.TLSOrigin() != nil {
		t.Fatal("the origin is still set")
	}
	if w := serve(h, tlsReq("GET", "/", nil)); w.Code != http.StatusServiceUnavailable {
		t.Errorf("the shell over TLS without an origin: %d, want 503", w.Code)
	}
	body, _ := json.Marshal(resource.Application{Metadata: resource.Metadata{Name: "x"}})
	if code := tlsCall(h, "POST", "/v1/applications", sc, tlsOrigin, body); code != http.StatusForbidden {
		t.Errorf("a change over TLS without an origin: %d, want 403", code)
	}
	if err := c.SetTLSOrigin("bad domain"); err == nil {
		t.Error("a domain that isn't a host was taken")
	}
}

// Every answer over TLS carries HSTS (a year, no includeSubDomains, no
// preload); the plain listener's don't.
func TestConsoleTLS_HSTS(t *testing.T) {
	h, _ := newTLSConsole(t)
	for _, path := range []string{"/", "/healthz", "/v1/applications", "/auth/login"} {
		if got := serve(h, tlsReq("GET", path, nil)).Header().Get("Strict-Transport-Security"); got != "max-age=31536000" {
			t.Errorf("GET %s over TLS: HSTS %q", path, got)
		}
		if got := serve(h, req("GET", path, nil)).Header().Get("Strict-Transport-Security"); got != "" {
			t.Errorf("GET %s on the plain listener: HSTS %q", path, got)
		}
	}
}

// Each listener signs in through its own login client (spec 034 T012):
// the provider sends the browser back to the origin it came from, whose
// cookies hold the pending login. Over TLS with no TLS client yet (the
// identity step hasn't run), sign-in there isn't offered while loopback's
// still works.
func TestConsoleTLS_EachListenerSignsInThroughItsOwnClient(t *testing.T) {
	h, c := newTLSConsole(t)
	w := serve(h, tlsReq("GET", "/auth/login", nil))
	if loc := w.Header().Get("Location"); w.Code != http.StatusFound || !strings.HasPrefix(loc, tlsIDP+"/authorize?") {
		t.Errorf("login over TLS: %d to %q, want the TLS client's", w.Code, loc)
	}
	w = serve(h, req("GET", "/auth/login", nil))
	if loc := w.Header().Get("Location"); w.Code != http.StatusFound || !strings.HasPrefix(loc, "http://idp.test/authorize?") {
		t.Errorf("login on loopback: %d to %q, want the plain client's", w.Code, loc)
	}
	// Logging out over TLS ends the provider session through the TLS
	// client, whose post-logout page is https://D's.
	sc := signInTLS(t, h)
	r := tlsReq("POST", "/auth/logout", nil)
	r.AddCookie(sc)
	r.Header.Set(api.CSRFHeader, "1")
	r.Header.Set("Origin", tlsOrigin)
	var out struct {
		Location string `json:"location"`
	}
	if err := json.Unmarshal(serve(h, r).Body.Bytes(), &out); err != nil || !strings.HasPrefix(out.Location, tlsIDP+"/logout") {
		t.Errorf("logout over TLS: location %q (%v), want the TLS client's", out.Location, err)
	}
	c.TLSLogin = func() identity.LoginClient { return nil }
	w = serve(h, tlsReq("GET", "/auth/login", nil))
	if loc := w.Header().Get("Location"); w.Code != http.StatusSeeOther || loc != "/signin?error=provider_unavailable" {
		t.Errorf("login over TLS without its client: %d to %q", w.Code, loc)
	}
	if w = serve(h, req("GET", "/auth/login", nil)); w.Code != http.StatusFound {
		t.Errorf("login on loopback without the TLS client: %d", w.Code)
	}
}
