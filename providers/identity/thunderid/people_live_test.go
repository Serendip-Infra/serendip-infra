package thunderid

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// TestPeople_Live manages a person and a group on a throwaway ThunderID (spec
// 040 T005). It takes both away again, and shortens links for a moment, so
// never run it on a cluster that's in use:
//
//	SERENDIP_PEOPLE_LIVE=1 SERENDIP_KUBECONFIG=... go test ./providers/identity/thunderid -run TestPeople_Live -v
func TestPeople_Live(t *testing.T) {
	kubeconfig := os.Getenv("SERENDIP_KUBECONFIG")
	if os.Getenv("SERENDIP_PEOPLE_LIVE") == "" || kubeconfig == "" {
		t.Skip("SERENDIP_PEOPLE_LIVE or SERENDIP_KUBECONFIG isn't set")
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
	dep, err := NewDeployer(client, kubeconfig)
	must("deployer", err)
	issuer, err := dep.InstalledIssuer(ctx)
	must("issuer", err)
	h := NewHTTPS(dep, HTTPSOptions{})
	setUp := func() {
		t.Helper()
		_, record := recorded(nil)
		must("set up", h.EnsureSetup(ctx, issuer, SetupWanted{}, record))
	}
	setUp()
	d := NewDirectory(client, dep.Credential(), issuer)
	hc := noRedirects(d.hc)

	// A person, whose ID is known before they ever sign in.
	name := "t005-" + strings.ToLower(rand.Text()[:6])
	ann, err := d.AddPerson(ctx, identity.NewPerson{Username: name, Name: "Ann <b> & Co", Email: strings.ToUpper(name) + "@example.com"})
	must("add a person", err)
	defer func() {
		if err := d.RemovePerson(context.WithoutCancel(ctx), ann.ID); err != nil {
			t.Errorf("clean up the person: %v", err)
		}
	}()
	check("read back as asked", ann.ID != "" && ann.Name == "Ann <b> & Co" && ann.Email == name+"@example.com" && !ann.ProviderManaged, ann)
	_, err = d.AddPerson(ctx, identity.NewPerson{Username: name, Email: "x" + name + "@example.com"})
	check("the same username is refused", errors.Is(err, identity.ErrTaken), err)
	found, err := d.ListPeople(ctx, strings.ToUpper(name), identity.Page{})
	check("found", err == nil && found.Total == 1 && found.Items[0] == ann, found)
	page, err := d.ListPeople(ctx, "", identity.Page{Offset: 1, Limit: 1})
	check("a page of one", err == nil && len(page.Items) == 1 && page.Total >= 2, page)

	// Links. open answers whether one asks for a password; set, whether it
	// took it.
	step := func(body map[string]any) flowStep {
		var s flowStep
		err := callJSON(ctx, hc, http.MethodPost, tunnelBase+flowPath, "", body, &s)
		if err != nil {
			t.Logf("   answered %v", err)
		}
		return s
	}
	open := func(l identity.PasswordLink) flowStep {
		u, err := url.Parse(l.URL)
		if err != nil || !strings.HasPrefix(l.URL, issuer+"/") {
			t.Fatal("the link isn't at the issuer's address")
		}
		return step(map[string]any{"executionId": u.Query().Get("executionId"), "inputs": map[string]string{"inviteToken": u.Query().Get("inviteToken")}})
	}
	set := func(s flowStep, password string) bool {
		return step(map[string]any{"executionId": s.ExecutionID, "challengeToken": s.ChallengeToken, "action": "set", "inputs": map[string]string{"password": password}}).Status == flowComplete
	}
	link := func() identity.PasswordLink {
		t.Helper()
		l, err := d.PasswordLink(ctx, ann.ID)
		must("make a link", err)
		return l
	}
	// signIn answers the tokens the console would get, "" when refused.
	signIn := func(password string) string {
		t.Helper()
		verifier, challenge, err := pkcePair()
		must("pkce", err)
		loc, _, err := probe(ctx, hc, tunnelBase+"/oauth2/authorize?"+url.Values{"response_type": {"code"}, "client_id": {ClientID}, "redirect_uri": {LoopbackRedirectURI},
			"scope": {"openid"}, "state": {"x"}, "code_challenge": {challenge}, "code_challenge_method": {"S256"}}.Encode())
		must("authorize", err)
		u, err := url.Parse(loc)
		must("authorize", err)
		s := step(map[string]any{"executionId": u.Query().Get("executionId")})
		if next, two := s.byUsername(); two {
			s = step(next)
		}
		s = step(map[string]any{"executionId": s.ExecutionID, "challengeToken": s.ChallengeToken, "action": credentialsAction, "inputs": map[string]string{"username": name, "password": password}})
		if s.Assertion == "" {
			return ""
		}
		var back struct {
			RedirectURI string `json:"redirect_uri"`
		}
		must("callback", callJSON(ctx, hc, http.MethodPost, tunnelBase+"/oauth2/auth/callback", "", map[string]string{"assertion": s.Assertion, "authId": u.Query().Get("authId")}, &back))
		cb, err := url.Parse(back.RedirectURI)
		must("callback", err)
		resp, err := hc.PostForm(tunnelBase+"/oauth2/token", url.Values{"grant_type": {"authorization_code"}, "client_id": {ClientID}, "code": {cb.Query().Get("code")},
			"redirect_uri": {LoopbackRedirectURI}, "code_verifier": {verifier}})
		must("token", err)
		defer resp.Body.Close()
		var tok struct {
			AccessToken string `json:"access_token"`
		}
		must("token", json.NewDecoder(resp.Body).Decode(&tok))
		return tok.AccessToken
	}
	const first, second, third = "First#Password1", "Second#Password2", "Third#Password3"
	earlier, latest := link(), link()
	check("an earlier link is refused", !open(earlier).asks("password"), nil)
	check("a new link sets the password", set(open(latest), first), nil)
	check("a used link is refused", !open(latest).asks("password"), nil)
	check("they sign in", signIn(first) != "", nil)
	reset := link()
	check("the password works until the reset is used", signIn(first) != "", nil)
	check("the reset sets another", set(open(reset), second), nil)
	check("which replaces the old one", signIn(first) == "" && signIn(second) != "", nil)

	var settings struct {
		Writable map[string]map[string]any `json:"writable"`
	}
	must("read the links' lifetime", d.get(ctx, "/server-config/flow", &settings, false))
	settings.Writable["userOnboardingFlow"]["expirySeconds"] = 3
	must("shorten it", d.call(ctx, http.MethodPut, "/server-config/flow", settings.Writable, nil))
	short := link()
	check("a short link works at first", open(short).asks("password"), nil)
	time.Sleep(5 * time.Second)
	check("an expired link is refused", !open(short).asks("password"), nil)
	setUp()

	// Their own password, with the token the console has.
	token := signIn(second)
	must("their own password", d.SetOwnPassword(ctx, token, []byte(third)))
	check("it changed", signIn(second) == "" && signIn(third) != "", nil)
	err = d.SetOwnPassword(ctx, token+"x", []byte(first))
	check("a wrong token is refused", errors.Is(err, identity.ErrInvalidCredential), err)
	must("end their sign-ins", d.EndSignIns(ctx, ann.ID))

	// Groups.
	g, err := d.AddGroup(ctx, "R & <D> "+name, "it's")
	must("add a group", err)
	defer func() {
		if err := d.RemoveGroup(context.WithoutCancel(ctx), g.ID); err != nil {
			t.Errorf("clean up the group: %v", err)
		}
	}()
	check("its name is kept as written", g.Name == "R & <D> "+name && g.Description == "it's" && !g.ProviderManaged, g)
	_, err = d.AddGroup(ctx, g.Name, "")
	check("the same name is refused", errors.Is(err, identity.ErrTaken), err)
	for range 2 {
		must("add the person", d.AddMember(ctx, g.ID, ann.ID))
	}
	g, err = d.DescribeGroup(ctx, g.ID, "it's <new>")
	check("described", err == nil && g.Name == "R & <D> "+name && g.Description == "it's <new>", err)
	in, err := d.GroupMembers(ctx, g.ID, identity.Page{})
	check("its member", err == nil && in.Total == 1 && in.Items[0] == identity.DirectoryEntry{ID: ann.ID, Name: name}, in)
	of, err := d.GroupsOfPerson(ctx, ann.ID)
	check("the person's group", err == nil && len(of) == 1 && of[0].ID == g.ID, of)
	// A group inside another: the token names both, and so must GroupsOf,
	// or moving to IDs would take roles away (T006).
	outer, err := d.AddGroup(ctx, "outer "+name, "")
	must("add an outer group", err)
	defer func() { must("clean up the outer group", d.RemoveGroup(context.WithoutCancel(ctx), outer.ID)) }()
	must("put the group in it", d.call(ctx, http.MethodPost, "/groups/"+outer.ID+"/members/add", map[string]any{"members": []memberRef{{ID: g.ID, Type: "group"}}}, nil))
	var claims struct {
		Groups []string `json:"groups"`
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.Split(signIn(third), ".")[1])
	must("read the token", err)
	must("read the token", json.Unmarshal(payload, &claims))
	reach, err := d.GroupsOf(ctx, ann.ID)
	must("the directory's groups", err)
	var named, read []string
	for i := range claims.Groups {
		named = append(named, html.UnescapeString(claims.Groups[i]))
	}
	for _, e := range reach {
		read = append(read, e.Name)
	}
	slices.Sort(named)
	slices.Sort(read)
	check("the directory answers the groups the token names", len(read) == 2 && slices.Equal(named, read), []any{named, read})
	must("take the person out", d.RemoveMember(ctx, g.ID, ann.ID))
	of, err = d.GroupsOfPerson(ctx, ann.ID)
	check("they're out", err == nil && len(of) == 0, of)
	must("add the person again", d.AddMember(ctx, g.ID, ann.ID))
	admins, err := d.ListGroups(ctx, "administrators", identity.Page{})
	must("find the administrators", err)
	check("ThunderID's administrators are marked", len(admins.Items) == 1 && admins.Items[0].ProviderManaged, admins)
	err = d.AddMember(ctx, admins.Items[0].ID, ann.ID)
	check("nobody joins them here", errors.Is(err, identity.ErrProviderManaged), err)

	// Removing.
	for range 2 {
		must("remove the person", d.RemovePerson(ctx, ann.ID))
	}
	_, err = d.GetPerson(ctx, ann.ID)
	check("the person is gone", errors.Is(err, identity.ErrUnknownSubject), err)
	in, err = d.GroupMembers(ctx, g.ID, identity.Page{})
	check("and from the group", err == nil && in.Total == 0, in)
	check("and can't sign in", signIn(third) == "", nil)
	_, err = d.PasswordLink(ctx, ann.ID)
	check("no link for them", errors.Is(err, identity.ErrUnknownSubject), err)
	for range 2 {
		must("remove the group", d.RemoveGroup(ctx, g.ID))
	}
	_, err = d.GetGroup(ctx, g.ID)
	check("the group is gone", errors.Is(err, identity.ErrUnknownGroup), err)
}
