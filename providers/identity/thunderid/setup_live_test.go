package thunderid

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

func (s flowStep) asks(name string) bool {
	return slices.ContainsFunc(s.Data.Inputs, func(i struct {
		Name string `json:"identifier"`
	}) bool {
		return i.Name == name
	})
}

// TestSetup_Live sets up a throwaway ThunderID as serendipd does and goes
// through its flows (spec 040 T004). It adds a person and takes them away
// again, and edits the flows, so never run it on a cluster that's in use:
//
//	SERENDIP_SETUP_LIVE=1 SERENDIP_KUBECONFIG=... go test ./providers/identity/thunderid -run TestSetup_Live -v
func TestSetup_Live(t *testing.T) {
	kubeconfig := os.Getenv("SERENDIP_KUBECONFIG")
	if os.Getenv("SERENDIP_SETUP_LIVE") == "" || kubeconfig == "" {
		t.Skip("SERENDIP_SETUP_LIVE or SERENDIP_KUBECONFIG isn't set")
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
			t.Errorf("%s: %+v", what, got)
		}
	}
	cfg, err := kubernetes.LoadConfig(kubeconfig)
	must("kubeconfig", err)
	client, err := kubernetes.NewClient(cfg)
	must("client", err)
	d, err := NewDeployer(client, kubeconfig)
	must("deployer", err)
	issuer, err := d.InstalledIssuer(ctx)
	must("issuer", err)
	h := NewHTTPS(d, HTTPSOptions{})
	hc := noRedirects(managementClient(client))
	token, _, err := d.Credential().token(ctx, tunnelBase, hc, []string{issuer})
	must("sign in as serendipd", err)
	setUp := func(what, org string, want ...string) {
		t.Helper()
		changed, record := recorded(nil)
		must(what, h.EnsureSetup(ctx, issuer, SetupWanted{Organization: org}, record))
		check(what, slices.Equal(changed(), want), changed())
	}

	// The first run writes what isn't there yet, a second nothing.
	const org = "Ann's & Co"
	changed, record := recorded(nil)
	must("set up", h.EnsureSetup(ctx, issuer, SetupWanted{Organization: org}, record))
	t.Logf("the first run changed %q", changed())
	setUp("a second run writes nothing", org)

	// The private console's address: gone when it closes, and by the keeper
	// when it never did.
	noted, note := recorded(nil)
	private, err := NewConsole(ctx, d, 8095, note)
	must("the private console", err)
	accepts := func(what string, want bool) {
		t.Helper()
		got, err := clientAccepts(ctx, tunnelBase, hc, consoleClientID, private.URL())
		must(what, err)
		check(what, got == want, got)
	}
	must("open it", private.Allow(ctx))
	accepts("open, it's accepted", true)
	setUp("the keeper takes it away", org, SetupConsoleAddress)
	accepts("and then it isn't", false)
	must("open it again", private.Allow(ctx))
	accepts("open again, it's accepted", true)
	must("close it", private.Close(ctx))
	accepts("closed, it isn't", false)
	check("each change is noted", len(noted()) == 3, noted())
	setUp("the keeper has nothing left to do", org)

	// Changed by hand, each is put back.
	for _, f := range []struct {
		flow map[string]any
		name string
	}{{linkFlow(), SetupLinkFlow}, {signOutFlow(), SetupSignOutFlow}, {signInFlow(resource.SignInSettingsSpec{}), SetupSignInFlow}} {
		edited := map[string]any{}
		for k, v := range f.flow {
			edited[k] = v
		}
		// Its last step, moved on ThunderID's drawing of the flow.
		nodes := slices.Clone(f.flow["nodes"].([]any))
		nodes[len(nodes)-1] = node{"id": "end", "type": "END", "layout": node{"size": node{"width": 9, "height": 9}, "position": node{"x": 1, "y": 1}}}
		edited["nodes"] = nodes
		id, _, err := putFlow(ctx, tunnelBase, hc, token, f.flow, func() error { return nil })
		must("find "+f.name, err)
		must("edit "+f.name, callJSON(ctx, hc, http.MethodPut, tunnelBase+"/flows/"+id, token, edited, nil))
		setUp("put back: "+f.name, org, f.name)
	}
	var settings struct {
		Writable map[string]map[string]any `json:"writable"`
	}
	must("read the settings", callJSON(ctx, hc, http.MethodGet, tunnelBase+"/server-config/flow", token, nil, &settings))
	settings.Writable["userOnboardingFlow"]["expirySeconds"] = 60
	must("edit the settings", callJSON(ctx, hc, http.MethodPut, tunnelBase+"/server-config/flow", token, settings.Writable, nil))
	setUp("put back: the link's lifetime", org, SetupLinkSettings)
	setUp("another name", "Default", SetupOrganization)

	// Both clients, moved back to the default flow, use Serendip's again.
	signInID, _, err := putFlow(ctx, tunnelBase, hc, token, signInFlow(resource.SignInSettingsSpec{}), func() error { return nil })
	must("find the sign-in flow", err)
	flowOf := func(clientID, set string) any {
		t.Helper()
		id, err := findApplication(ctx, tunnelBase, hc, token, clientID)
		must("find "+clientID, err)
		var app map[string]any
		must("read "+clientID, callJSON(ctx, hc, http.MethodGet, tunnelBase+"/applications/"+id, token, nil, &app))
		if set != "" {
			app["authFlowId"] = set
			must("edit "+clientID, callJSON(ctx, hc, http.MethodPut, tunnelBase+"/applications/"+id, token, app, nil))
		}
		return app["authFlowId"]
	}
	for _, c := range []string{ClientID, DelegateClientID} {
		flowOf(c, defaultAuthFlowID)
	}
	setUp("put back: the clients' flow", "Default", SetupSignInUse)
	for _, c := range []string{ClientID, DelegateClientID} {
		got := flowOf(c, "")
		check(c+" uses Serendip's sign-in flow", got == signInID, got)
	}

	// A person, with no password yet.
	name := "t004-" + rand.Text()[:6]
	attributes := map[string]any{"username": name, "email": name + "@example.com", "name": "T004"}
	var person struct {
		ID string `json:"id"`
	}
	must("add a person", callJSON(ctx, hc, http.MethodPost, tunnelBase+"/users", token, map[string]any{"type": "Person", "ouId": defaultOUID, "attributes": attributes}, &person))
	defer func() {
		var gone flowStep
		err := callJSON(context.WithoutCancel(ctx), hc, http.MethodPost, tunnelBase+"/flow/execute", token,
			map[string]any{"flowId": removeFlowID, "inputs": map[string]string{"subject": person.ID}}, &gone)
		check("the person is taken away again", err == nil && gone.Status == "COMPLETE", err)
	}()
	run := func(bearer string, body map[string]any) (flowStep, error) {
		var s flowStep
		err := callJSON(ctx, hc, http.MethodPost, tunnelBase+"/flow/execute", bearer, body, &s)
		return s, err
	}
	makeLink := func() url.Values {
		t.Helper()
		stamp := rand.Text()
		attributes[linkStamp] = stamp
		must("stamp the person", callJSON(ctx, hc, http.MethodPut, tunnelBase+"/users/"+person.ID, token, map[string]any{"type": "Person", "ouId": defaultOUID, "attributes": attributes}, nil))
		s, err := run(token, map[string]any{"flowType": "USER_ONBOARDING", "verbose": true})
		must("start the link flow", err)
		s, err = run(token, map[string]any{"executionId": s.ExecutionID, "challengeToken": s.ChallengeToken, "action": linkMakeAction,
			"inputs": map[string]string{"username": name, linkStamp: stamp}})
		must("make a link", err)
		u, err := url.Parse(s.Data.Additional.InviteLink)
		if err != nil || !u.Query().Has("inviteToken") || !u.Query().Has("executionId") {
			t.Fatalf("no link: %+v, %v", s, err)
		}
		return u.Query()
	}
	open := func(link url.Values) (flowStep, error) {
		return run("", map[string]any{"executionId": link.Get("executionId"), "inputs": map[string]string{"inviteToken": link.Get("inviteToken")}})
	}
	setPassword := func(s flowStep, password string) (flowStep, error) {
		return run("", map[string]any{"executionId": s.ExecutionID, "challengeToken": s.ChallengeToken, "action": "set", "inputs": map[string]string{"password": password}})
	}
	// signIn answers whether the browser was asked for a password, and
	// whether it was let in.
	openPage := func(browser *http.Client, clientID, redirect string) flowStep {
		t.Helper()
		_, challenge, err := pkcePair()
		must("pkce", err)
		loc, _, err := probe(ctx, browser, tunnelBase+"/oauth2/authorize?"+url.Values{"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirect},
			"scope": {"openid"}, "state": {"x"}, "code_challenge": {challenge}, "code_challenge_method": {"S256"}}.Encode())
		must("authorize", err)
		u, err := url.Parse(loc)
		must("authorize", err)
		var s flowStep
		must("open the page", callJSON(ctx, browser, http.MethodPost, tunnelBase+"/flow/execute", "", map[string]any{"executionId": u.Query().Get("executionId")}, &s))
		return s
	}
	signIn := func(browser *http.Client, clientID, redirect, password string) (asked, in bool) {
		t.Helper()
		s := openPage(browser, clientID, redirect)
		if s.Assertion != "" {
			return false, true
		}
		if !s.asks("password") {
			t.Fatalf("the page asks for no password: %+v", s)
		}
		who := signInName
		if clientID == consoleClientID {
			who = "username" // ThunderID's own page
		}
		err := callJSON(ctx, browser, http.MethodPost, tunnelBase+"/flow/execute", "", map[string]any{"executionId": s.ExecutionID, "challengeToken": s.ChallengeToken,
			"action": credentialsAction, "inputs": map[string]string{who: name, "password": password}}, &s)
		return true, err == nil && s.Assertion != ""
	}
	browser := func() *http.Client {
		jar, err := cookiejar.New(nil)
		must("cookies", err)
		b := *hc
		b.Jar = jar
		return &b
	}

	// The link.
	const first, second = "First#Password1", "Second#Password2"
	earlier, latest := makeLink(), makeLink()
	s, err := open(earlier)
	check("an earlier link is refused", !s.asks("password"), err)
	_, err = open(latest)
	must("open the link", err)
	s, err = open(latest)
	check("a link opens again until it's used", err == nil && s.asks("password"), s)
	s, err = setPassword(s, first)
	check("it sets the password", err == nil && s.Status == "COMPLETE", s)
	s, err = open(latest)
	check("a used link is refused", !s.asks("password") && s.Status != "COMPLETE", err)
	asked, in := signIn(browser(), ClientID, LoopbackRedirectURI, first)
	check("they sign in through Serendip's flow", asked && in, in)

	// By email, in the same field.
	byEmail := func(s flowStep, email, password string) flowStep {
		t.Helper()
		var got flowStep
		_ = callJSON(ctx, hc, http.MethodPost, tunnelBase+"/flow/execute", "", map[string]any{"executionId": s.ExecutionID, "challengeToken": s.ChallengeToken,
			"action": credentialsAction, "inputs": map[string]string{signInName: email, "password": password}}, &got)
		return got
	}
	for _, clientID := range []string{ClientID, ConfirmClientID} {
		if clientID == ConfirmClientID {
			id, err := findApplication(ctx, tunnelBase, hc, token, clientID)
			must("find the confirm client", err)
			if id == "" {
				continue // serendipd makes it
			}
			_, err = writeConfirm(ctx, tunnelBase, hc, token, LoopbackRedirectURI)
			must("the confirm client's flow", err)
		}
		page := openPage(browser(), clientID, LoopbackRedirectURI)
		check(clientID+": the page has one field for either", len(page.Data.Inputs) == 2 && page.asks(signInName) && page.asks("password"), page)
		got := byEmail(page, name+"@example.com", first)
		check(clientID+": they sign in with their email", got.Assertion != "", got)
		page = openPage(browser(), clientID, LoopbackRedirectURI)
		unknown := byEmail(page, "nobody-"+name+"@example.com", first)
		page = openPage(browser(), clientID, LoopbackRedirectURI)
		wrong := byEmail(page, name+"@example.com", second)
		check(clientID+": a wrong email or password isn't let in, and the page stays", unknown.Assertion == "" && wrong.Assertion == "" && len(unknown.Data.Inputs) == 2 && len(wrong.Data.Inputs) == 2, wrong)
		texts := signInTexts["system"]
		check(clientID+": both get Serendip's words", texts[unknown.Error.Message.Key] == notSignedIn && texts[wrong.Error.Message.Key] == notSignedIn,
			unknown.Error.Message.Key+", "+wrong.Error.Message.Key)
		got = byEmail(wrong, name+"@example.com", first)
		check(clientID+": the right password after a wrong one", got.Assertion != "", got)
		page = openPage(browser(), clientID, LoopbackRedirectURI)
		wrong = byEmail(page, name, second)
		check(clientID+": a username with a wrong password isn't let in", wrong.Assertion == "" && texts[wrong.Error.Message.Key] == notSignedIn && len(wrong.Data.Inputs) == 2, wrong)
		// Somebody was found on the try before; that mustn't carry over.
		unknown = byEmail(wrong, "nobody-"+name, first)
		check(clientID+": nor an unknown one after it, with that person's password", unknown.Assertion == "" && len(unknown.Data.Inputs) == 2, unknown)
		got = byEmail(unknown, name, first)
		check(clientID+": and then the username with the right one", got.Assertion != "", got)
	}
	// As the browser asks, with pages: it says that the password is set, and
	// neither the link nor its form works after that.
	shown := makeLink()
	form, err := open(shown)
	must("open the link", err)
	set := map[string]any{"executionId": form.ExecutionID, "challengeToken": form.ChallengeToken, "action": "set", "inputs": map[string]string{"password": first}, "verbose": true}
	var page map[string]any
	must("set it from the page", callJSON(ctx, hc, http.MethodPost, tunnelBase+"/flow/execute", "", set, &page))
	check("the page says it's set", strings.Contains(fmt.Sprint(page), "Your password is set"), page)
	for _, token := range []any{form.ChallengeToken, page["challengeToken"]} {
		set["challengeToken"], set["inputs"] = token, map[string]string{"password": second}
		_ = callJSON(ctx, hc, http.MethodPost, tunnelBase+"/flow/execute", "", set, nil)
	}
	s, _ = open(shown)
	check("the link is used", !s.asks("password"), s)
	_, in = signIn(browser(), ClientID, LoopbackRedirectURI, second)
	check("the form, sent again, set nothing", !in, in)
	reset := makeLink()
	s, err = open(reset)
	must("open the reset", err)
	makeLink()
	s, err = setPassword(s, second)
	check("a link opened before a newer one was made is refused", s.Status != "COMPLETE", err)
	_, in = signIn(browser(), ClientID, LoopbackRedirectURI, first)
	check("the password from before still works", in, in)

	// Ending browser sign-ins: ThunderID's own console has them.
	b, console := browser(), issuer+"/console"
	_, in = signIn(b, consoleClientID, console, first)
	asked, _ = signIn(b, consoleClientID, console, first)
	check("a browser's second sign-in is silent", in && !asked, in)
	flowID, _, err := putFlow(ctx, tunnelBase, hc, token, signOutFlow(), func() error { return nil })
	must("find the sign-out flow", err)
	end := map[string]any{"flowId": flowID, "inputs": map[string]string{"subject": person.ID}}

	// Someone without permission can start neither: signed in to nothing,
	// or as this person.
	theirs, _, err := managementToken(ctx, tunnelBase, hc, issuer, name, first)
	must("the person's own token", err)
	must("their token is good", callJSON(ctx, hc, http.MethodGet, tunnelBase+"/users/me", theirs, nil, nil))
	for who, bearer := range map[string]string{"nobody": "", "a person": theirs} {
		s, err := run(bearer, end)
		check(who+" can't end sign-ins", s.Status != "COMPLETE" && len(s.Data.Actions) == 0, s)
		t.Logf("   answered %q, %v", s.Status, err)
		s, err = run(bearer, map[string]any{"flowType": "USER_ONBOARDING", "verbose": true})
		check(who+" can't start a link", len(s.Data.Inputs) == 0 && len(s.Data.Actions) == 0 && s.Status != "COMPLETE", s)
		t.Logf("   answered %q, %v", s.Status, err)
	}
	asked, _ = signIn(b, consoleClientID, console, first)
	check("the sign-in outlived them", !asked, asked)
	s, err = run(token, end)
	check("serendipd ends it", err == nil && s.Status == "COMPLETE", s)
	asked, in = signIn(b, consoleClientID, console, first)
	check("the browser is asked again, and let in", asked && in, in)
}
