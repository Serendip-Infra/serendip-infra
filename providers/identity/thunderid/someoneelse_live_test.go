package thunderid

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// TestSomeoneElse_Live is someone with an account and a password link of their
// own who names another person in the fields they send: the other's password
// must stay as it was, and nobody may be signed in as them. It uses the flows
// that are installed, adds three people and takes them away again:
//
//	SERENDIP_SETUP_LIVE=1 SERENDIP_KUBECONFIG=... go test ./providers/identity/thunderid -run TestSomeoneElse_Live -v
func TestSomeoneElse_Live(t *testing.T) {
	kubeconfig := os.Getenv("SERENDIP_KUBECONFIG")
	if os.Getenv("SERENDIP_SETUP_LIVE") == "" || kubeconfig == "" {
		t.Skip("SERENDIP_SETUP_LIVE or SERENDIP_KUBECONFIG isn't set")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	must := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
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
	hc := noRedirects(managementClient(client))
	token, _, err := d.Credential().token(ctx, tunnelBase, hc, []string{issuer})
	must("sign in as serendipd", err)

	type person struct {
		id, name, email, stamp, password string
	}
	run := func(bearer string, body map[string]any) (s flowStep, err error) {
		err = callJSON(ctx, hc, http.MethodPost, tunnelBase+"/flow/execute", bearer, body, &s)
		return s, err
	}
	link := func(p *person) url.Values {
		t.Helper()
		p.stamp = rand.Text()
		must("stamp", callJSON(ctx, hc, http.MethodPut, tunnelBase+"/users/"+p.id, token, map[string]any{"type": "Person", "ouId": defaultOUID,
			"attributes": map[string]any{"username": p.name, "email": p.email, "name": "X", linkStamp: p.stamp}}, nil))
		s, err := run(token, map[string]any{"flowType": "USER_ONBOARDING", "verbose": true})
		must("start the link flow", err)
		s, err = run(token, map[string]any{"executionId": s.ExecutionID, "challengeToken": s.ChallengeToken, "action": linkMakeAction,
			"inputs": map[string]string{"username": p.name, linkStamp: p.stamp}})
		must("make a link", err)
		u, err := url.Parse(s.Data.Additional.InviteLink)
		must("the link", err)
		if !u.Query().Has("inviteToken") {
			t.Fatal("no link in the answer")
		}
		return u.Query()
	}
	// use sets a password by a link, with more fields than its pages have.
	use := func(l url.Values, password string, atOpen, atSet map[string]string) string {
		in := maps.Clone(atOpen)
		if in == nil {
			in = map[string]string{}
		}
		in["inviteToken"] = l.Get("inviteToken")
		s, err := run("", map[string]any{"executionId": l.Get("executionId"), "inputs": in})
		if err != nil || !s.asks("password") {
			return "refused at the link"
		}
		in = maps.Clone(atSet)
		if in == nil {
			in = map[string]string{}
		}
		in["password"] = password
		s, err = run("", map[string]any{"executionId": s.ExecutionID, "challengeToken": s.ChallengeToken, "action": "set", "inputs": in})
		if err != nil || s.Status != "COMPLETE" {
			return "refused at the password"
		}
		return "set"
	}
	// signIn answers whose sign-in it became, or "".
	signIn := func(clientID string, inputs map[string]string) string {
		t.Helper()
		jar, err := cookiejar.New(nil)
		must("cookies", err)
		b := *hc
		b.Jar = jar
		_, challenge, err := pkcePair()
		must("pkce", err)
		loc, _, err := probe(ctx, &b, tunnelBase+"/oauth2/authorize?"+url.Values{"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {LoopbackRedirectURI},
			"scope": {"openid"}, "state": {"x"}, "code_challenge": {challenge}, "code_challenge_method": {"S256"}}.Encode())
		must("authorize", err)
		u, err := url.Parse(loc)
		must("authorize", err)
		var s flowStep
		must("open the page", callJSON(ctx, &b, http.MethodPost, tunnelBase+"/flow/execute", "", map[string]any{"executionId": u.Query().Get("executionId")}, &s))
		var got flowStep
		_ = callJSON(ctx, &b, http.MethodPost, tunnelBase+"/flow/execute", "", map[string]any{"executionId": s.ExecutionID, "challengeToken": s.ChallengeToken,
			"action": credentialsAction, "inputs": inputs}, &got)
		if got.Assertion == "" {
			return ""
		}
		var claims struct {
			Sub string `json:"sub"`
		}
		parts := strings.Split(got.Assertion, ".")
		if len(parts) != 3 {
			t.Fatalf("an assertion of %d parts", len(parts))
		}
		raw, err := base64.RawURLEncoding.DecodeString(parts[1])
		must("the assertion", err)
		must("the assertion", json.Unmarshal(raw, &claims))
		if claims.Sub == "" {
			t.Fatal("an assertion without a subject")
		}
		return claims.Sub
	}
	add := func(what string) *person {
		t.Helper()
		p := &person{name: "else-" + strings.ToLower(rand.Text()[:8]), password: "Own#" + rand.Text()}
		p.email = p.name + "@example.com"
		var made struct {
			ID string `json:"id"`
		}
		must("add "+what, callJSON(ctx, hc, http.MethodPost, tunnelBase+"/users", token, map[string]any{"type": "Person", "ouId": defaultOUID,
			"attributes": map[string]any{"username": p.name, "email": p.email, "name": "X"}}, &made))
		p.id = made.ID
		t.Cleanup(func() {
			var gone flowStep
			if err := callJSON(context.WithoutCancel(ctx), hc, http.MethodPost, tunnelBase+"/flow/execute", token,
				map[string]any{"flowId": removeFlowID, "inputs": map[string]string{"subject": p.id}}, &gone); err != nil || gone.Status != "COMPLETE" {
				t.Errorf("take away %s: %v", what, err)
			}
		})
		return p
	}

	attacker, linked, never := add("the attacker"), add("a victim with a link"), add("a victim who never had one")
	for _, p := range []*person{attacker, linked} {
		if got := use(link(p), p.password, nil, nil); got != "set" {
			t.Fatalf("their own link: %s", got)
		}
		if got := signIn(ClientID, map[string]string{signInName: p.name, "password": p.password}); got != p.id {
			t.Fatalf("signed in as %q, not %q", got, p.id)
		}
	}
	link(linked) // and one that waits

	disguises := func(v *person) map[string]map[string]string {
		return map[string]map[string]string{
			"username":                  {"username": v.name},
			"username, empty stamp":     {"username": v.name, linkStamp: ""},
			"username, attacker's":      {"username": v.name, linkStamp: attacker.stamp},
			"email":                     {"email": v.email},
			"username and email":        {"username": v.name, "email": v.email},
			"login_hint":                {signInName: v.name},
			"their ID":                  {"userID": v.id, "userId": v.id, "sub": v.id, "subject": v.id},
			"all of it":                 {"username": v.name, linkStamp: "", "email": v.email, signInName: v.name, "userID": v.id, "sub": v.id, "subject": v.id},
			"all but the stamp's field": {"username": v.name, "email": v.email, signInName: v.name, "userID": v.id, "sub": v.id, "subject": v.id},
		}
	}
	for who, v := range map[string]*person{"who had a link": linked, "who never did": never} {
		for how := range disguises(v) {
			for where, at := range map[string][2]bool{"opening it": {true, false}, "setting it": {false, true}, "both": {true, true}} {
				password, own := "Taken#"+rand.Text(), link(attacker)
				var sent [2]map[string]string
				for i := range at {
					if at[i] {
						sent[i] = disguises(v)[how] // with the stamp of the link just made
					}
				}
				got := use(own, password, sent[0], sent[1])
				if signIn(ClientID, map[string]string{signInName: v.name, "password": password}) != "" {
					t.Errorf("TAKEN OVER: a victim %s, by %s when %s", who, how, where)
				}
				if got == "set" {
					attacker.password = password // it was the attacker's own
				}
				t.Logf("a victim %s, by %s when %s: %s", who, how, where, got)
			}
		}
	}
	if got := signIn(ClientID, map[string]string{signInName: linked.name, "password": linked.password}); got != linked.id {
		t.Errorf("the victim's own password stopped working: %q", got)
	}
	if got := signIn(ClientID, map[string]string{signInName: attacker.name, "password": attacker.password}); got != attacker.id {
		t.Fatalf("the attacker's own password: %q", got)
	}

	// Signing in, and proving a password again before a terminal.
	for _, clientID := range []string{ClientID, ConfirmClientID} {
		if got := signIn(clientID, map[string]string{signInName: attacker.name, "password": attacker.password}); got != attacker.id {
			t.Fatalf("%s: signed in as %q with nothing added, not %q", clientID, got, attacker.id)
		}
		for how, extra := range disguises(linked) {
			for name, base := range map[string]string{"their own name": attacker.name, "the victim's name": linked.name, "the victim's email": linked.email} {
				in := maps.Clone(extra)
				if name != "their own name" { // the disguise is the attacker's then
					in = maps.Clone(disguises(attacker)[how])
				}
				in[signInName], in["password"] = base, attacker.password
				got := signIn(clientID, in)
				if got != "" && got != attacker.id {
					t.Errorf("SIGNED IN AS %s: %s, with %s and %s", got, clientID, name, how)
				}
				t.Logf("%s, with %s and %s: let in as themselves %t", clientID, name, how, got == attacker.id)
			}
		}
	}
}
