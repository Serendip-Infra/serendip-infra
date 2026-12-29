package api_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/core/terminal"
)

// echoShell shows what's typed, and "exit" ends it.
type echoShell struct {
	r *io.PipeReader
	w *io.PipeWriter

	mu    sync.Mutex
	typed []byte
	sizes []terminal.Size
}

func (s *echoShell) Read(p []byte) (int, error) { return s.r.Read(p) }
func (s *echoShell) Write(p []byte) (int, error) {
	s.mu.Lock()
	s.typed = append(s.typed, p...)
	s.mu.Unlock()
	if string(p) == "exit" {
		s.w.Close()
		return len(p), nil
	}
	return s.w.Write(p)
}
func (s *echoShell) Resize(z terminal.Size) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sizes = append(s.sizes, z)
	return nil
}
func (s *echoShell) Close() error { s.r.Close(); return s.w.CloseWithError(errors.New("closed")) }

// shells is the platform: one instance, "web-1".
type shells struct {
	mu   sync.Mutex
	last *echoShell
}

func (s *shells) TerminalInstances(context.Context, resource.Deployment, resource.Environment) ([]terminal.Instance, error) {
	return []terminal.Instance{{Name: "web-1", Containers: []string{"main"}}}, nil
}

func (s *shells) OpenTerminal(context.Context, resource.Deployment, resource.Environment, terminal.Place, string, terminal.Size) (terminal.Conn, error) {
	r, w := io.Pipe()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.last = &echoShell{r: r, w: w}
	return s.last, nil
}

func (s *shells) EndMarked(context.Context, resource.Deployment, resource.Environment, terminal.Place, string) error {
	return nil
}

func (s *shells) shell() *echoShell {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}

// signedInAs takes the console's tokens for the owner's, and forgets "gone".
type signedInAs struct {
	fakeAuthn
	mu   sync.Mutex
	gone string
}

func (a *signedInAs) Authenticate(ctx context.Context, token string) (identity.Principal, error) {
	a.mu.Lock()
	gone := a.gone
	a.mu.Unlock()
	if token == gone {
		return identity.Principal{}, identity.ErrInvalidCredential
	}
	if strings.HasPrefix(token, "at-") {
		return identity.Principal{Subject: "sub-1", Name: "owner"}, nil
	}
	return a.fakeAuthn.Authenticate(ctx, strings.TrimSuffix(token, "-renewed"))
}

type terminalWorld struct {
	*authzWorld
	shells        *shells
	m             *terminal.Manager
	authn         *signedInAs
	clk           *clock
	cf            *fakeConfirmer
	noProof       bool // requests carry no proof that their person is there
	url           string
	path          string // the Deployment's terminals
	noTerm        string // of one whose Environment doesn't allow them
	deployment    string
	client        *http.Client
	consoleServer http.Handler
}

func newTerminalWorld(t *testing.T, overTLS bool, opts ...api.ServerOption) *terminalWorld {
	t.Helper()
	w := &terminalWorld{shells: &shells{}, clk: &clock{t: time.Unix(1_800_000_000, 0)}}
	w.authzWorld = newAuthzWorld(t, func(w *authzWorld) {
		w.grant("tok-owner", policy.OwnerRoleID, "projA")
		w.grant("tok-mixed", policy.TerminalUserRoleID, "projA")
		w.grant("tok-reader", policy.ReaderRoleID, "projA")
		w.grant("tok-contrib", policy.ContributorRoleID, "projA")
	})
	grant(t, w.db, resource.PrincipalPerson, "sub-1", policy.OwnerRoleID, resource.RootScope)
	ctx := t.Context()
	envs := sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](w.db, resource.KindEnvironment).SetBus(w.bus)
	dev, err := envs.Get(ctx, w.id["dev"])
	if err != nil {
		t.Fatal(err)
	}
	dev.Spec.Terminals = true
	if _, err := envs.Update(ctx, dev); err != nil {
		t.Fatal(err)
	}
	deploys := sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](w.db, resource.KindDeployment).SetBus(w.bus)
	deploy := func(comp, env string) string {
		id, err := create(ctx, deploys, resource.Metadata{Name: comp + "-" + env, OwnerRefs: []resource.OwnerRef{
			{Kind: resource.KindComponent, ID: w.id[comp]}, {Kind: resource.KindEnvironment, ID: w.id[env]}}})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	w.deployment = deploy("devweb", "dev")
	w.path = "/v1/deployments/" + w.deployment + "/terminals"
	w.noTerm = "/v1/deployments/" + deploy("web", "prod") + "/terminals"

	engine, stop := api.NewPolicyEngine(w.db, w.bus)
	t.Cleanup(stop)
	w.m = terminal.NewManager(terminal.Config{Opener: w.shells, Store: sqlite.NewTerminals(w.db), Deployments: deploys.Get, Environments: envs.Get, Decide: engine.Decide})
	w.authn = &signedInAs{fakeAuthn: fakeAuthn{tokens: people}}
	origin, err := api.ParseOrigin(testOrigin, false)
	if err != nil {
		t.Fatal(err)
	}
	fl := &fakeLogin{clk: w.clk}
	w.cf = &fakeConfirmer{subject: "sub-1", at: w.clk.Now()}
	confirm := func() identity.Confirmer {
		if w.cf == nil {
			return nil
		}
		return w.cf
	}
	console := &api.Console{Handler: http.NotFoundHandler(), Origin: origin, Login: func() identity.LoginClient { return fl },
		Confirm: confirm, TLSConfirm: confirm,
		Sessions: api.NewSessions(api.SessionConfig{Now: w.clk.Now}), Now: w.clk.Now}
	srv := api.NewServer(w.db, w.bus, map[string]string{"key-ci": "ci"}, w.authn, nil, nil, console, append(opts, api.WithPolicyEngine(engine), api.WithTerminals(w.m))...)
	w.consoleServer = srv.Handler
	// Short enough that a stream outliving them is seen.
	srv.ReadTimeout, srv.WriteTimeout = 300*time.Millisecond, 300*time.Millisecond
	ts := httptest.NewUnstartedServer(nil)
	ts.Config = srv
	if ts.EnableHTTP2 = overTLS; overTLS {
		ts.StartTLS()
	} else {
		ts.Start()
	}
	w.url, w.client = ts.URL, ts.Client()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := w.m.Stop(ctx); err != nil {
			t.Error(err)
		}
		ts.Close()
	})
	return w
}

// call answers a request's status and body.
func (w *terminalWorld) call(token, method, path string, body any) (int, string) {
	w.t.Helper()
	resp := w.raw(token, method, path, body)
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		w.t.Error(err)
	}
	return resp.StatusCode, string(b)
}

func (w *terminalWorld) raw(token, method, path string, body any) *http.Response {
	w.t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		w.t.Fatal(err)
	}
	r, err := http.NewRequest(method, w.url+path, bytes.NewReader(b))
	if err != nil {
		w.t.Fatal(err)
	}
	r.Header.Set("Authorization", "Bearer "+token)
	if !w.noProof {
		r.Header.Set(api.SignInProofHeader, "proof:"+people[strings.TrimSuffix(token, "-renewed")].Subject)
	}
	resp, err := w.client.Do(r)
	if err != nil {
		w.t.Fatal(err)
	}
	return resp
}

func (w *terminalWorld) open(token string) string {
	w.t.Helper()
	code, body := w.call(token, "POST", w.path, map[string]any{"cols": 100, "rows": 30})
	var s struct{ ID, Instance, Container string }
	if code != http.StatusCreated || json.Unmarshal([]byte(body), &s) != nil || s.Instance != "web-1" || s.Container != "main" {
		w.t.Fatalf("open = %d %s", code, body)
	}
	return w.path + "/" + s.ID
}

type shownLine struct {
	Output       []byte
	End, Message string
}

// read is a session's output so far, and next waits for its next line.
func (w *terminalWorld) read(token, session string) (next func() shownLine) {
	w.t.Helper()
	resp := w.raw(token, "GET", session+"/output", nil)
	if resp.StatusCode != http.StatusOK {
		w.t.Fatalf("output = %s", resp.Status)
	}
	w.t.Cleanup(func() { resp.Body.Close() })
	lines := bufio.NewScanner(resp.Body)
	return func() shownLine {
		w.t.Helper()
		var l shownLine
		if !lines.Scan() || json.Unmarshal(lines.Bytes(), &l) != nil {
			w.t.Fatalf("the stream broke: %v %q", lines.Err(), lines.Text())
		}
		return l
	}
}

func typing(seq int, s string) map[string]any {
	return map[string]any{"seq": seq, "data": []byte(s)}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("never: %s", what)
		}
	}
}

// A session over both protocols: opened, typed in, resized, ended, and longer
// than the server's ordinary time limits.
func TestTerminal_Session(t *testing.T) {
	for name, tls := range map[string]bool{"http1": false, "http2": true} {
		t.Run(name, func(t *testing.T) {
			w := newTerminalWorld(t, tls)
			if code, body := w.call("tok-owner", "GET", w.path, nil); code != http.StatusOK || strings.TrimSpace(body) != `{"instances":[{"name":"web-1","containers":["main"]}]}` {
				t.Errorf("instances = %d %s", code, body)
			}
			s := w.open("tok-owner")
			next := w.read("tok-owner", s)
			time.Sleep(700 * time.Millisecond) // past ReadTimeout and WriteTimeout, twice
			if code, body := w.call("tok-owner", "POST", s+"/input", typing(1, "ls\x00\xff")); code != http.StatusNoContent {
				t.Fatalf("input = %d %s", code, body)
			}
			if l := next(); string(l.Output) != "ls\x00\xff" {
				t.Errorf("shown %+v", l)
			}
			time.Sleep(700 * time.Millisecond)
			for _, z := range []map[string]any{{"seq": 2, "cols": 120, "rows": 40}, {"seq": 1, "cols": 10, "rows": 10}} {
				if code, body := w.call("tok-owner", "POST", s+"/size", z); code != http.StatusNoContent {
					t.Errorf("size = %d %s", code, body)
				}
			}
			if z := w.shells.shell().sizes; len(z) != 1 || z[0] != (terminal.Size{Cols: 120, Rows: 40}) {
				t.Errorf("sizes %v, want only the newest", z)
			}
			if code, _ := w.call("tok-owner", "GET", s+"/output", nil); code != http.StatusConflict {
				t.Errorf("a second reader = %d", code)
			}
			if code, body := w.call("tok-owner", "POST", s+"/input", map[string]any{"seq": 2, "data": []byte("\x1b[1;1R"), "answer": true}); code != http.StatusNoContent {
				t.Errorf("a screen's answer = %d %s", code, body)
			}
			if l := next(); string(l.Output) != "\x1b[1;1R" {
				t.Errorf("shown %+v", l)
			}
			w.call("tok-owner", "POST", s+"/input", typing(3, "exit"))
			if l := next(); l.End != "exited" || l.Message == "" {
				t.Errorf("end %+v", l)
			}
			eventually(t, "the session is forgotten", func() bool {
				code, _ := w.call("tok-owner", "POST", s+"/input", typing(4, "x"))
				return code == http.StatusNotFound
			})
		})
	}
}

// Input that overtakes other input is typed in order, and once.
func TestTerminal_InputInOrder(t *testing.T) {
	w := newTerminalWorld(t, false)
	s := w.open("tok-owner")
	next := w.read("tok-owner", s)
	var wg sync.WaitGroup
	for _, seq := range []int{5, 3, 4, 2, 2, 5, 1} {
		wg.Go(func() {
			if code, body := w.call("tok-owner", "POST", s+"/input", typing(seq, string(rune('a'+seq-1)))); code != http.StatusNoContent {
				t.Errorf("input %d = %d %s", seq, code, body)
			}
		})
		time.Sleep(20 * time.Millisecond)
	}
	var shown []byte
	for len(shown) < 5 {
		shown = append(shown, next().Output...)
	}
	wg.Wait()
	sh := w.shells.shell()
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if string(shown) != "abcde" || string(sh.typed) != "abcde" {
		t.Errorf("shown %q, typed %q", shown, sh.typed)
	}
	for name, body := range map[string]any{"no seq": typing(0, "x"), "nothing": typing(6, ""), "too much": typing(6, strings.Repeat("x", 65<<10)), "unknown": map[string]any{"seq": 6, "text": "x"}} {
		if code, _ := w.call("tok-owner", "POST", s+"/input", body); code != http.StatusBadRequest {
			t.Errorf("%s = %d", name, code)
		}
	}
}

// Who may not (criterion 15), each with its reason and a refusal recorded.
func TestTerminal_Refused(t *testing.T) {
	w := newTerminalWorld(t, false)
	people["tok-owner-ai"] = identity.Principal{Subject: "sub-owner", Name: "owner", Via: "serendip-mcp"}
	t.Cleanup(func() { delete(people, "tok-owner-ai") })
	for name, tt := range map[string]struct{ token, path, why string }{
		"Reader":            {"tok-reader", w.path, policy.ActionDeploymentTerminal},
		"Contributor":       {"tok-contrib", w.path, policy.ActionDeploymentTerminal},
		"their assistant":   {"tok-owner-ai", w.path, "only a person"},
		"an API key":        {"key-ci", w.path, "only a person"},
		"not allowed there": {"tok-owner", w.noTerm, "doesn't allow terminals"},
	} {
		if code, body := w.call(tt.token, "GET", tt.path, nil); code != http.StatusForbidden || !strings.Contains(body, tt.why) {
			t.Errorf("%s, instances = %d %s", name, code, body)
		}
		before := w.refusals()
		if code, body := w.call(tt.token, "POST", tt.path, map[string]any{}); code != http.StatusForbidden || !strings.Contains(body, tt.why) {
			t.Errorf("%s, open = %d %s", name, code, body)
		}
		if n := w.refusals() - before; n != 1 {
			t.Errorf("%s: %d refusals recorded", name, n)
		}
	}
}

func (w *terminalWorld) refusals() (n int) {
	w.t.Helper()
	if err := w.db.QueryRow(`SELECT count(*) FROM audit_log WHERE kind = 'Deployment' AND result = ?`, audit.ResultRefused).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

// confirmPassword has the browser with cookie enter its person's password again.
func confirmPassword(t *testing.T, h http.Handler, cookie *http.Cookie) {
	t.Helper()
	r := req("GET", "/auth/confirm?return=/", nil)
	r.AddCookie(cookie)
	started := serve(h, r)
	to, err := url.Parse(started.Header().Get("Location"))
	if err != nil || to.Path != "/confirm" {
		t.Fatalf("confirm: %d to %s", started.Code, to)
	}
	callback(h, to.Query().Get("state"), "c", cookieFrom(started, "serendip_login"))
}

// Spec 040 criterion 12: a terminal takes the password again, in the console
// and with a token.
func TestTerminal_NeedsThePasswordAgain(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(io.Discard) })
	w := newTerminalWorld(t, false)
	w.noProof = true
	now := w.clk.Now()
	open := func(proof string) (int, string) {
		t.Helper()
		r, err := http.NewRequest("POST", w.url+w.path, strings.NewReader(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Authorization", "Bearer tok-owner")
		if proof != "" {
			r.Header.Set(api.SignInProofHeader, proof)
		}
		resp, err := w.client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	const mine = "proof:sub-owner"
	for _, tt := range []struct {
		name, proof string
		at          time.Time
		err         error
		code        int
		why         string
	}{
		{"nothing", "", now, nil, 403, "entering your password again"},
		{"their own sign-in", "tok-owner", now, nil, 403, "wasn't confirmed"},
		{"someone else's", "proof:sub-mixed", now, nil, 403, "Someone else"},
		{"an old one", mine, now.Add(-5 * time.Minute), nil, 403, "more than 5 minutes"},
		{"one from the future", mine, now.Add(2 * time.Minute), nil, 403, "clock differs"},
		{"while the provider doesn't answer", mine, now, reconcile.ErrProviderNotReady, 503, "isn't ready"},
		{"theirs", mine, now.Add(-5*time.Minute + time.Second), nil, 201, "web-1"},
	} {
		w.cf.at, w.cf.err = tt.at, tt.err
		before := w.refusals()
		code, body := open(tt.proof)
		if n, want := w.refusals()-before, map[bool]int{true: 1}[tt.code == 403 && tt.proof != ""]; n != want {
			t.Errorf("%s: %d refusals recorded, want %d", tt.name, n, want)
		}
		if code != tt.code || !strings.Contains(body, tt.why) || (code == 403) != strings.Contains(body, api.ProblemConfirmSignIn) {
			t.Errorf("%s: %d %s", tt.name, code, body)
		}
		if shell := w.shells.shell(); (shell != nil) != (tt.code == 201) {
			t.Errorf("%s: a shell was started: %v", tt.name, shell != nil)
		}
	}
	if strings.Contains(logged.String(), "proof:") {
		t.Errorf("a proof is in the log: %s", logged.String())
	}
	// Only opening it asks: an open one goes on after the 5 minutes.
	if code, _ := w.call("tok-owner", "GET", w.path, nil); code != http.StatusOK {
		t.Errorf("the instances = %d", code)
	}

	w.cf.at, w.cf.err = now, nil
	h := w.consoleServer
	cookie := signIn(t, h)
	console := func(want int) {
		t.Helper()
		got := apiCall(h, "POST", w.path, cookie, []byte(`{}`))
		if got.Code != want || (want == 403) != strings.Contains(got.Body.String(), api.ProblemConfirmSignIn) {
			t.Errorf("the console: %d %s, want %d", got.Code, got.Body, want)
		}
	}
	console(403)
	// A header is no way round the console's own proof.
	r := req("POST", w.path, []byte(`{}`))
	r.AddCookie(cookie)
	r.Header.Set(api.CSRFHeader, "1")
	r.Header.Set("Origin", testOrigin)
	r.Header.Set(api.SignInProofHeader, "proof:sub-1")
	if got := serve(h, r); got.Code != http.StatusForbidden {
		t.Errorf("the console with a header: %d", got.Code)
	}
	confirmPassword(t, h, cookie)
	w.clk.Advance(5*time.Minute - time.Second)
	console(201)
	w.clk.Advance(time.Second)
	console(403)

	w.cf = nil // the provider's side isn't ready
	if code, body := open(mine); code != 503 {
		t.Errorf("not ready: %d %s", code, body)
	}
}

// Another person's session isn't found, whatever they may do, nor is one's
// own under another Deployment.
func TestTerminal_OnlyYours(t *testing.T) {
	w := newTerminalWorld(t, false)
	s := w.open("tok-owner")
	other := w.noTerm + strings.TrimPrefix(s, w.path)
	for _, part := range []struct {
		method, name string
		body         any
	}{{"GET", "/output", nil}, {"POST", "/input", typing(1, "x")}, {"POST", "/size", map[string]any{"seq": 1, "cols": 9, "rows": 9}}, {"POST", "/close", nil}} {
		if code, _ := w.call("tok-mixed", part.method, s+part.name, part.body); code != http.StatusNotFound {
			t.Errorf("someone else's %s = %d", part.name, code)
		}
		if code, _ := w.call("tok-owner", part.method, other+part.name, part.body); code != http.StatusNotFound {
			t.Errorf("%s under another Deployment = %d", part.name, code)
		}
	}
	if code, _ := w.call("tok-owner", "POST", s+"/close", nil); code != http.StatusNoContent {
		t.Errorf("their own close = %d", code)
	}
	if n := len(w.shells.shell().typed); n != 0 {
		t.Errorf("%d bytes were typed", n)
	}
}

// Another website can't open or use a terminal through a signed-in browser
// (criterion 18), and a terminal doesn't keep a sign-in alive.
func TestTerminal_FromTheConsole(t *testing.T) {
	w := newTerminalWorld(t, false)
	h := w.consoleServer
	cookie := signIn(t, h)
	confirmPassword(t, h, cookie)
	opened := apiCall(h, "POST", w.path, cookie, []byte(`{}`))
	var s struct{ ID string }
	if opened.Code != http.StatusCreated || json.Unmarshal(opened.Body.Bytes(), &s) != nil {
		t.Fatalf("open = %d %s", opened.Code, opened.Body)
	}
	session := w.path + "/" + s.ID
	for name, spoil := range map[string]func(*http.Request){
		"no header":      func(r *http.Request) { r.Header.Del(api.CSRFHeader) },
		"foreign origin": func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") },
		"no origin":      func(r *http.Request) { r.Header.Del("Origin") },
	} {
		for _, path := range []string{w.path, session + "/input", session + "/size", session + "/close"} {
			r := req("POST", path, []byte(`{}`))
			r.AddCookie(cookie)
			r.Header.Set(api.CSRFHeader, "1")
			r.Header.Set("Origin", testOrigin)
			spoil(r)
			if got := serve(h, r); got.Code != http.StatusForbidden {
				t.Errorf("%s, POST %s = %d", name, path, got.Code)
			}
		}
	}
	for _, path := range []string{w.path, session + "/output"} {
		r := req("GET", path, nil)
		r.AddCookie(cookie)
		if got := serve(h, r); got.Code != http.StatusForbidden {
			t.Errorf("no header, GET %s = %d", path, got.Code)
		}
	}
	if b, _ := json.Marshal(typing(1, "ls")); apiCall(h, "POST", session+"/input", cookie, b).Code != http.StatusNoContent {
		t.Error("the console's own input was refused")
	}
}

// A shell's end is said to be signing out when that came first, which shows
// what the session knows of the sign-in: the console's, and the newest token.
func TestTerminal_SignedOut(t *testing.T) {
	w := newTerminalWorld(t, false)
	gone := func(token string) {
		w.authn.mu.Lock()
		defer w.authn.mu.Unlock()
		w.authn.gone = token
	}
	for want, last := range map[string]string{"exited": "tok-owner", "signedOut": "tok-owner-renewed"} {
		s := w.open("tok-owner")
		next := w.read("tok-owner", s)
		if code, _ := w.call("tok-owner-renewed", "POST", s+"/size", map[string]any{"seq": 1, "cols": 80, "rows": 24}); code != http.StatusNoContent {
			t.Fatalf("size = %d", code)
		}
		gone(last)
		w.shells.shell().w.Close()
		if l := next(); l.End != want {
			t.Errorf("without %s: %+v, want %s", last, l, want)
		}
		gone("")
	}

	h := w.consoleServer
	cookie := signIn(t, h)
	confirmPassword(t, h, cookie)
	opened := apiCall(h, "POST", w.path, cookie, []byte(`{}`))
	var s struct{ ID string }
	if opened.Code != http.StatusCreated || json.Unmarshal(opened.Body.Bytes(), &s) != nil {
		t.Fatalf("open = %d %s", opened.Code, opened.Body)
	}
	session, err := w.m.Session(s.ID, "sub-1")
	if err != nil {
		t.Fatal(err)
	}
	if out := apiCall(h, "POST", "/auth/logout", cookie, nil); out.Code >= 400 {
		t.Fatalf("sign out = %d", out.Code)
	}
	w.shells.shell().w.Close()
	<-session.Done()
	if r := session.Reason(); r != terminal.SignedOut {
		t.Errorf("after signing out: %q", r)
	}
}

// What's typed and shown is in no log and nowhere in the store (criterion 16).
func TestTerminal_NothingKept(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(io.Discard) })
	w := newTerminalWorld(t, false)
	const secret = "hunter2-planted"
	s := w.open("tok-owner")
	next := w.read("tok-owner", s)
	w.call("tok-owner", "POST", s+"/input", typing(1, secret))
	if l := next(); string(l.Output) != secret {
		t.Fatalf("shown %+v", l)
	}
	if _, body := w.call("tok-owner", "POST", s+"/input", `{"`+secret); strings.Contains(body, secret) {
		t.Errorf("an error repeats it: %s", body)
	}
	w.call("tok-owner", "POST", s+"/close", nil)
	next()
	eventually(t, "its end is recorded", func() bool {
		var n int
		return w.db.QueryRow(`SELECT count(*) FROM audit_log WHERE kind = 'Deployment' AND after LIKE '%"closed"%'`).Scan(&n) == nil && n == 1
	})
	rows, err := w.db.Query(`SELECT coalesce(before,'') || coalesce(after,'') || coalesce(policy_decision,'') FROM audit_log`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var kept string
		if err := rows.Scan(&kept); err != nil || strings.Contains(kept, secret) {
			t.Errorf("kept: %s %v", kept, err)
		}
	}
	if strings.Contains(logged.String(), secret) {
		t.Errorf("logged: %s", logged.String())
	}
}
