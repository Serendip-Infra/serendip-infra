package thunderid

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// consoleBed is a Console at localhost:8095 in front of front, which sees
// what ThunderID would.
func consoleBed(t *testing.T, issuer string, record SetupRecorder, front http.HandlerFunc) (*switchBed, *Console) {
	t.Helper()
	b := newSwitchBed(t, "")
	srv := httptest.NewServer(front)
	t.Cleanup(srv.Close)
	c, err := newConsole(b.h, issuer, 8095, record, &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", srv.Listener.Addr().String())
	}})
	if err != nil {
		t.Fatal(err)
	}
	return b, c
}

func TestConsole_AddressIsRegisteredOnlyWhileOpen(t *testing.T) {
	var begun []string
	changed, record := recorded(&begun)
	b, c := consoleBed(t, installIssuer, record, func(http.ResponseWriter, *http.Request) {})
	own := installIssuer + "/console"
	has := func(what string, want ...string) {
		t.Helper()
		if got := b.th.consoleRedirects(); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	for range 2 { // the second writes nothing
		if err := c.Allow(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	has("open", own, c.URL())
	// The keeper took it away meanwhile: the next sign-in registers it again.
	b.th.withConsole(own)
	c.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "http://localhost:8095/oauth2/authorize", nil))
	has("the next sign-in", own, c.URL())
	if err := c.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	has("closed", own)
	at := "the private console's address " + c.URL()
	if want := []string{at + ", added", at + ", added", at + ", removed"}; !slices.Equal(changed(), want) || !slices.Equal(begun, want) {
		t.Errorf("Activity has %q, begun %q", changed(), begun)
	}

	c.record = func(context.Context, string, bool) error { return errors.New("busy") }
	if err := c.Allow(t.Context()); err == nil {
		t.Error("not recorded, and no error")
	}
	has("not recorded", own)
}

func TestConsole_OnlyThisMachinesBrowser(t *testing.T) {
	asked := 0
	_, c := consoleBed(t, testIssuer, nil, func(w http.ResponseWriter, r *http.Request) {
		asked++
		if r.Host != "identity."+testDomain || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != testIssuer) {
			t.Errorf("ThunderID saw host %q, origin %q", r.Host, r.Header.Get("Origin"))
		}
	})
	for _, tt := range []struct {
		host, origin string
		want         int
	}{
		{"localhost:8095", "", 200},
		{"localhost:8095", "http://localhost:8095", 200},
		{"localhost:8095", "http://localhost:8088", 403},
		{"localhost:8095", "https://evil.example", 403},
		{"localhost:8095", "null", 403},
		{"evil.example:8095", "", 421},
		{"127.0.0.1:8095", "", 421},
	} {
		r := httptest.NewRequest("GET", "/users", nil)
		r.Host = tt.host
		if tt.origin != "" {
			r.Header.Set("Origin", tt.origin)
		}
		w := httptest.NewRecorder()
		c.ServeHTTP(w, r)
		if w.Code != tt.want {
			t.Errorf("host %q, origin %q: %d, want %d", tt.host, tt.origin, w.Code, tt.want)
		}
	}
	if asked != 2 {
		t.Errorf("ThunderID was asked %d times", asked)
	}
}

func TestConsole_AnswersNameTheLocalAddress(t *testing.T) {
	const local = "http://localhost:8095"
	_, c := consoleBed(t, testIssuer, nil, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Strict-Transport-Security", hsts)
		w.Header().Set("Content-Security-Policy", "connect-src 'self' "+testIssuer)
		switch r.URL.Path {
		case "/console/config.js":
			io.WriteString(w, `client: {resource_identifier: "`+testIssuer+`/mcp"}, server: {public_url: "`+testIssuer+`"}`)
		case "/.well-known/openid-configuration":
			io.WriteString(w, `{"issuer":"`+testIssuer+`","token_endpoint":"`+testIssuer+`/oauth2/token"}`)
		case "/console":
			w.Header().Set("Location", testIssuer+":443/console/?a=b")
			w.WriteHeader(http.StatusTemporaryRedirect)
		case "/elsewhere":
			w.Header().Set("Location", "https://thunderid.dev/docs")
			w.WriteHeader(http.StatusFound)
		default:
			io.WriteString(w, testIssuer) // someone's data, kept as it is
		}
	})
	for path, want := range map[string]string{
		"/console/config.js":                `client: {resource_identifier: "` + systemResource + `"}, server: {public_url: "` + local + `"}`,
		"/.well-known/openid-configuration": `{"issuer":"` + testIssuer + `","token_endpoint":"` + local + `/oauth2/token"}`,
		"/console":                          local + "/console/?a=b",
		"/elsewhere":                        "https://thunderid.dev/docs",
		"/users":                            testIssuer,
	} {
		w := httptest.NewRecorder()
		c.ServeHTTP(w, httptest.NewRequest("GET", local+path, nil))
		got := w.Header().Get("Location")
		if got == "" {
			got = w.Body.String()
		}
		if got != want || w.Header().Get("Strict-Transport-Security") != "" || strings.Contains(w.Header().Get("Content-Security-Policy"), testIssuer) {
			t.Errorf("%s: %q, want %q; headers %v", path, got, want, w.Header())
		}
	}
}

func TestDropLocalConsoles(t *testing.T) {
	for _, tt := range []struct {
		name, issuer string
		have, want   []string
	}{
		{"left behind", installIssuer, []string{installIssuer + "/console", "http://localhost:8095/console", "http://localhost:9000/console"}, []string{installIssuer + "/console"}},
		{"nothing to do", installIssuer, []string{installIssuer + "/console"}, []string{installIssuer + "/console"}},
		{"others stay", installIssuer, []string{"https://localhost:8090/console", "http://localhost.example:80/console", "http://localhost:80/other"},
			[]string{"https://localhost:8090/console", "http://localhost.example:80/console", "http://localhost:80/other"}},
		{"ThunderID's own address", "http://localhost:8090", []string{"http://localhost:8090/console"}, []string{"http://localhost:8090/console"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f, srv := newFakeThunder(t, nil, nil)
			f.withConsole(tt.have...)
			begun := false
			wrote, err := dropLocalConsoles(t.Context(), srv.URL, http.DefaultClient, "mgmt-token", tt.issuer, func() error { begun = true; return nil })
			if drift := !slices.Equal(tt.have, tt.want); err != nil || wrote != drift || begun != drift || !slices.Equal(f.consoleRedirects(), tt.want) {
				t.Errorf("wrote %v, begun %v, %v, now %q", wrote, begun, err, f.consoleRedirects())
			}
		})
	}
}
