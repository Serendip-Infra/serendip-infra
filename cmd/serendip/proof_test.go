package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/identity"
)

// fakeProofs takes "proof-1", which the fake issuer gives, as the owner's.
type fakeProofs struct{ identity.Confirmer }

func (fakeProofs) Proved(_ context.Context, proof string) (string, time.Time, error) {
	if proof != "proof-1" {
		return "", time.Time{}, identity.ErrInvalidCredential
	}
	return "sub-owner", time.Now(), nil
}

// entersPassword plays the browser of someone who enters their password again:
// it goes back to the CLI with code. asked counts how often.
func entersPassword(t *testing.T, listen, code string, asked *int) func(string) error {
	return func(link string) error {
		*asked++
		u, err := url.Parse(link)
		if err != nil {
			return err
		}
		q := u.Query()
		if q.Get("client_id") != "serendip-confirm" || q.Get("prompt") != "login" || q.Get("max_age") != "0" || q.Get("code_challenge_method") != "S256" {
			t.Errorf("link = %s", link)
		}
		go func() {
			resp, err := http.Get("http://" + listen + "/callback?" + url.Values{"code": {code}, "state": {q.Get("state")}}.Encode())
			if err != nil {
				t.Error(err)
				return
			}
			defer resp.Body.Close()
			if b, _ := io.ReadAll(resp.Body); code == "again" && !strings.Contains(string(b), "Password confirmed") {
				t.Errorf("the browser shows %s", b)
			}
		}()
		return nil
	}
}

// trust has the world's CLI know the identity provider, as serendip login does.
func (w *world) trust() {
	w.t.Helper()
	b, _ := json.Marshal(map[string]string{w.serverURL(): w.issuer.url()})
	if err := os.WriteFile(trustedPath(w.dir), b, 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func TestAccountPassword(t *testing.T) {
	const password = "correct horse battery"
	args := []string{"account", "password", "--password-stdin"}
	run := func(w *world, code string, args ...string) (result, int) {
		listen, asked := freePort(t), 0
		r := w.cliWith(asOwner, strings.NewReader(password+"\n"), loginOptions{listen: listen, openBrowser: entersPassword(t, listen, code, &asked)}, args...)
		return r, asked
	}

	w, d := newPeopleCLI(t)
	if r, asked := run(w, "again", args...); r.code != exitError || asked != 0 || !strings.Contains(r.stderr, "run serendip login first") {
		t.Errorf("never signed in here: exit %d, asked %d times: %s", r.code, asked, r.stderr)
	}
	w.trust()
	if r, asked := run(w, "wrong", args...); r.code != exitError || asked != 1 || !strings.Contains(r.stderr, "wasn't confirmed") {
		t.Errorf("the provider refused: exit %d, asked %d times: %s", r.code, asked, r.stderr)
	}
	if r, asked := run(w, "again", "account", "password", "--password", password); r.code != exitUsage || asked != 0 {
		t.Errorf("on the command line: exit %d %s", r.code, r.stderr)
	}
	if r, asked := run(w, "again", append(args, "--dry-run")...); r.code != exitOK || asked != 0 || strings.Contains(r.stdout, password) {
		t.Errorf("dry run: exit %d, asked %d times: %s", r.code, asked, r.stdout)
	}
	if len(d.passwords) != 0 {
		t.Fatalf("set without a proof: %v", d.passwords)
	}
	r, asked := run(w, "again", args...)
	if r.code != exitOK || asked != 1 || !strings.Contains(r.stderr, "signed out everywhere") {
		t.Errorf("exit %d, asked %d times: %s%s", r.code, asked, r.stdout, r.stderr)
	}
	if len(d.passwords) != 1 || d.passwords[0] != "at-1 "+password {
		t.Errorf("set %v", d.passwords)
	}
	for _, secret := range []string{password, "proof-1", "at-confirm", "at-1"} {
		if strings.Contains(r.stdout+r.stderr, secret) {
			t.Errorf("%q was printed", secret)
		}
	}
	files, _ := os.ReadDir(w.dir)
	for _, f := range files {
		if b, _ := os.ReadFile(w.dir + "/" + f.Name()); strings.Contains(string(b), "proof-1") || strings.Contains(string(b), password) {
			t.Errorf("%s keeps it", f.Name())
		}
	}
}

// Without a browser here, the link is opened anywhere and its end pasted back.
func TestAccountPassword_NoBrowser(t *testing.T) {
	w, d := newPeopleCLI(t)
	w.trust()
	in, typed := io.Pipe()
	out, shown := io.Pipe()
	go func() {
		io.WriteString(typed, "correct horse battery\n")
		var said strings.Builder
		b := make([]byte, 4<<10)
		for !strings.Contains(said.String(), "Paste") {
			n, err := out.Read(b)
			if err != nil {
				return
			}
			said.Write(b[:n])
		}
		go io.Copy(io.Discard, out)
		_, rest, _ := strings.Cut(said.String(), "state=")
		state, _, _ := strings.Cut(strings.Fields(rest)[0], "&")
		fmt.Fprintf(typed, "http://127.0.0.1:8250/callback?code=again&state=%s\n", state)
	}()
	r := w.cliWith(asOwner, in, loginOptions{out: shown, openBrowser: func(string) error { t.Error("a browser was opened"); return nil }},
		"account", "password", "--password-stdin", "--no-browser")
	if r.code != exitOK || len(d.passwords) != 1 {
		t.Errorf("exit %d %s, set %v", r.code, r.stderr, d.passwords)
	}
	if r := w.cli(asOwner, "", "account", "get", "--no-browser"); r.code != exitUsage {
		t.Errorf("a command that asks for no password: exit %d", r.code)
	}
	if r := w.cli(nil, "", "deployments", "terminal", "--help"); !strings.Contains(r.stdout, "--no-browser") {
		t.Errorf("help: %s", r.stdout)
	}
}

// A terminal asks once, only where one can be opened, and sends the proof with
// the request that opens it alone.
func TestTerminal_AsksForThePassword(t *testing.T) {
	for name, tt := range map[string]struct {
		may         int // what the instances answer
		code, asked int
		said        string
	}{
		"asked":              {http.StatusOK, exitOK, 1, "The shell ended."},
		"not allowed there":  {http.StatusForbidden, exitDenied, 0, "doesn't allow terminals"},
		"nothing is running": {http.StatusConflict, exitConflict, 0, "doesn't allow terminals"},
	} {
		t.Run(name, func(t *testing.T) {
			issuer := newFakeIssuer(t)
			f := &fakeTerminalServer{end: `{"end":"exited","message":"The shell ended."}`, failed: map[int64]bool{}, out: make(chan string, 16)}
			var srv *httptest.Server
			opens := 0
			srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				proof := r.Header.Get(proofHeader)
				open := r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/terminals")
				switch {
				case r.URL.Path == "/.well-known/oauth-protected-resource":
					json.NewEncoder(w).Encode(map[string]any{"resource": srv.URL, "authorization_servers": []string{issuer.url()},
						"serendip_cli_client_id": "serendip", "serendip_confirm_client_id": "serendip-confirm"})
				case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/terminals"):
					w.WriteHeader(tt.may)
					fmt.Fprint(w, `{"title":"forbidden","detail":"This environment doesn't allow terminals."}`)
				case open && proof == "":
					w.WriteHeader(http.StatusForbidden)
					fmt.Fprintf(w, `{"type":%q,"title":"enter your password again"}`, confirmSignIn)
				default:
					if (proof == "proof-1") != open {
						t.Errorf("%s %s with proof %q", r.Method, r.URL.Path, proof)
					}
					if open {
						opens++
					}
					f.ServeHTTP(w, r)
				}
			}))
			defer srv.Close()
			dir, listen, asked := t.TempDir(), freePort(t), 0
			b, _ := json.Marshal(map[string]string{srv.URL: issuer.url()})
			if err := os.WriteFile(trustedPath(dir), b, 0o600); err != nil {
				t.Fatal(err)
			}
			keys, press := io.Pipe()
			go press.Write([]byte("exit\r"))
			var out, errOut strings.Builder
			code := runWith(t.Context(), []string{"deployments", "terminal", "dep-1", "--server", srv.URL}, env{
				getenv: func(k string) string {
					return map[string]string{"SERENDIP_TOKEN": "tok", "SERENDIP_CONFIG_DIR": dir}[k]
				},
				stdin: strings.NewReader(""), stdout: &out, stderr: &errOut, screen: &fakeScreen{keys: keys, cols: 80, rows: 24},
				login: loginOptions{listen: listen, openBrowser: entersPassword(t, listen, "again", &asked), out: &errOut, timeout: 10 * time.Second},
			})
			if code != tt.code || asked != tt.asked || opens != tt.asked || !strings.Contains(errOut.String(), tt.said) || strings.Contains(errOut.String(), "proof-1") {
				t.Errorf("exit %d, asked %d times, opened %d: %s", code, asked, opens, errOut.String())
			}
		})
	}
}
