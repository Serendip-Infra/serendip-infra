package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/providers/identity/oidc"
	"github.com/serendip-infra/serendip-infra/providers/identity/thunderid"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// TestPeopleAPI_Live adds a person with a role and a group through the API,
// has them choose a password, sign in to the console and change it, then
// removes the group and them, all in a throwaway ThunderID (spec 040 T009).
// Nothing kept or logged may have a password or a link. In between they open a
// terminal (its shell isn't real) and change their password with the CLI's
// binary, SERENDIP_CLI, each after entering it again (T011).
//
//	SERENDIP_PEOPLE_API_LIVE=1 SERENDIP_KUBECONFIG=... SERENDIP_CLI=... go test ./cmd/serendipd -run TestPeopleAPI_Live -v
func TestPeopleAPI_Live(t *testing.T) {
	kubeconfig, cli := os.Getenv("SERENDIP_KUBECONFIG"), os.Getenv("SERENDIP_CLI")
	if os.Getenv("SERENDIP_PEOPLE_API_LIVE") == "" || kubeconfig == "" || cli == "" {
		t.Skip("SERENDIP_PEOPLE_API_LIVE, SERENDIP_KUBECONFIG or SERENDIP_CLI isn't set")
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
	var logged bytes.Buffer
	was := log.Writer()
	log.SetOutput(io.MultiWriter(was, &logged))
	defer log.SetOutput(was)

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
	directory := &lazyDirectory{}
	directory.set(d)
	bus := event.NewInProcessBus()
	engine := reconcile.NewEngine(bus, 2*time.Second, 20*time.Second)
	access, err := newPersonAccess(ctx, db, bus, engine, directory)
	must("person access", err)
	members := identity.NewMemberships(directory.GroupsOf)
	members.ByID()
	managers := func() (identity.PeopleManager, identity.GroupManager, error) {
		pm, gm, err := directory.managers()
		return pm, members.Managing(gm), err
	}
	approvals := sqlite.NewStore[resource.ApprovalSpec, resource.ApprovalStatus](db, resource.KindApproval).SetBus(bus)
	settle := reconcile.NewApprovalReconciler(approvals, nil, reconcile.DirectoryCleanups(managers), func(ctx context.Context, kind resource.Kind, id string) (bool, error) {
		return sqlite.ResourceExists(ctx, db, kind, id)
	}, time.Now)
	go engine.Run(ctx)

	v, err := oidc.NewVerifier(oidc.Config{Issuer: issuer, Audience: thunderid.ClientID, SignInStampClaim: thunderid.SignInStampClaim,
		JWKSURL: thunderid.JWKSProxyURL(client), HTTPClient: client.HTTPClient()})
	must("verifier", err)
	rp, err := oidc.NewRelyingParty(oidc.RPConfig{Issuer: issuer, BackChannelURL: thunderid.ProxyBaseURL(client), ClientID: thunderid.ClientID,
		RedirectURL: thunderid.LoopbackRedirectURI, Verifier: v, HTTPClient: client.HTTPClient()})
	must("console login", err)
	// The confirm client is kept as serendipd keeps it, at the console's
	// usual address.
	const usual = "http://127.0.0.1:8080/auth/callback"
	confirmer, _, err := newConfirms(client, db, usual, https.EnsureConfirm).make(ctx, issuer, usual)
	must("confirm client", err)

	ts := httptest.NewUnstartedServer(nil)
	origin, err := api.ParseOrigin("http://"+ts.Listener.Addr().String(), false)
	must("origin", err)
	console := &api.Console{Handler: http.NotFoundHandler(), Origin: origin, Sessions: api.NewSessions(api.SessionConfig{}),
		Login: func() identity.LoginClient { return rp }, Confirm: func() identity.Confirmer { return confirmer }}
	owner := "t009-" + rand.Text()
	_, err = sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](db, resource.KindRoleAssignment).Create(ctx, resource.RoleAssignment{
		Metadata: resource.Metadata{Name: "ci"}, Spec: resource.RoleAssignmentSpec{Principal: resource.PrincipalRef{Type: resource.PrincipalAPIKey, ID: "ci"},
			RoleDefinitionID: policy.OwnerRoleID, Scope: resource.RootScope}})
	must("owner", err)
	// The CLI reaches ThunderID here: the issuer's own address may be another
	// cluster's on this machine.
	idp := httptest.NewUnstartedServer(nil)
	idpURL := "http://" + idp.Listener.Addr().String()
	toThunder := &httputil.ReverseProxy{
		Rewrite:   func(r *httputil.ProxyRequest) { r.Out.URL.Scheme, r.Out.URL.Host = "http", "thunderid" },
		Transport: &http.Transport{DialContext: client.ServiceDialer(thunderid.Namespace, thunderid.ServiceName, thunderid.ServicePort), DisableCompression: true},
		ModifyResponse: func(r *http.Response) error {
			if r.Request.URL.Path != "/.well-known/openid-configuration" {
				return nil
			}
			b, err := io.ReadAll(r.Body)
			r.Body.Close()
			b = bytes.ReplaceAll(b, []byte(issuer), []byte(idpURL))
			r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(b)), int64(len(b))
			r.Header.Set("Content-Length", strconv.Itoa(len(b)))
			return err
		},
	}
	idp.Config.Handler = toThunder
	idp.Start()
	defer idp.Close()
	pol, stopPolicy := api.NewPolicyEngine(db, bus)
	defer stopPolicy()
	terminals := newTerminals(db, quietShell{}, pol)
	defer stopTerminals(terminals)
	ts.Config = api.NewServer(db, bus, map[string]string{owner: "ci"}, v, nil, nil, console, api.WithPersonAccess(access), api.WithMemberships(members),
		api.WithDirectoryManagers(directory.managers), api.WithActivity(sqlite.NewActivity(db)), api.WithPolicyEngine(pol), api.WithTerminals(terminals),
		api.WithResourceMetadata(api.ResourceMetadata{Issuer: func() string { return idpURL }, CLIClient: thunderid.ClientID, ConfirmClient: thunderid.ConfirmClientID}))
	ts.Start()
	defer ts.Close()

	noFollow := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	browser := &http.Client{CheckRedirect: noFollow}
	send := func(method, path, body string, h map[string]string) (*http.Response, string) {
		t.Helper()
		r, err := http.NewRequestWithContext(ctx, method, ts.URL+path, strings.NewReader(body))
		must(path, err)
		for k, v := range h {
			r.Header.Set(k, v)
		}
		resp, err := browser.Do(r)
		must(path, err)
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		must(path, err)
		return resp, string(b)
	}
	call := func(want int, method, path string, body, into any) {
		t.Helper()
		b := []byte{}
		if body != nil {
			b, err = json.Marshal(body)
			must(path, err)
		}
		began := time.Now()
		resp, out := send(method, path, string(b), map[string]string{"Authorization": "Bearer " + owner})
		if resp.StatusCode != want {
			t.Fatalf("%s %s: %s %s", method, path, resp.Status, out)
		}
		t.Logf("ok: %s %s: %d in %s", method, path, want, time.Since(began).Round(time.Millisecond))
		if into != nil {
			must(path, json.Unmarshal([]byte(out), into))
		}
	}

	const thunder = "http://thunderid"
	hc := &http.Client{Timeout: 15 * time.Second, CheckRedirect: noFollow,
		Transport: &http.Transport{DialContext: client.ServiceDialer(thunderid.Namespace, thunderid.ServiceName, thunderid.ServicePort)}}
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
	name := "t009-" + strings.ToLower(rand.Text()[:6])
	signIn := func(authorize, password string) (url.Values, bool) {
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
			return nil, false
		}
		back, err := url.Parse(str(post("/oauth2/auth/callback", map[string]any{"assertion": s["assertion"], "authId": u.Query().Get("authId")}), "redirect_uri"))
		must("callback", err)
		return back.Query(), true
	}
	// through goes by a page that sends the browser to sign in, and back.
	through := func(page, cookie, password string) (session string, ok bool) {
		t.Helper()
		resp, _ := send("GET", page, "", map[string]string{"Cookie": cookie})
		q, ok := signIn(resp.Header.Get("Location"), password)
		if !ok {
			return "", false
		}
		pre := resp.Cookies()[0]
		resp, _ = send("GET", "/auth/callback?"+q.Encode(), "", map[string]string{"Cookie": pre.Name + "=" + pre.Value + "; " + cookie})
		for _, c := range resp.Cookies() {
			if c.Name == api.SessionCookie && c.Value != "" {
				return c.Name + "=" + c.Value, true
			}
		}
		return cookie, cookie != ""
	}

	// The settings, a group, and a person in it with a role.
	call(201, "PUT", "/v1/signin/settings", map[string]any{"spec": map[string]any{"privacyUrl": "https://example.com/privacy"}}, nil)
	var group struct{ ID string }
	call(201, "POST", "/v1/groups", map[string]any{"name": name + "-group", "description": "T009 & co"}, &group)
	defer func() { _ = d.RemoveGroup(context.WithoutCancel(ctx), group.ID) }()
	call(200, "PUT", "/v1/groups/"+group.ID, map[string]any{"description": "T009's"}, nil)
	var made struct {
		Person       struct{ ID string }
		PasswordLink struct{ URL string }
		Problems     []any
	}
	call(201, "POST", "/v1/people", map[string]any{"username": name, "name": "Tee Nine", "email": name + "@example.com", "groups": []string{group.ID},
		"roles": []any{map[string]any{"roleDefinitionId": policy.ReaderRoleID, "scope": resource.RootScope}}}, &made)
	ann := made.Person.ID
	defer func() { _ = d.RemovePerson(context.WithoutCancel(ctx), ann) }()
	check("added without a problem", len(made.Problems) == 0 && made.PasswordLink.URL != "", made.Problems)
	var person struct {
		Username string
		Groups   []struct{ ID string }
	}
	call(200, "GET", "/v1/people/"+ann, nil, &person)
	check("they're in the group", person.Username == name && len(person.Groups) == 1 && person.Groups[0].ID == group.ID, person)
	call(409, "POST", "/v1/people", map[string]any{"username": name, "email": "x" + name + "@example.com"}, nil)

	// They choose a password with the link.
	choose := func(link, password string) bool {
		t.Helper()
		lu, err := url.Parse(link)
		must("link", err)
		s := post("/flow/execute", map[string]any{"executionId": lu.Query().Get("executionId"), "inputs": map[string]string{"inviteToken": lu.Query().Get("inviteToken")}})
		if str(s, "challengeToken") == "" {
			return false
		}
		s = post("/flow/execute", map[string]any{"executionId": s["executionId"], "challengeToken": s["challengeToken"], "action": "set", "inputs": map[string]string{"password": password}})
		return str(s, "flowStatus") == "COMPLETE"
	}
	first, second := "Pass#"+rand.Text(), "Other#"+rand.Text()
	// A role given meanwhile ends the link; a new one works.
	var given struct{ PasswordLinksCancelled int }
	call(201, "POST", "/v1/authorization/roleAssignments", map[string]any{"spec": map[string]any{"principal": map[string]any{"type": "person", "id": ann},
		"roleDefinitionId": policy.ContributorRoleID, "scope": resource.RootScope}}, &given)
	check("a new role cancelled the link", given.PasswordLinksCancelled == 1 && !choose(made.PasswordLink.URL, "Never#"+rand.Text()), given)
	var link struct{ URL string }
	call(200, "POST", "/v1/people/"+ann+"/passwordLink", nil, &link)
	check("they chose a password", choose(link.URL, first), nil)
	time.Sleep(1500 * time.Millisecond) // ThunderID counts in seconds

	// The console: their account, and a new password once the old is proven.
	cookie, ok := through("/auth/login", "", first)
	check("signed in to the console", ok && cookie != "", nil)
	as := func(method, path, body string) (int, string) {
		t.Helper()
		resp, out := send(method, path, body, map[string]string{"Cookie": cookie, api.CSRFHeader: "1", "Origin": origin.String()})
		return resp.StatusCode, out
	}
	code, out := as("GET", "/v1/account", "")
	check("their account", code == 200 && strings.Contains(out, name) && strings.Contains(out, `"managed":true`), out)
	change := `{"password":"` + second + `"}`
	code, out = as("POST", "/v1/account/password", change)
	check("the old password is asked for first", code == 403 && strings.Contains(out, api.ProblemConfirmSignIn), out)
	_, ok = through("/auth/confirm?return=/", cookie, first)
	check("they proved it", ok, nil)
	code, out = as("POST", "/v1/account/password", change)
	check("a new password is set", code == 200 && strings.Contains(out, `"signedOut":true`), out)
	code, _ = as("GET", "/v1/session", "")
	check("and they're signed out", code == 401, code)
	time.Sleep(3 * time.Second) // the provider gets the new stamp
	_, ok = through("/auth/login", "", first)
	check("the old password doesn't work", !ok, nil)
	cookie, ok = through("/auth/login", "", second)
	check("the new one does", ok && cookie != "", nil)

	// What the CLI gets from ThunderID, for a client.
	type held struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		IDToken      string `json:"id_token"`
	}
	tokens := func(clientID, password string) (h held) {
		t.Helper()
		verifier := rand.Text() + rand.Text()
		sum := sha256.Sum256([]byte(verifier))
		q, ok := signIn(idpURL+"/oauth2/authorize?"+url.Values{"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {thunderid.LoopbackRedirectURI}, "scope": {"openid"},
			"state": {"s"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}, "prompt": {"login"}, "max_age": {"0"}}.Encode(), password)
		if !ok {
			t.Fatalf("no sign-in through %s", clientID)
		}
		resp, err := hc.PostForm(thunder+"/oauth2/token", url.Values{"grant_type": {"authorization_code"}, "client_id": {clientID}, "code": {q.Get("code")},
			"redirect_uri": {thunderid.LoopbackRedirectURI}, "code_verifier": {verifier}})
		must("token", err)
		defer resp.Body.Close()
		must("token", json.NewDecoder(resp.Body).Decode(&h))
		return h
	}

	// A terminal takes the password again (criterion 12).
	actx := audit.WithActor(ctx, "test")
	env, err := sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment).Create(actx,
		resource.Environment{Metadata: resource.Metadata{Name: "dev"}, Spec: resource.EnvironmentSpec{Terminals: true}})
	must("environment", err)
	app, err := sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](db, resource.KindDeployment).Create(actx, resource.Deployment{
		Metadata: resource.Metadata{Name: "web", OwnerRefs: []resource.OwnerRef{{Kind: resource.KindEnvironment, ID: env.Metadata.ID}}}})
	must("deployment", err)
	call(201, "POST", "/v1/authorization/roleAssignments", map[string]any{"spec": map[string]any{"principal": map[string]any{"type": "person", "id": ann},
		"roleDefinitionId": policy.TerminalUserRoleID, "scope": resource.RootScope}}, nil)
	atTerminals := "/v1/deployments/" + app.Metadata.ID + "/terminals"
	mine, proof := tokens(thunderid.ClientID, second), tokens(thunderid.ConfirmClientID, second)
	check("the proof's client gives no refresh token", proof.IDToken != "" && proof.RefreshToken == "", nil)
	// Someone else, with a proof of their own.
	first2, was2 := "Else#"+rand.Text(), name
	name += "-b"
	var other struct {
		Person       struct{ ID string }
		PasswordLink struct{ URL string }
	}
	call(201, "POST", "/v1/people", map[string]any{"username": name, "email": name + "@example.com"}, &other)
	defer func() { _ = d.RemovePerson(context.WithoutCancel(ctx), other.Person.ID) }()
	check("someone else chose a password", choose(other.PasswordLink.URL, first2), nil)
	theirs := tokens(thunderid.ConfirmClientID, first2)
	name = was2
	open := func(proof string) (int, string) {
		t.Helper()
		h := map[string]string{"Authorization": "Bearer " + mine.AccessToken}
		if proof != "" {
			h[api.SignInProofHeader] = proof
		}
		resp, out := send("POST", atTerminals, "{}", h)
		return resp.StatusCode, out
	}
	for _, tt := range []struct{ what, proof string }{{"no proof", ""}, {"a normal sign-in's ID token", mine.IDToken}, {"its access token", mine.AccessToken}, {"someone else's proof", theirs.IDToken}} {
		code, out := open(tt.proof)
		check("a terminal with "+tt.what+" is refused", code == 403 && strings.Contains(out, api.ProblemConfirmSignIn), out)
	}
	code, out = open(proof.IDToken)
	check("with their own it opens", code == 201, out)
	resp, _ := send("GET", "/v1/session", "", map[string]string{"Authorization": "Bearer " + proof.IDToken})
	check("a proof signs nobody in", resp.StatusCode == 401, resp.Status)
	resp, _ = send("GET", "/v1/session", "", map[string]string{"Authorization": "Bearer " + proof.AccessToken})
	check("nor does the token beside it", resp.StatusCode == 401, resp.Status)
	code, out = as("POST", atTerminals, "{}")
	check("the console asks too", code == 403 && strings.Contains(out, api.ProblemConfirmSignIn), out)
	_, ok = through("/auth/confirm?return=/", cookie, second)
	check("they proved it there", ok, nil)
	code, out = as("POST", atTerminals, "{}")
	check("and it opens", code == 201, out)

	// Their password, changed with the CLI: signed in as serendip login leaves it.
	third := "Third#" + rand.Text()
	cliDir := t.TempDir()
	for file, doc := range map[string]any{
		"credentials.json": map[string]any{"server": ts.URL, "issuer": idpURL, "clientId": thunderid.ClientID, "accessToken": mine.AccessToken,
			"refreshToken": mine.RefreshToken, "expiry": time.Now().Add(time.Hour)},
		"trusted-servers.json": map[string]string{ts.URL: idpURL}} {
		b, err := json.Marshal(doc)
		must(file, err)
		must(file, os.WriteFile(filepath.Join(cliDir, file), b, 0o600))
	}
	run := exec.CommandContext(ctx, cli, "account", "password", "--password-stdin", "--no-browser")
	run.Env = append(os.Environ(), "SERENDIP_CONFIG_DIR="+cliDir, "SERENDIP_SERVER="+ts.URL, "SERENDIP_TOKEN=", "SERENDIP_API_KEY=")
	in, err := run.StdinPipe()
	must("cli", err)
	shown, err := run.StderrPipe()
	must("cli", err)
	must("cli", run.Start())
	_, err = io.WriteString(in, third+"\n")
	must("cli", err)
	said := ""
	for b := make([]byte, 4<<10); !strings.Contains(said, "Paste"); {
		n, err := shown.Read(b)
		said += string(b[:n])
		if err != nil {
			t.Fatalf("the CLI: %v: %s", err, said)
		}
	}
	for _, word := range strings.Fields(said) {
		if strings.HasPrefix(word, idpURL) {
			q, ok := signIn(word, second)
			check("the CLI's link takes the old password", ok, nil)
			_, err = io.WriteString(in, thunderid.LoopbackRedirectURI+"?"+q.Encode()+"\n")
			must("cli", err)
		}
	}
	rest, _ := io.ReadAll(shown)
	err = run.Wait()
	check("the CLI changed it", err == nil && strings.Contains(string(rest), "signed out everywhere"), string(rest))
	check("and showed no secret", !strings.Contains(said+string(rest), third) && !strings.Contains(said+string(rest), "eyJ"), nil)
	resp, _ = send("GET", "/v1/session", "", map[string]string{"Authorization": "Bearer " + mine.AccessToken})
	check("the CLI is signed out", resp.StatusCode == 401, resp.Status)
	time.Sleep(3 * time.Second) // the provider gets the new stamp
	_, ok = through("/auth/login", "", second)
	check("the second password doesn't work", !ok, nil)
	second = third
	cookie, ok = through("/auth/login", "", second)
	check("the third does", ok && cookie != "", nil)

	// Out of the group, then all of it removed.
	reconcileAll := func() {
		t.Helper()
		open, err := sqlite.ListApprovals(ctx, db, sqlite.ApprovalQuery{Unsettled: true})
		must("approvals", err)
		for _, a := range open {
			must("clean up", settle.Reconcile(ctx, graph.ResourceRef{Kind: resource.KindApproval, ID: a.Metadata.ID}))
		}
		open, err = sqlite.ListApprovals(ctx, db, sqlite.ApprovalQuery{Unsettled: true})
		must("approvals", err)
		check("every Approval is settled", len(open) == 0, open)
	}
	call(204, "DELETE", "/v1/groups/"+group.ID+"/members/"+ann, nil, nil)
	reconcileAll()
	call(200, "PUT", "/v1/groups/"+group.ID+"/members/"+ann, nil, nil)
	call(204, "DELETE", "/v1/groups/"+group.ID, nil, nil)
	call(200, "POST", "/v1/people/"+ann+"/block", nil, nil)
	call(200, "POST", "/v1/people/"+ann+"/unblock", nil, nil)
	call(204, "DELETE", "/v1/people/"+ann, nil, nil)
	code, _ = as("GET", "/v1/session", "")
	check("removed: refused at once", code == 401, code)
	reconcileAll()
	call(404, "GET", "/v1/people/"+ann, nil, nil)
	call(404, "GET", "/v1/groups/"+group.ID, nil, nil)
	_, ok = through("/auth/login", "", second)
	check("they can't sign in any more", !ok, nil)

	// Nothing secret was kept.
	var kept strings.Builder
	for _, q := range []string{`SELECT coalesce(before,'') || coalesce(after,'') || coalesce(policy_decision,'') FROM audit_log`, `SELECT spec || status || name FROM resources`} {
		rows, err := db.Query(q)
		must("read the store", err)
		for rows.Next() {
			var s string
			must("read the store", rows.Scan(&s))
			kept.WriteString(s)
		}
		must("read the store", rows.Err())
		rows.Close()
	}
	_, activity := send("GET", "/v1/activity?limit=100", "", map[string]string{"Authorization": "Bearer " + owner})
	check("Activity has them", strings.Contains(activity, name), activity)
	for where, text := range map[string]string{"the store": kept.String(), "the log": logged.String(), "Activity": activity} {
		for what, secret := range map[string]string{"the first password": first, "the second": second, "a link": "inviteToken", "a token": "eyJ"} {
			check(where+" has no trace of "+what, !strings.Contains(text, secret), "found")
		}
	}
}
