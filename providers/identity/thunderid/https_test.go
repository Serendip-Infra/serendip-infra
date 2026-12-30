package thunderid

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

const (
	installIssuer = "http://identity.localhost:30080"
	testDomain    = "lab.example.com"
	testIssuer    = "https://identity." + testDomain
)

var testEP = reconcile.GatewayEndpoint{Name: "serendip-external", Namespace: "kgateway-system", Host: "localhost", Port: 30080}

// switchBed is a fake cluster, a fake helm and a fake ThunderID for HTTPS.
type switchBed struct {
	t    *testing.T
	kube *fakeAPI
	th   *fakeThunder
	h    *HTTPS

	mu sync.Mutex
	// publicURL is what the release has ("" is none); upgradeErr fails
	// the next upgrade, and getErr the next read of the values.
	publicURL          string
	upgradeErr, getErr error
	upgrades           int
	// used is what Use was given; useErr fails it once.
	used   []string
	useErr error
	now    time.Time
}

func newSwitchBed(t *testing.T, override string, consoleRedirects ...string) *switchBed {
	t.Helper()
	b := &switchBed{t: t, publicURL: installIssuer, now: time.Unix(1_800_000_000, 0)}
	if len(consoleRedirects) == 0 {
		consoleRedirects = []string{installIssuer + "/console"}
	}
	th, srv := newFakeThunder(t, []any{LoopbackRedirectURI, testCallback}, []any{LoopbackRedirectURI, testPostLogout})
	b.th = th.withConsole(consoleRedirects...)
	kube, client := newFake(t)
	b.kube = kube
	data, _ := json.Marshal(map[string][]byte{AdminSecretKey: []byte(th.password)})
	kube.objects[adminSecretPath] = kubernetes.Object{APIVersion: "v1", Kind: "Secret", Data: data}
	d := &Deployer{client: client, run: b.helm}
	b.h = NewHTTPS(d, HTTPSOptions{
		Override: override,
		Console: func(domain string) ConsoleRedirects {
			return ConsoleRedirects{Callback: "https://" + domain + "/auth/callback", PostLogout: "https://" + domain + "/"}
		},
		Use: func(_ context.Context, issuer, domain string) error {
			b.mu.Lock()
			defer b.mu.Unlock()
			if err := b.useErr; err != nil {
				b.useErr = nil
				return err
			}
			b.used = append(b.used, issuer+"|"+domain)
			b.th.note("use " + issuer)
			return nil
		},
		Now: func() time.Time { b.mu.Lock(); defer b.mu.Unlock(); return b.now },
	})
	b.h.base, b.h.mgmt = srv.URL, srv.Client()
	return b
}

// helm is the fake helm: values to read, and upgrades that set them.
func (b *switchBed) helm(_ context.Context, args ...string) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case len(args) > 1 && args[0] == "get" && args[1] == "values":
		if err := b.getErr; err != nil {
			b.getErr = nil
			return nil, err
		}
		if b.publicURL == "" {
			return []byte("Error: release: not found"), errors.New("exit status 1")
		}
		return fmt.Appendf(nil, `{"configuration":{"server":{"httpOnly":true,"publicUrl":%q}}}`, b.publicURL), nil
	case len(args) > 0 && args[0] == "upgrade":
		if err := b.upgradeErr; err != nil {
			b.upgradeErr = nil
			return nil, err
		}
		i := slices.Index(args, "-f")
		raw, err := os.ReadFile(args[i+1])
		if err != nil {
			b.t.Errorf("values file: %v", err)
			return nil, err
		}
		var v struct {
			Configuration struct {
				Server struct {
					PublicURL string `json:"publicUrl"`
				} `json:"server"`
			} `json:"configuration"`
		}
		json.Unmarshal(raw, &v)
		b.publicURL = v.Configuration.Server.PublicURL
		b.upgrades++
		b.th.note("upgrade " + b.publicURL)
		return nil, nil
	}
	return nil, nil
}

// setUp is identity's setup having made issuer current.
func (b *switchBed) setUp(issuer string) {
	b.h.SetUp(b.t.Context(), testEP, issuer, "")
}

// ensure asks for domain until the step is ready, and answers the issuer.
func (b *switchBed) ensure(domain, previous string) string {
	b.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		issuer, ready, reason, message, err := b.h.EnsureIdentityHTTPS(b.t.Context(), domain, previous)
		if err != nil {
			b.t.Fatalf("EnsureIdentityHTTPS(%q): %v", domain, err)
		}
		if ready {
			return issuer
		}
		if reason == ReasonSwitchFailed {
			b.t.Fatalf("EnsureIdentityHTTPS(%q): %s: %s", domain, reason, message)
		}
		if time.Now().After(deadline) {
			b.t.Fatalf("EnsureIdentityHTTPS(%q): still %s: %s", domain, reason, message)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// waitIdle waits until no switch runs, and answers the step's reason and
// message then.
func (b *switchBed) waitIdle(domain string) (string, string) {
	b.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		b.h.mu.Lock()
		running := b.h.running != nil
		b.h.mu.Unlock()
		if !running {
			_, _, reason, message, _ := b.h.EnsureIdentityHTTPS(b.t.Context(), domain, "")
			return reason, message
		}
		time.Sleep(5 * time.Millisecond)
	}
	b.t.Fatal("the switch never ended")
	return "", ""
}

func (b *switchBed) routeHost() string {
	b.t.Helper()
	b.kube.mu.Lock()
	defer b.kube.mu.Unlock()
	applied := b.kube.applies[routePath]
	if len(applied) == 0 {
		return ""
	}
	var spec struct {
		Hostnames []string `json:"hostnames"`
	}
	json.Unmarshal(applied[len(applied)-1].Spec, &spec)
	return strings.Join(spec.Hostnames, ",")
}

func (b *switchBed) events() []string {
	b.th.mu.Lock()
	defer b.th.mu.Unlock()
	return slices.Clone(b.th.events)
}

// The switch to https (plan decision 10, T004): the new redirects are
// registered while the old issuer still signs in, then the chart moves,
// then the route and serendipd. Nothing of the install's is removed.
func TestHTTPS_SwitchRegistersBeforeTheChartMoves(t *testing.T) {
	b := newSwitchBed(t, "")
	b.setUp(installIssuer)
	issuer, ready, reason, _, err := b.h.EnsureIdentityHTTPS(t.Context(), testDomain, "")
	if err != nil || ready || reason != ReasonSwitching || issuer != installIssuer {
		t.Fatalf("first answer = (%q, %v, %q, %v), want the install's issuer, switching", issuer, ready, reason, err)
	}
	if got := b.ensure(testDomain, ""); got != testIssuer {
		t.Fatalf("issuer = %q, want %q", got, testIssuer)
	}
	want := []string{"PUT " + consoleClientID, "PUT " + ClientID, "upgrade " + testIssuer, "use " + testIssuer}
	if got := b.events(); !slices.Equal(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
	if got := b.th.consoleRedirects(); !slices.Equal(got, []string{installIssuer + "/console", testIssuer + "/console"}) {
		t.Errorf("CONSOLE redirects = %v", got)
	}
	if got := b.th.uris("redirectUris"); !slices.Equal(got, []string{LoopbackRedirectURI, testCallback, "https://" + testDomain + "/auth/callback"}) {
		t.Errorf("serendip redirects = %v", got)
	}
	if got := b.th.uris("postLogoutRedirectUris"); !slices.Equal(got, []string{LoopbackRedirectURI, testPostLogout, "https://" + testDomain + "/"}) {
		t.Errorf("serendip post-logout = %v", got)
	}
	if got := b.routeHost(); got != "identity."+testDomain {
		t.Errorf("route hostname = %q", got)
	}
	if !slices.Equal(b.used, []string{testIssuer + "|" + testDomain}) || b.h.Current() != testIssuer {
		t.Errorf("used %v, current %q", b.used, b.h.Current())
	}
	// Ready: another pass changes nothing.
	n := len(b.events())
	if issuer, ready, _, _, err := b.h.EnsureIdentityHTTPS(t.Context(), testDomain, testIssuer); !ready || err != nil || issuer != testIssuer {
		t.Errorf("again: (%q, %v, %v)", issuer, ready, err)
	}
	time.Sleep(20 * time.Millisecond)
	if len(b.events()) != n {
		t.Errorf("a pass with nothing to do wrote: %v", b.events()[n:])
	}
}

// Going back to localhost: the chart is the install's again, and what the
// domain registered (https://D's URIs, CONSOLE's https://identity.D/console)
// is removed once serendipd has moved, so a domain given up leaves no
// redirect behind. The install's and loopback's stay.
func TestHTTPS_BackToLocalhostRemovesTheDomainsRedirects(t *testing.T) {
	b := newSwitchBed(t, "")
	b.setUp(installIssuer)
	b.ensure(testDomain, "")
	b.th.mu.Lock()
	b.th.events = nil
	b.th.mu.Unlock()
	if got := b.ensure("", testIssuer); got != installIssuer {
		t.Fatalf("issuer = %q, want the install's", got)
	}
	b.waitIdle("")
	want := []string{"upgrade " + installIssuer, "use " + installIssuer, "PUT " + consoleClientID, "PUT " + ClientID}
	if got := b.events(); !slices.Equal(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
	if got := b.th.consoleRedirects(); !slices.Equal(got, []string{installIssuer + "/console"}) {
		t.Errorf("CONSOLE redirects = %v", got)
	}
	if got := b.th.uris("redirectUris"); !slices.Equal(got, []string{LoopbackRedirectURI, testCallback}) {
		t.Errorf("serendip redirects = %v", got)
	}
	if got := b.th.uris("postLogoutRedirectUris"); !slices.Equal(got, []string{LoopbackRedirectURI, testPostLogout}) {
		t.Errorf("serendip post-logout = %v", got)
	}
	if got := b.routeHost(); got != "identity.localhost" {
		t.Errorf("route hostname = %q", got)
	}
	if b.used[len(b.used)-1] != installIssuer+"|" {
		t.Errorf("used %v", b.used)
	}
}

// A new domain: the old one's redirects go, the new one's come first.
func TestHTTPS_DomainChangeMovesTheRedirects(t *testing.T) {
	b := newSwitchBed(t, "")
	b.setUp(installIssuer)
	b.ensure("old.example.com", "")
	if got := b.ensure(testDomain, "https://identity.old.example.com"); got != testIssuer {
		t.Fatalf("issuer = %q", got)
	}
	b.waitIdle(testDomain)
	if got := b.th.consoleRedirects(); !slices.Equal(got, []string{installIssuer + "/console", testIssuer + "/console"}) {
		t.Errorf("CONSOLE redirects = %v", got)
	}
	if got := b.th.uris("redirectUris"); !slices.Equal(got, []string{LoopbackRedirectURI, testCallback, "https://" + testDomain + "/auth/callback"}) {
		t.Errorf("serendip redirects = %v", got)
	}
}

// A restart with the chart on https: SetupIssuer keeps it, with its
// domain, whose console URIs the switch registered, so Use takes both at
// setup and the step is ready at once: no upgrade, no write.
func TestHTTPS_AfterARestartNothingMoves(t *testing.T) {
	b := newSwitchBed(t, "", installIssuer+"/console", testIssuer+"/console")
	b.publicURL = testIssuer
	issuer, domain, err := b.h.SetupIssuer(t.Context(), testEP)
	if err != nil || issuer != testIssuer || domain != testDomain {
		t.Fatalf("SetupIssuer = (%q, %q, %v), want the installed https issuer and its domain", issuer, domain, err)
	}
	b.h.SetUp(t.Context(), testEP, issuer, domain)
	if got, ready, _, _, err := b.h.EnsureIdentityHTTPS(t.Context(), testDomain, testIssuer); !ready || err != nil || got != testIssuer {
		t.Fatalf("first pass after a restart: (%q, %v, %v), want ready", got, ready, err)
	}
	if b.upgrades != 0 || len(b.events()) != 0 {
		t.Errorf("a restart moved things: %d upgrades, %v", b.upgrades, b.events())
	}
}

// Use had no domain (an install whose chart is on the override, or the
// domain changed while serendipd was stopped): the step registers the
// console's URIs and gives Use the domain, with no upgrade.
func TestHTTPS_OnlyTheConsoleFollowsTheDomain(t *testing.T) {
	b := newSwitchBed(t, "", installIssuer+"/console", testIssuer+"/console")
	b.publicURL = testIssuer
	b.setUp(testIssuer)
	_, _, reason, message, _ := b.h.EnsureIdentityHTTPS(t.Context(), testDomain, testIssuer)
	if reason != ReasonSwitching || !strings.Contains(message, "console's sign-in") {
		t.Errorf("first answer: %s: %s", reason, message)
	}
	if got := b.ensure(testDomain, testIssuer); got != testIssuer {
		t.Fatalf("issuer = %q", got)
	}
	b.waitIdle(testDomain)
	if b.upgrades != 0 {
		t.Errorf("%d upgrades, want none", b.upgrades)
	}
	if !slices.Equal(b.used, []string{testIssuer + "|" + testDomain}) {
		t.Errorf("used %v", b.used)
	}
	if got := b.th.consoleRedirects(); !slices.Equal(got, []string{installIssuer + "/console", testIssuer + "/console"}) {
		t.Errorf("CONSOLE redirects = %v", got)
	}
}

func TestHTTPS_SetupIssuer(t *testing.T) {
	for _, c := range []struct {
		name, override, installed string
		getErr                    error
		want                      string
		wantErr                   bool
	}{
		{name: "a fresh install", installed: "", want: installIssuer},
		{name: "the install's", installed: installIssuer, want: installIssuer},
		{name: "an https issuer HTTPS left", installed: testIssuer, want: testIssuer},
		// Another gateway port: setup moves it, as it always has.
		{name: "an older http issuer", installed: "http://identity.localhost:31000", want: installIssuer},
		{name: "an override wins", override: "https://login.example.com", installed: testIssuer, want: "https://login.example.com"},
		{name: "helm fails", installed: testIssuer, getErr: errors.New("cluster unreachable"), wantErr: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newSwitchBed(t, c.override)
			b.publicURL, b.getErr = c.installed, c.getErr
			got, domain, err := b.h.SetupIssuer(t.Context(), testEP)
			if (err != nil) != c.wantErr || got != c.want {
				t.Errorf("SetupIssuer = (%q, %v), want (%q, err %v)", got, err, c.want, c.wantErr)
			}
			if wantDomain := strings.TrimPrefix(c.want, "https://identity."); got == testIssuer && domain != wantDomain || got != testIssuer && domain != "" {
				t.Errorf("SetupIssuer's domain = %q for %q", domain, got)
			}
		})
	}
}

// With the override, the issuer never moves: only the console's URIs
// follow the domain.
func TestHTTPS_OverrideOnlyMovesTheConsoleURIs(t *testing.T) {
	const override = "https://login.example.com"
	b := newSwitchBed(t, override, override+"/console")
	b.publicURL = override
	b.setUp(override)
	if got := b.ensure(testDomain, ""); got != override {
		t.Fatalf("issuer = %q", got)
	}
	if b.upgrades != 0 {
		t.Errorf("%d upgrades, want none", b.upgrades)
	}
	if got := b.th.uris("redirectUris"); !slices.Contains(got, "https://"+testDomain+"/auth/callback") {
		t.Errorf("serendip redirects = %v", got)
	}
	if got := b.th.consoleRedirects(); !slices.Equal(got, []string{override + "/console"}) {
		t.Errorf("CONSOLE redirects = %v", got)
	}
	// Off again: the domain's URIs go, the override's own stays.
	b.ensure("", override)
	b.waitIdle("")
	if got := b.th.uris("redirectUris"); slices.Contains(got, "https://"+testDomain+"/auth/callback") {
		t.Errorf("serendip redirects = %v", got)
	}
	if got := b.th.consoleRedirects(); !slices.Equal(got, []string{override + "/console"}) {
		t.Errorf("CONSOLE redirects = %v", got)
	}
}

// The management sign-in falls back to the previous issuer's redirect
// when the current one's isn't registered.
func TestHTTPS_SignInFallsBackToThePreviousIssuer(t *testing.T) {
	b := newSwitchBed(t, "", "http://identity.localhost:31000/console")
	b.setUp(installIssuer)
	if got := b.ensure(testDomain, "http://identity.localhost:31000"); got != testIssuer {
		t.Fatalf("issuer = %q", got)
	}
	// Neither works: the switch fails before anything changes.
	b2 := newSwitchBed(t, "", "http://elsewhere/console")
	b2.setUp(installIssuer)
	b2.h.EnsureIdentityHTTPS(t.Context(), testDomain, "")
	reason, message := b2.waitIdle(testDomain)
	if reason != ReasonSwitchFailed || !strings.Contains(message, "redirect URI") {
		t.Errorf("got %s: %s", reason, message)
	}
	if b2.upgrades != 0 || len(b2.events()) != 0 {
		t.Errorf("a failed sign-in still changed things: %d upgrades, %v", b2.upgrades, b2.events())
	}
}

// A failed switch is reported, isn't tried again before Retry, and then
// is. One that failed after the chart moved doesn't upgrade again.
func TestHTTPS_AFailedSwitchIsReportedThenTriedAgain(t *testing.T) {
	b := newSwitchBed(t, "")
	b.setUp(installIssuer)
	b.upgradeErr = errors.New("helm: timed out waiting for the condition")
	b.h.EnsureIdentityHTTPS(t.Context(), testDomain, "")
	reason, message := b.waitIdle(testDomain)
	if reason != ReasonSwitchFailed || !strings.Contains(message, "timed out") {
		t.Fatalf("got %s: %s", reason, message)
	}
	if b.h.Current() != installIssuer {
		t.Errorf("current = %q after a failure", b.h.Current())
	}
	b.mu.Lock()
	b.now = b.now.Add(defaultSwitchRetry - time.Second)
	b.mu.Unlock()
	if _, _, reason, _, _ := b.h.EnsureIdentityHTTPS(t.Context(), testDomain, ""); reason != ReasonSwitchFailed {
		t.Errorf("before Retry: %s, want still failed", reason)
	}
	b.mu.Lock()
	b.now = b.now.Add(2 * time.Second)
	b.useErr = errors.New("signing keys: unreachable")
	b.mu.Unlock()
	b.h.EnsureIdentityHTTPS(t.Context(), testDomain, "")
	if reason, message := b.waitIdle(testDomain); reason != ReasonSwitchFailed || !strings.Contains(message, "signing keys") {
		t.Fatalf("got %s: %s", reason, message)
	}
	if b.upgrades != 1 || b.h.Current() != installIssuer {
		t.Fatalf("upgrades %d, current %q", b.upgrades, b.h.Current())
	}
	b.mu.Lock()
	b.now = b.now.Add(defaultSwitchRetry)
	b.mu.Unlock()
	if got := b.ensure(testDomain, ""); got != testIssuer {
		t.Fatalf("issuer = %q", got)
	}
	if b.upgrades != 1 {
		t.Errorf("upgrades = %d: the chart had the issuer already", b.upgrades)
	}
}

// registered says whether the serendip client has uri under key.
func (f *fakeThunder) registered(key, uri string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hasURI(key, uri)
}

// A switch that fails after the chart moved leaves current behind what's
// served: asking for current again isn't ready at once, it moves the
// chart, the route and serendipd back, and the failed target's redirects
// are removed after (T022's review).
func TestHTTPS_ARevertAfterAFailedSwitchPutsSignInBack(t *testing.T) {
	b := newSwitchBed(t, "")
	b.setUp(installIssuer)
	b.useErr = errors.New("signing keys: unreachable")
	b.h.EnsureIdentityHTTPS(t.Context(), testDomain, "")
	if reason, _ := b.waitIdle(testDomain); reason != ReasonSwitchFailed {
		t.Fatalf("got %s, want the switch failed", reason)
	}
	b.mu.Lock()
	moved := b.publicURL
	b.mu.Unlock()
	if moved != testIssuer || b.h.Current() != installIssuer {
		t.Fatalf("after the failure: chart %q, current %q", moved, b.h.Current())
	}
	if !b.th.registered("redirectUris", "https://"+testDomain+"/auth/callback") {
		t.Fatal("step 1 didn't register the new domain's callback")
	}

	// HTTPS off again: the install's issuer, which is current.
	_, ready, reason, message, _ := b.h.EnsureIdentityHTTPS(t.Context(), "", testIssuer)
	if ready || reason != ReasonSwitching || !strings.Contains(message, "putting sign-in back") {
		t.Fatalf("reverting: (%v, %s: %s), want a switch back", ready, reason, message)
	}
	if got := b.ensure("", testIssuer); got != installIssuer {
		t.Fatalf("issuer = %q", got)
	}
	b.mu.Lock()
	chart, upgrades := b.publicURL, b.upgrades
	b.mu.Unlock()
	if chart != installIssuer || upgrades != 2 {
		t.Errorf("chart %q after %d upgrades, want the install's issuer back", chart, upgrades)
	}
	if host := b.routeHost(); host != "identity.localhost" {
		t.Errorf("route host = %q", host)
	}

	// The failed target's redirects go at the next tidy.
	b.mu.Lock()
	b.now = b.now.Add(defaultSwitchRetry)
	b.mu.Unlock()
	if _, ready, _, _, _ := b.h.EnsureIdentityHTTPS(t.Context(), "", testIssuer); !ready {
		t.Fatal("not ready once back")
	}
	deadline := time.Now().Add(5 * time.Second)
	for slices.Contains(b.th.consoleRedirects(), testIssuer+"/console") ||
		b.th.registered("redirectUris", "https://"+testDomain+"/auth/callback") ||
		b.th.registered("postLogoutRedirectUris", "https://"+testDomain+"/") {
		if time.Now().After(deadline) {
			t.Fatalf("CONSOLE %v, serendip %v %v: the abandoned domain's redirects stay", b.th.consoleRedirects(),
				b.th.uris("redirectUris"), b.th.uris("postLogoutRedirectUris"))
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !slices.Contains(b.th.consoleRedirects(), installIssuer+"/console") {
		t.Errorf("CONSOLE redirects = %v, want the install's kept", b.th.consoleRedirects())
	}
}

// A switch back to the install's issuer that fails registered the
// install's own <issuer>/console in step 1; the tidy after going back to
// the domain must keep it (T022's contract review).
func TestHTTPS_AFailedSwitchBackKeepsTheInstallsConsole(t *testing.T) {
	b := newSwitchBed(t, "")
	b.setUp(installIssuer)
	if got := b.ensure(testDomain, ""); got != testIssuer {
		t.Fatalf("issuer = %q", got)
	}
	b.mu.Lock()
	b.useErr = errors.New("signing keys: unreachable")
	b.mu.Unlock()
	b.h.EnsureIdentityHTTPS(t.Context(), "", testIssuer)
	if reason, _ := b.waitIdle(""); reason != ReasonSwitchFailed {
		t.Fatalf("got %s, want the switch back failed", reason)
	}
	if got := b.ensure(testDomain, ""); got != testIssuer {
		t.Fatalf("issuer = %q", got)
	}
	b.mu.Lock()
	b.now = b.now.Add(defaultSwitchRetry)
	b.mu.Unlock()
	b.ensure(testDomain, "")
	deadline := time.Now().Add(5 * time.Second)
	for {
		b.h.mu.Lock()
		done := !b.h.tidying && b.h.leftover.empty()
		b.h.mu.Unlock()
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the tidy never ended")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !slices.Contains(b.th.consoleRedirects(), installIssuer+"/console") {
		t.Errorf("CONSOLE redirects = %v, want the install's kept", b.th.consoleRedirects())
	}
}

// Every edit of the clients is a read and a whole PUT: AddRedirects
// (from Foundations) waits for a switch's edit, so it can't put back an
// older copy over what the switch registered.
func TestHTTPS_EditsOfTheClientsTakeTurns(t *testing.T) {
	b := newSwitchBed(t, "")
	b.setUp(installIssuer)
	hold := make(chan struct{})
	b.th.mu.Lock()
	b.th.consolePutHold = hold
	b.th.mu.Unlock()
	b.h.EnsureIdentityHTTPS(t.Context(), testDomain, "")
	// The switch's step 1 holds the edit while CONSOLE's PUT waits.
	deadline := time.Now().Add(5 * time.Second)
	for len(b.h.editing) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the switch never began its edit")
		}
		time.Sleep(time.Millisecond)
	}
	done := make(chan error, 1)
	go func() {
		done <- b.h.AddRedirects(t.Context(), installIssuer, Redirects{Callback: []string{"http://localhost:8088/auth/callback"}})
	}()
	select {
	case err := <-done:
		t.Fatalf("AddRedirects ran during the switch's edit (err %v)", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(hold)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := b.ensure(testDomain, ""); got != testIssuer {
		t.Fatalf("issuer = %q", got)
	}
	for _, u := range []string{"https://" + testDomain + "/auth/callback", "http://localhost:8088/auth/callback"} {
		if !b.th.registered("redirectUris", u) {
			t.Errorf("serendip client's redirects = %v, want %s", b.th.uris("redirectUris"), u)
		}
	}
}

// A change of setting while a switch runs waits for it, then starts.
func TestHTTPS_AChangeMidSwitchWaitsForIt(t *testing.T) {
	b := newSwitchBed(t, "")
	b.setUp(installIssuer)
	release := make(chan struct{})
	b.h.o.Check = func(string) error { <-release; return nil }
	b.h.EnsureIdentityHTTPS(t.Context(), testDomain, "")
	_, ready, reason, message, _ := b.h.EnsureIdentityHTTPS(t.Context(), "other.example.com", "")
	if ready || reason != ReasonSwitching || !strings.Contains(message, testIssuer) {
		t.Errorf("mid-switch: (%v, %s: %s)", ready, reason, message)
	}
	close(release)
	if got := b.ensure("other.example.com", ""); got != "https://identity.other.example.com" {
		t.Errorf("issuer = %q", got)
	}
}

// Check refuses an issuer before anything changes.
func TestHTTPS_CheckRefusesBeforeAnythingChanges(t *testing.T) {
	b := newSwitchBed(t, "")
	b.setUp(installIssuer)
	b.h.o.Check = func(issuer string) error { return fmt.Errorf("%s is an agent issuer", issuer) }
	b.h.EnsureIdentityHTTPS(t.Context(), testDomain, "")
	if reason, message := b.waitIdle(testDomain); reason != ReasonSwitchFailed || !strings.Contains(message, "agent issuer") {
		t.Errorf("got %s: %s", reason, message)
	}
	if len(b.events()) != 0 {
		t.Errorf("changed: %v", b.events())
	}
}

func TestHTTPS_NotSetUpIsNotReady(t *testing.T) {
	b := newSwitchBed(t, "")
	_, ready, _, _, err := b.h.EnsureIdentityHTTPS(t.Context(), testDomain, "")
	if ready || !errors.Is(err, reconcile.ErrProviderNotReady) {
		t.Errorf("before SetUp: (%v, %v), want ProviderNotReady", ready, err)
	}
	if err := b.h.Foundations(t.Context(), nil); !errors.Is(err, reconcile.ErrProviderNotReady) {
		t.Errorf("Foundations before SetUp: %v", err)
	}
}

// Foundations ensure the route under the current issuer, which a switch
// moved, and hand it on.
func TestHTTPS_FoundationsFollowTheCurrentIssuer(t *testing.T) {
	b := newSwitchBed(t, "")
	b.setUp(installIssuer)
	b.ensure(testDomain, "")
	var got string
	if err := b.h.Foundations(t.Context(), func(_ context.Context, issuer string) { got = issuer }); err != nil {
		t.Fatal(err)
	}
	if got != testIssuer || b.routeHost() != "identity."+testDomain {
		t.Errorf("foundations used %q, route %q", got, b.routeHost())
	}
}

// What couldn't be removed is tried again on a later pass, which stays
// ready meanwhile.
func TestHTTPS_LeftoversAreRemovedLater(t *testing.T) {
	b := newSwitchBed(t, "")
	b.setUp(installIssuer)
	b.ensure(testDomain, "")
	b.th.mu.Lock()
	b.th.consolePutStatus = 500 // CONSOLE can't be written
	b.th.mu.Unlock()
	b.ensure("", testIssuer)
	b.waitIdle("")
	b.h.mu.Lock()
	left := b.h.leftover
	b.h.mu.Unlock()
	if !slices.Equal(left.Console, []string{testIssuer + "/console"}) {
		t.Fatalf("leftover = %+v", left)
	}
	b.th.mu.Lock()
	b.th.consolePutStatus = 0
	b.th.mu.Unlock()
	b.mu.Lock()
	b.now = b.now.Add(defaultSwitchRetry)
	b.mu.Unlock()
	if _, ready, _, _, _ := b.h.EnsureIdentityHTTPS(t.Context(), "", installIssuer); !ready {
		t.Error("not ready while tidying")
	}
	deadline := time.Now().Add(5 * time.Second)
	for slices.Contains(b.th.consoleRedirects(), testIssuer+"/console") {
		if time.Now().After(deadline) {
			t.Fatalf("CONSOLE redirects = %v", b.th.consoleRedirects())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// The leftovers' removal and a switch rewrite the same documents, which a
// PUT replaces whole: a switch asked for while the removal runs waits for
// it, so the removal can't take away what the switch just added.
func TestHTTPS_ASwitchWaitsForTheTidy(t *testing.T) {
	b := newSwitchBed(t, "")
	b.setUp(installIssuer)
	b.ensure(testDomain, "")
	b.th.mu.Lock()
	b.th.consolePutStatus = 500
	b.th.mu.Unlock()
	b.ensure("", testIssuer)
	b.waitIdle("")
	hold := make(chan struct{})
	b.th.mu.Lock()
	b.th.consolePutStatus, b.th.consolePutHold = 0, hold
	b.th.mu.Unlock()
	b.mu.Lock()
	b.now = b.now.Add(defaultSwitchRetry)
	b.mu.Unlock()
	if _, ready, _, _, _ := b.h.EnsureIdentityHTTPS(t.Context(), "", installIssuer); !ready {
		t.Fatal("not ready when the tidy starts")
	}
	_, ready, reason, message, _ := b.h.EnsureIdentityHTTPS(t.Context(), testDomain, installIssuer)
	if ready || reason != ReasonSwitching || !strings.Contains(message, "old redirects") {
		t.Errorf("during the tidy: (%v, %s: %s), want Switching after the removal", ready, reason, message)
	}
	b.h.mu.Lock()
	running := b.h.running
	b.h.mu.Unlock()
	if running != nil {
		t.Fatal("a switch started while the tidy ran")
	}
	close(hold)
	if got := b.ensure(testDomain, installIssuer); got != testIssuer {
		t.Fatalf("issuer = %q", got)
	}
	b.waitIdle(testDomain)
	if got := b.th.consoleRedirects(); !slices.Contains(got, testIssuer+"/console") {
		t.Errorf("CONSOLE redirects = %v, want the new issuer's", got)
	}
}

// updateRedirects writes a client only when it changes, and a URI asked
// to be both added and removed stays.
func TestUpdateRedirects_WritesOnlyWhatChanges(t *testing.T) {
	b := newSwitchBed(t, "")
	b.setUp(installIssuer)
	if err := b.h.edit(t.Context(), []string{installIssuer}, Redirects{Console: []string{installIssuer + "/console"}, Callback: []string{testCallback}}, Redirects{}); err != nil {
		t.Fatal(err)
	}
	if got := b.events(); len(got) != 0 {
		t.Errorf("adding what's there wrote: %v", got)
	}
	both := "https://" + testDomain + "/auth/callback"
	if err := b.h.edit(t.Context(), []string{installIssuer}, Redirects{Callback: []string{both}}, Redirects{Callback: []string{both, testCallback}}); err != nil {
		t.Fatal(err)
	}
	if got := b.events(); !slices.Equal(got, []string{"PUT " + ClientID}) {
		t.Errorf("writes = %v, want one to the serendip client", got)
	}
	if got := b.th.uris("redirectUris"); !slices.Equal(got, []string{LoopbackRedirectURI, both}) {
		t.Errorf("serendip redirects = %v", got)
	}
}

// AddRedirects registers the plain console's URIs on an install that
// predates them (it replaces identity.md's manual step).
func TestHTTPS_AddRedirects(t *testing.T) {
	b := newSwitchBed(t, "")
	const cb, pl = "http://127.0.0.1:8088/auth/callback", "http://127.0.0.1:8088/"
	if err := b.h.AddRedirects(t.Context(), installIssuer, Redirects{Callback: []string{cb}, PostLogout: []string{pl}}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(b.th.uris("redirectUris"), cb) || !slices.Contains(b.th.uris("postLogoutRedirectUris"), pl) {
		t.Errorf("serendip client: %v, %v", b.th.uris("redirectUris"), b.th.uris("postLogoutRedirectUris"))
	}
	// The issuer is only for making the credential: with one, it isn't used.
	if err := b.h.AddRedirects(t.Context(), "https://elsewhere", Redirects{Callback: []string{"http://x/cb"}}); err != nil || b.th.adminLogins != 1 {
		t.Errorf("with a credential: %v, %d administrator sign-ins", err, b.th.adminLogins)
	}
	b = newSwitchBed(t, "")
	if err := b.h.AddRedirects(t.Context(), "https://elsewhere", Redirects{Callback: []string{"x"}}); err == nil || strings.Contains(err.Error(), b.th.password) {
		t.Errorf("signing in under an unregistered issuer: %v", err)
	}
}
