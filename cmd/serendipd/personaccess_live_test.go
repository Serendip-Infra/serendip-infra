package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/core/terminal"
	"github.com/serendip-infra/serendip-infra/providers/identity/oidc"
	"github.com/serendip-infra/serendip-infra/providers/identity/thunderid"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// quietShell is a platform with one instance, whose shell says nothing.
type quietShell struct {
	r *io.PipeReader
	w *io.PipeWriter
}

func (quietShell) TerminalInstances(context.Context, resource.Deployment, resource.Environment) ([]terminal.Instance, error) {
	return []terminal.Instance{{Name: "web-1", Containers: []string{"main"}}}, nil
}
func (quietShell) OpenTerminal(context.Context, resource.Deployment, resource.Environment, terminal.Place, string, terminal.Size) (terminal.Conn, error) {
	r, w := io.Pipe()
	return quietShell{r, w}, nil
}
func (quietShell) EndMarked(context.Context, resource.Deployment, resource.Environment, terminal.Place, string) error {
	return nil
}
func (s quietShell) Read(p []byte) (int, error)  { return s.r.Read(p) }
func (s quietShell) Write(p []byte) (int, error) { return len(p), nil }
func (s quietShell) Resize(terminal.Size) error  { return nil }
func (s quietShell) Close() error                { return s.w.Close() }

// TestPersonAccess_Live blocks a person and signs them out everywhere, with
// real tokens of a throwaway ThunderID in the console, the CLI, the API and an
// assistant, and with an open terminal (spec 040 criteria 4 and 5). Only the
// app behind the terminal isn't real. SERENDIP_CLI is the CLI's binary.
//
//	SERENDIP_ACCESS_LIVE=1 SERENDIP_KUBECONFIG=... SERENDIP_CLI=... go test ./cmd/serendipd -run TestPersonAccess_Live -v
func TestPersonAccess_Live(t *testing.T) {
	kubeconfig, cli := os.Getenv("SERENDIP_KUBECONFIG"), os.Getenv("SERENDIP_CLI")
	if os.Getenv("SERENDIP_ACCESS_LIVE") == "" || kubeconfig == "" || cli == "" {
		t.Skip("SERENDIP_ACCESS_LIVE, SERENDIP_KUBECONFIG or SERENDIP_CLI isn't set")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	must := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	check := func(what string, ok bool, got any) {
		t.Helper()
		if ok {
			t.Logf("ok: %s", what)
		} else {
			t.Errorf("%s: %v", what, got)
		}
	}

	// serendipd's parts, as wiring.go puts them together.
	cfg, err := kubernetes.LoadConfig(kubeconfig)
	must("kubeconfig", err)
	client, err := kubernetes.NewClient(cfg)
	must("client", err)
	dep, err := thunderid.NewDeployer(client, kubeconfig)
	must("deployer", err)
	issuer, err := dep.InstalledIssuer(ctx)
	must("issuer", err)
	db, _ := openStore(t)
	https := thunderid.NewHTTPS(dep, thunderid.HTTPSOptions{})
	newIdentitySetup(db, https.EnsureSetup).keep(ctx, issuer)
	d := thunderid.NewDirectory(client, dep.Credential(), issuer)
	directory := &lazyDirectory{} // set later: until then the provider is "down"
	bus := event.NewInProcessBus()
	engine := reconcile.NewEngine(bus, 2*time.Second, 20*time.Second)
	access, err := newPersonAccess(ctx, db, bus, engine, directory)
	must("person access", err)
	go engine.Run(ctx)
	people := sqlite.NewStore[resource.PersonAccessSpec, resource.PersonAccessStatus](db, resource.KindPersonAccess).SetBus(bus)
	writer := reconcile.NewPersonAccessWriter(people, access)
	v, err := oidc.NewVerifier(oidc.Config{Issuer: issuer, Audience: thunderid.ClientID, DelegateClients: []string{thunderid.DelegateClientID},
		SignInStampClaim: thunderid.SignInStampClaim, JWKSURL: thunderid.JWKSProxyURL(client), HTTPClient: client.HTTPClient()})
	must("verifier", err)
	rp, err := oidc.NewRelyingParty(oidc.RPConfig{Issuer: issuer, BackChannelURL: thunderid.ProxyBaseURL(client), ClientID: thunderid.ClientID,
		RedirectURL: thunderid.LoopbackRedirectURI, Verifier: v, HTTPClient: client.HTTPClient()})
	must("console login", err)
	confirmer, _, err := newConfirms(client, db, "http://127.0.0.1:8080/auth/callback", https.EnsureConfirm).make(ctx, issuer, "http://127.0.0.1:8080/auth/callback")
	must("confirm client", err)

	// An app with a terminal, and a person who may open it.
	name, password := "t008-"+strings.ToLower(rand.Text()[:6]), "Pass#"+rand.Text()
	ann, err := d.AddPerson(ctx, identity.NewPerson{Username: name, Email: name + "@example.com"})
	must("add a person", err)
	defer func() { must("clean up the person", d.RemovePerson(context.WithoutCancel(ctx), ann.ID)) }()
	actx := audit.WithActor(ctx, "test")
	env, err := sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment).Create(actx,
		resource.Environment{Metadata: resource.Metadata{Name: "dev"}, Spec: resource.EnvironmentSpec{Terminals: true}})
	must("environment", err)
	app, err := sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](db, resource.KindDeployment).Create(actx, resource.Deployment{
		Metadata: resource.Metadata{Name: "web", OwnerRefs: []resource.OwnerRef{{Kind: resource.KindEnvironment, ID: env.Metadata.ID}}}})
	must("deployment", err)
	_, err = sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](db, resource.KindRoleAssignment).Create(actx, resource.RoleAssignment{
		Metadata: resource.Metadata{Name: "ann"}, Spec: resource.RoleAssignmentSpec{Principal: resource.PrincipalRef{Type: resource.PrincipalPerson, ID: ann.ID},
			RoleDefinitionID: policy.OwnerRoleID, Scope: resource.RootScope}})
	must("role", err)
	pol, stopPolicy := api.NewPolicyEngine(db, bus)
	defer stopPolicy()
	terminals := newTerminals(db, quietShell{}, pol)
	defer stopTerminals(terminals)

	ts := httptest.NewUnstartedServer(nil)
	origin, err := api.ParseOrigin("http://"+ts.Listener.Addr().String(), false)
	must("origin", err)
	console := &api.Console{Handler: http.NotFoundHandler(), Origin: origin, Sessions: api.NewSessions(api.SessionConfig{}),
		Login: func() identity.LoginClient { return rp }, Confirm: func() identity.Confirmer { return confirmer }}
	ts.Config = api.NewServer(db, bus, nil, v, nil, nil, console, api.WithPolicyEngine(pol), api.WithTerminals(terminals), api.WithMCP(), api.WithPersonAccess(access))
	ts.Start()
	defer ts.Close()

	// ThunderID, reached as a browser reaches it.
	const thunder = "http://thunderid"
	hc := &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{DialContext: client.ServiceDialer(thunderid.Namespace, thunderid.ServiceName, thunderid.ServicePort)},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	post := func(path string, body any) map[string]any {
		t.Helper()
		b, err := json.Marshal(body)
		must(path, err)
		resp, err := hc.Post(thunder+path, "application/json", bytes.NewReader(b))
		must(path, err)
		defer resp.Body.Close()
		out := map[string]any{}
		must(path, json.NewDecoder(resp.Body).Decode(&out))
		return out
	}
	str := func(m map[string]any, k string) string { s, _ := m[k].(string); return s }
	// signIn enters the password at an authorize address, and answers the
	// query the browser comes back with.
	signIn := func(authorize string) url.Values {
		t.Helper()
		u, err := url.Parse(authorize)
		must("authorize", err)
		resp, err := hc.Get(thunder + u.RequestURI())
		must("authorize", err)
		resp.Body.Close()
		u, err = resp.Location()
		must("authorize", err)
		s := post("/flow/execute", map[string]any{"executionId": u.Query().Get("executionId")})
		s = post("/flow/execute", map[string]any{"executionId": s["executionId"], "challengeToken": s["challengeToken"], "action": "action_001",
			"inputs": map[string]string{"login_hint": name, "password": password}})
		if str(s, "assertion") == "" {
			t.Fatalf("the password isn't taken: %v", s["error"])
		}
		back, err := url.Parse(str(post("/oauth2/auth/callback", map[string]any{"assertion": s["assertion"], "authId": u.Query().Get("authId")}), "redirect_uri"))
		must("callback", err)
		return back.Query()
	}
	tokens := func(form url.Values) map[string]any {
		t.Helper()
		resp, err := hc.PostForm(thunder+"/oauth2/token", form)
		must("token", err)
		defer resp.Body.Close()
		out := map[string]any{}
		must("token", json.NewDecoder(resp.Body).Decode(&out))
		if str(out, "access_token") == "" {
			t.Fatalf("no token: %s %v", resp.Status, out["error"])
		}
		return out
	}
	token := func(form url.Values) (access, refresh string) {
		t.Helper()
		out := tokens(form)
		return str(out, "access_token"), str(out, "refresh_token")
	}
	verifier := rand.Text() + rand.Text()
	sum := sha256.Sum256([]byte(verifier))
	code := func() string { // what the CLI's sign-in comes back with
		t.Helper()
		to, err := rp.AuthCodeURL(ctx, "s", "n", base64.RawURLEncoding.EncodeToString(sum[:]))
		must("authorize", err)
		return signIn(to).Get("code")
	}
	redeem := func(code string) (string, string) {
		t.Helper()
		return token(url.Values{"grant_type": {"authorization_code"}, "client_id": {thunderid.ClientID}, "code": {code}, "redirect_uri": {thunderid.LoopbackRedirectURI}, "code_verifier": {verifier}})
	}
	renew := func(refresh string) (string, string) {
		t.Helper()
		return token(url.Values{"grant_type": {"refresh_token"}, "client_id": {thunderid.ClientID}, "refresh_token": {refresh}})
	}
	exchange := func(tok string) string {
		t.Helper()
		out, _ := token(url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:token-exchange"}, "client_id": {thunderid.DelegateClientID},
			"subject_token": {tok}, "subject_token_type": {"urn:ietf:params:oauth:token-type:access_token"}})
		return out
	}

	link, err := d.PasswordLink(ctx, ann.ID)
	must("link", err)
	lu, err := url.Parse(link.URL)
	must("link", err)
	s := post("/flow/execute", map[string]any{"executionId": lu.Query().Get("executionId"), "inputs": map[string]string{"inviteToken": lu.Query().Get("inviteToken")}})
	s = post("/flow/execute", map[string]any{"executionId": s["executionId"], "challengeToken": s["challengeToken"], "action": "set", "inputs": map[string]string{"password": password}})
	check("she chose a password", str(s, "flowStatus") == "COMPLETE", s["error"])

	// Serendip, each way in.
	browser := &http.Client{CheckRedirect: hc.CheckRedirect}
	send := func(method, path string, body string, h map[string]string) *http.Response {
		t.Helper()
		r, err := http.NewRequestWithContext(ctx, method, ts.URL+path, strings.NewReader(body))
		must(path, err)
		for k, v := range h {
			r.Header.Set(k, v)
		}
		resp, err := browser.Do(r)
		must(path, err)
		return resp
	}
	status := func(method, path, body string, h map[string]string) int {
		t.Helper()
		resp := send(method, path, body, h)
		resp.Body.Close()
		return resp.StatusCode
	}
	bearer := func(tok string) map[string]string { return map[string]string{"Authorization": "Bearer " + tok} }
	consoleSignIn := func() (cookie, to string) {
		t.Helper()
		resp := send("GET", "/auth/login", "", nil)
		resp.Body.Close()
		q := signIn(resp.Header.Get("Location"))
		pre := resp.Cookies()[0]
		resp = send("GET", "/auth/callback?"+q.Encode(), "", map[string]string{"Cookie": pre.Name + "=" + pre.Value})
		resp.Body.Close()
		for _, c := range resp.Cookies() {
			if c.Name == api.SessionCookie && c.Value != "" {
				cookie = c.Name + "=" + c.Value
			}
		}
		return cookie, resp.Header.Get("Location")
	}
	type held struct{ token, refresh, assistant, cookie, cliDir string }
	hold := func() held {
		t.Helper()
		var h held
		h.token, h.refresh = redeem(code())
		h.assistant = exchange(h.token)
		h.cookie, _ = consoleSignIn()
		// The CLI's stored sign-in, as `serendip login` leaves it.
		cliTok, cliRefresh := redeem(code())
		h.cliDir = t.TempDir()
		b, err := json.Marshal(map[string]any{"server": ts.URL, "issuer": issuer, "clientId": thunderid.ClientID, "accessToken": cliTok, "refreshToken": cliRefresh, "expiry": time.Now().Add(time.Hour)})
		must("cli", err)
		must("cli", os.WriteFile(filepath.Join(h.cliDir, "credentials.json"), b, 0o600))
		return h
	}
	runCLI := func(h held) (bool, string) {
		c := exec.CommandContext(ctx, cli, "--server", ts.URL, "whoami")
		c.Env = append(os.Environ(), "SERENDIP_CONFIG_DIR="+h.cliDir, "SERENDIP_SERVER="+ts.URL, "SERENDIP_TOKEN=", "SERENDIP_API_KEY=")
		out, err := c.CombinedOutput()
		return err == nil, strings.TrimSpace(string(out))
	}
	// ways are what each way in answers with h.
	ways := func(when string, h held, want int) {
		t.Helper()
		got := map[string]int{
			"API":       status("GET", "/v1/session", "", bearer(h.token)),
			"assistant": status("GET", "/v1/session", "", bearer(h.assistant)),
			"console":   status("GET", "/v1/session", "", map[string]string{"Cookie": h.cookie, api.CSRFHeader: "1"}),
		}
		for way, code := range got {
			check(fmt.Sprintf("%s: %s is %d", when, way, want), code == want, code)
		}
		ok, out := runCLI(h)
		check(fmt.Sprintf("%s: the CLI: %s", when, out), ok == (want == 200) && (ok || strings.Contains(out, "signed out") || strings.Contains(out, "blocked")), out)
		mcp := status("POST", api.MCPPath, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, map[string]string{"Authorization": "Bearer " + h.assistant, "Content-Type": "application/json", "Accept": "application/json, text/event-stream"})
		check(fmt.Sprintf("%s: MCP answers %d", when, mcp), (mcp == 401) == (want == 401), mcp)
	}
	openTerminal := func(h held) (ended func() (string, time.Duration)) {
		t.Helper()
		path := "/v1/deployments/" + app.Metadata.ID + "/terminals"
		// She entered her password again, as the CLI has her do.
		q := signIn(issuer + "/oauth2/authorize?" + url.Values{"response_type": {"code"}, "client_id": {thunderid.ConfirmClientID}, "redirect_uri": {thunderid.LoopbackRedirectURI},
			"scope": {"openid"}, "state": {"s"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}}.Encode())
		proof := tokens(url.Values{"grant_type": {"authorization_code"}, "client_id": {thunderid.ConfirmClientID}, "code": {q.Get("code")},
			"redirect_uri": {thunderid.LoopbackRedirectURI}, "code_verifier": {verifier}})
		with := bearer(h.token)
		with[api.SignInProofHeader] = str(proof, "id_token")
		resp := send("POST", path, `{}`, with)
		var made struct{ ID string }
		must("open a terminal", json.NewDecoder(resp.Body).Decode(&made))
		resp.Body.Close()
		out := send("GET", path+"/"+made.ID+"/output", "", bearer(h.token))
		check("a terminal is open", out.StatusCode == 200, out.Status)
		return func() (string, time.Duration) {
			began := time.Now()
			defer out.Body.Close()
			b, _ := io.ReadAll(out.Body)
			return strings.TrimSpace(string(b)), time.Since(began)
		}
	}
	settled := func() bool {
		for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
			pa, err := people.Get(ctx, ann.ID)
			must("status", err)
			c := pa.Status.Conditions
			if pa.Status.ObservedStamp == pa.Spec.SignInStamp && len(c) == 1 && c[0].Status == resource.ConditionTrue {
				return true
			}
		}
		return false
	}

	// ThunderID doesn't renew a sign-in from the second the password was set in.
	time.Sleep(1500 * time.Millisecond)
	first := hold()
	ways("signed in", first, 200)
	ended, heldCode := openTerminal(first), code()

	// The provider is still "down": signing out counts all the same.
	_, err = writer.SignOut(ctx, ann.ID)
	must("sign out everywhere", err)
	end, took := ended()
	check(fmt.Sprintf("the terminal closed after %s", took.Round(time.Millisecond)), strings.Contains(end, "signedOut") && took < 3*time.Second, end)
	ways("signed out", first, 401)
	renewed, again := renew(first.refresh)
	check("a refreshed token is refused", status("GET", "/v1/session", "", bearer(renewed)) == 401, nil)
	check("and an assistant's made from it", status("GET", "/v1/session", "", bearer(exchange(renewed))) == 401, nil)
	cookie, to := consoleSignIn()
	check("a new sign-in waits for the provider", cookie == "" && strings.Contains(to, "signed_out"), to)
	directory.set(d)
	check("the provider ended them and has the stamp", settled(), nil)
	stale, _ := redeem(heldCode)
	check("a code from before, redeemed after, is refused", status("GET", "/v1/session", "", bearer(stale)) == 401, nil)
	renewed, _ = renew(again)
	check("refreshed again: still refused", status("GET", "/v1/session", "", bearer(renewed)) == 401, nil)

	second := hold()
	ways("signed in again", second, 200)
	ways("the first sign-in", first, 401)
	ended = openTerminal(second)
	_, err = writer.Block(ctx, ann.ID)
	must("block", err)
	end, took = ended()
	check(fmt.Sprintf("the terminal closed after %s", took.Round(time.Millisecond)), strings.Contains(end, "signedOut") && took < 3*time.Second, end)
	ways("blocked", second, 401)
	check("blocked: the provider has it", settled(), nil)
	cookie, to = consoleSignIn()
	check("blocked: the password doesn't help", cookie == "" && strings.Contains(to, "blocked"), to)
	_, err = writer.Unblock(ctx, ann.ID)
	must("unblock", err)
	third := hold()
	ways("unblocked", third, 200)
	ended = openTerminal(third)
	ways("a sign-in from before the block", second, 401)
	_, err = writer.SignOut(ctx, ann.ID)
	must("sign out", err)
	ended() // or the server waits for it
}
