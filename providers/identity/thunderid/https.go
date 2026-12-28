package thunderid

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// Reasons the identity step answers while it isn't ready (spec 034 plan
// decision 10).
const (
	// ReasonSwitching: a switch is under way in the background.
	ReasonSwitching = "Switching"
	// ReasonSwitchFailed: the last switch failed; it's tried again after
	// HTTPSOptions.Retry.
	ReasonSwitchFailed = "SwitchFailed"
)

const (
	// defaultSwitchRetry is how long after a failed switch the next starts.
	defaultSwitchRetry = time.Minute
	// switchTimeout bounds one switch: the chart's upgrade waits up to
	// helmTimeout, and may first recover a release left mid-operation.
	switchTimeout = 15 * time.Minute
)

// HTTPSOptions are NewHTTPS's parts.
type HTTPSOptions struct {
	// Override is SERENDIP_IDENTITY_ISSUER: when set it's the issuer
	// whatever the setting, and only the console's URIs follow the domain.
	Override string
	// Console are the web console's login callback and post-logout page
	// under https://domain, registered with the serendip client.
	Console func(domain string) ConsoleRedirects
	// Use makes serendipd take issuer once ThunderID serves it: its token
	// verifier, the console's logins (over TLS under domain; "" for none)
	// and the directory. It runs under the lock Foundations takes.
	Use func(ctx context.Context, issuer, domain string) error
	// Check refuses an issuer serendipd can't take, such as one of its
	// agent issuers, before anything changes; nil takes any.
	Check func(issuer string) error
	// Retry is how long after a failed switch the next starts; zero is a
	// minute.
	Retry time.Duration
	// Now is the clock; nil is time.Now.
	Now func() time.Time
}

// HTTPS is ThunderID's part of HTTPS (spec 034 plan decision 10), the
// HTTPS reconciler's reconcile.IdentityHTTPS: it moves sign-in between the
// install's issuer and https://identity.<D>, and registers the console's
// URIs under https://D.
//
// A switch runs in the background, in this order, since ThunderID's
// CONSOLE client keeps the redirect URI it was installed with (T004) and
// serendipd signs in to the management API through it:
//  1. sign in under the issuer now served (then the previous one), and
//     add <new issuer>/console to CONSOLE and the console's https URIs
//     to the serendip client;
//  2. give the chart the new publicUrl, which restarts ThunderID;
//  3. move the route's hostname and serendipd's verifier, logins and
//     directory to it (Use);
//  4. remove what the previous HTTPS domain had registered, so a domain
//     given up leaves no redirect behind.
//
// Safe for concurrent use.
type HTTPS struct {
	deployer *Deployer
	client   *kubernetes.Client
	o        HTTPSOptions
	// mgmt and base reach the management API through the port-forward,
	// which keeps the Authorization header (ADR 0015).
	mgmt *http.Client
	base string
	// applying (a one-slot semaphore, so a wait honours its context)
	// serializes a switch's step 3 with Foundations, so the route and
	// serendipd's verifier never fall back to an issuer left behind.
	applying chan struct{}
	// editing (the same kind) serializes every edit of the clients: each
	// is a read and a PUT that replaces the document whole, and a switch,
	// a tidy and AddRedirects (from Foundations) each edit them.
	editing chan struct{}

	mu sync.Mutex
	// ctx is the setup step's, which ends with serendipd: switches run
	// under it.
	ctx context.Context
	ep  reconcile.GatewayEndpoint
	// current is the issuer ThunderID serves and serendipd uses, "" until
	// SetUp; domain is the one the console's https URIs were registered
	// for and Use was last given ("" for none).
	current, domain string
	running         *switchRun
	failed          *switchFailure
	// leftover are URIs a switch couldn't remove, tried again later.
	leftover   Redirects
	leftoverAt time.Time
	// tidying is set while the leftovers' removal runs. A switch waits for
	// it, so the removal never takes away what the switch adds.
	tidying bool
	// unsettled is set from a switch's start until its apply: a switch
	// that failed may have left the chart on its target, or its URIs
	// registered, so current and domain no longer say what's served. While
	// it's set, asking for current again starts a switch back, which puts
	// the chart, the route and serendipd where current says.
	unsettled bool
}

var _ reconcile.IdentityHTTPS = (*HTTPS)(nil)

// switchRun is the switch under way.
type switchRun struct {
	target, domain string
	phase          string // guarded by HTTPS.mu
}

// switchFailure is the last switch's failure, for that target and domain.
type switchFailure struct {
	target, domain string
	err            error
	at             time.Time
}

// NewHTTPS returns ThunderID's part of HTTPS for deployer's release. It
// does no I/O; nothing moves before SetUp.
func NewHTTPS(deployer *Deployer, o HTTPSOptions) *HTTPS {
	if o.Retry <= 0 {
		o.Retry = defaultSwitchRetry
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &HTTPS{deployer: deployer, client: deployer.client, o: o, mgmt: managementClient(deployer.client), base: tunnelBase,
		applying: make(chan struct{}, 1), editing: make(chan struct{}, 1)}
}

// SetupIssuer is the issuer identity's setup installs: the install's (or
// the override), unless the installed release already has an https one,
// which only a switch put there and only a switch moves, so a restart
// doesn't send everyone through a sign-in twice. domain is then the one
// that issuer is under, whose console URIs that switch registered, for
// Use and SetUp; "" otherwise.
func (h *HTTPS) SetupIssuer(ctx context.Context, ep reconcile.GatewayEndpoint) (issuer, domain string, err error) {
	install, err := Issuer(ep, h.o.Override, "")
	if err != nil || h.o.Override != "" {
		return install, "", err
	}
	installed, err := h.deployer.InstalledIssuer(ctx)
	if err != nil {
		return "", "", err
	}
	if installed != install && strings.HasPrefix(installed, httpsIssuerPrefix) {
		log.Printf("thunderid: sign-in stays at %s, where HTTPS moved it; the HTTPS setting moves it from here", installed)
		return installed, strings.TrimPrefix(installed, httpsIssuerPrefix), nil
	}
	return install, "", nil
}

// SetUp records that identity's setup made issuer current behind ep, and
// that Use has taken it with domain. Switches run under ctx from then on.
// It's called once, before the first EnsureIdentityHTTPS: it would
// overwrite a switch's result.
func (h *HTTPS) SetUp(ctx context.Context, ep reconcile.GatewayEndpoint, issuer, domain string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ctx, h.ep, h.current, h.domain = ctx, ep, issuer, domain
}

// Current is the issuer ThunderID serves and serendipd uses, "" before
// SetUp.
func (h *HTTPS) Current() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.current
}

// Foundations re-ensures the route under the current issuer, then runs
// then with it, under the lock a switch moves them with.
func (h *HTTPS) Foundations(ctx context.Context, then func(ctx context.Context, issuer string)) error {
	if err := h.lock(ctx); err != nil {
		return err
	}
	defer h.unlock()
	h.mu.Lock()
	ep, issuer := h.ep, h.current
	h.mu.Unlock()
	if issuer == "" {
		return fmt.Errorf("%w: thunderid: identity isn't set up yet", reconcile.ErrProviderNotReady)
	}
	if err := EnsureRoute(ctx, h.client, ep, issuer); err != nil {
		return err
	}
	if then != nil {
		then(ctx, issuer)
	}
	return nil
}

// AddRedirects adds r's URIs, signing in to the management API under
// issuer: the plain console's, on an install that predates them (it
// replaces the manual step in identity.md).
func (h *HTTPS) AddRedirects(ctx context.Context, issuer string, r Redirects) error {
	return h.edit(ctx, []string{issuer}, r, Redirects{})
}

// EnsureIdentityHTTPS implements reconcile.IdentityHTTPS. It answers at
// once: a switch runs in the background and is reported not ready
// (Switching) until serendipd has taken the new issuer.
func (h *HTTPS) EnsureIdentityHTTPS(_ context.Context, domain, previous string) (string, bool, string, string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.current == "" {
		return "", false, "", "", fmt.Errorf("%w: thunderid: identity isn't set up yet", reconcile.ErrProviderNotReady)
	}
	target, err := Issuer(h.ep, h.o.Override, domain)
	if err != nil {
		return h.current, false, "", "", err
	}
	if run := h.running; run != nil {
		if run.target == target && run.domain == domain {
			return h.current, false, ReasonSwitching, run.phase, nil
		}
		// A half-done switch is worse than a late one: the next pass
		// starts this one.
		return h.current, false, ReasonSwitching, "finishing the move to " + run.target + " first", nil
	}
	if h.current == target && h.domain == domain && !h.unsettled {
		if !h.tidying && !h.leftover.empty() && h.o.Now().Sub(h.leftoverAt) >= h.o.Retry {
			h.startTidy()
		}
		return h.current, true, "", "", nil
	}
	if h.tidying {
		return h.current, false, ReasonSwitching, "finishing the removal of old redirects first", nil
	}
	if f := h.failed; f != nil && f.target == target && f.domain == domain && h.o.Now().Sub(f.at) < h.o.Retry {
		return h.current, false, ReasonSwitchFailed, f.err.Error(), nil
	}
	what := "moving sign-in to " + target
	switch {
	case target == h.current && domain == h.domain:
		what = "putting sign-in back at " + target + " after a switch that didn't finish"
	case target == h.current:
		what = "moving the console's sign-in from " + orNone(h.domain) + " to " + orNone(domain)
	}
	run := &switchRun{target: target, domain: domain, phase: what}
	h.running, h.failed, h.unsettled = run, nil, true
	from, fromDomain, ctx := h.current, h.domain, h.ctx
	go h.switchTo(ctx, run, from, fromDomain, previous)
	return h.current, false, ReasonSwitching, what, nil
}

// orNone names a domain's console origin, or says there's none.
func orNone(domain string) string {
	if domain == "" {
		return "loopback only"
	}
	return "https://" + domain
}

// setPhase says what run does now.
func (h *HTTPS) setPhase(run *switchRun, phase string) {
	h.mu.Lock()
	run.phase = phase
	h.mu.Unlock()
}

// switchTo runs a switch from the issuer from (and the domain fromDomain)
// to run's, and records how it ended.
func (h *HTTPS) switchTo(ctx context.Context, run *switchRun, from, fromDomain, previous string) {
	ctx, cancel := context.WithTimeout(ctx, switchTimeout)
	defer cancel()
	if from != run.target {
		log.Printf("thunderid: moving sign-in from %s to %s", from, run.target)
	}
	leftover, err := h.doSwitch(ctx, run, from, fromDomain, previous)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.running = nil
	if err != nil {
		h.failed = &switchFailure{target: run.target, domain: run.domain, err: err, at: h.o.Now()}
		// What it registered for a target that may never be reached: a
		// tidy removes it once the setting settles, less what's needed
		// then, so a domain given up leaves no redirect behind. Never the
		// install's own <issuer>/console, which a switch back to it
		// registers too.
		if leftover = h.ours(leftover); !leftover.empty() {
			h.leftover, h.leftoverAt = merge(h.leftover, leftover), h.o.Now()
		}
		log.Printf("thunderid: moving sign-in to %s failed, tried again in %s: %v", run.target, h.o.Retry, err)
		return
	}
	if !leftover.empty() {
		h.leftover = merge(h.leftover, leftover)
		h.leftoverAt = h.o.Now()
	}
	if from != run.target {
		log.Printf("thunderid: sign-in is at %s", run.target)
	}
}

// doSwitch is switchTo's work. It answers what it couldn't remove at the
// end: the switch has happened, so that's no failure. A failure after
// step 1 began answers what step 1 registered, with the error.
func (h *HTTPS) doSwitch(ctx context.Context, run *switchRun, from, fromDomain, previous string) (Redirects, error) {
	if h.o.Check != nil {
		if err := h.o.Check(run.target); err != nil {
			return Redirects{}, err
		}
	}
	add := h.needed(run.target, run.domain)
	if run.target == from {
		add.Console = nil // its own, there already
	}
	remove := h.leftBehind(from, fromDomain, run.target, run.domain).without(h.needed(run.target, run.domain))

	// 1. What the new issuer and domain need, while the issuer served now
	// still signs in.
	if !add.empty() {
		h.setPhase(run, "registering the redirects for "+run.target)
		if err := h.edit(ctx, []string{from, previous, run.target}, add, Redirects{}); err != nil {
			return add, fmt.Errorf("register the redirects first: %w", err)
		}
	}
	// 2. The chart, unless it has the issuer already (a switch that
	// failed after it, or only the domain changed).
	installed, err := h.deployer.InstalledIssuer(ctx)
	if err != nil {
		return add, err
	}
	if installed != run.target {
		h.setPhase(run, "giving the identity provider its new issuer, "+run.target+", and waiting for its restart")
		if err := h.deployer.Ensure(ctx, run.target); err != nil {
			return add, fmt.Errorf("deploy: %w", err)
		}
	}
	if err := CheckReady(ctx, h.client); err != nil {
		return add, err
	}
	// 3. The route and serendipd.
	h.setPhase(run, "moving the route and serendipd's token checks to "+run.target)
	if err := h.lock(ctx); err != nil {
		return add, err
	}
	err = h.apply(ctx, run)
	h.unlock()
	if err != nil {
		return add, err
	}
	// 4. What the issuer and domain left behind registered.
	if remove.empty() {
		return Redirects{}, nil
	}
	if err := h.edit(ctx, []string{run.target}, Redirects{}, remove); err != nil {
		log.Printf("thunderid: sign-in moved to %s, but its old redirects stay registered for now (tried again later): %v", run.target, err)
		return remove, nil
	}
	return Redirects{}, nil
}

// apply moves the route and serendipd to run's issuer and records it as
// current; the caller holds the lock.
func (h *HTTPS) apply(ctx context.Context, run *switchRun) error {
	h.mu.Lock()
	ep := h.ep
	h.mu.Unlock()
	if err := EnsureRoute(ctx, h.client, ep, run.target); err != nil {
		return err
	}
	if h.o.Use != nil {
		if err := h.o.Use(ctx, run.target, run.domain); err != nil {
			return fmt.Errorf("serendipd taking the new issuer: %w", err)
		}
	}
	h.mu.Lock()
	h.current, h.domain, h.unsettled = run.target, run.domain, false
	h.mu.Unlock()
	return nil
}

// startTidy removes the leftovers in the background; the caller holds mu,
// and no switch or other tidy runs (tidying keeps it that way until it
// ends).
func (h *HTTPS) startTidy() {
	remove := h.leftover.without(h.needed(h.current, h.domain))
	issuer, ctx := h.current, h.ctx
	h.leftover, h.leftoverAt = Redirects{}, time.Time{}
	if remove.empty() {
		return
	}
	h.tidying = true
	go func() {
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		err := h.edit(ctx, []string{issuer}, Redirects{}, remove)
		h.mu.Lock()
		defer h.mu.Unlock()
		h.tidying = false
		if err != nil {
			log.Printf("thunderid: old redirects stay registered for now (tried again later): %v", err)
			h.leftover, h.leftoverAt = merge(h.leftover, remove), h.o.Now()
		}
	}()
}

// needed are the URIs issuer and domain need registered.
func (h *HTTPS) needed(issuer, domain string) Redirects {
	r := Redirects{Console: []string{issuer + "/console"}}
	if domain != "" && h.o.Console != nil {
		c := h.o.Console(domain)
		r.Callback, r.PostLogout = nonEmpty(c.Callback), nonEmpty(c.PostLogout)
	}
	return r
}

// ours keeps of r what HTTPS may remove: the console's URIs under a
// domain, and <issuer>/console only for an https issuer that isn't the
// override (leftBehind's rule).
func (h *HTTPS) ours(r Redirects) Redirects {
	var console []string
	for _, c := range r.Console {
		issuer := strings.TrimSuffix(c, "/console")
		if strings.HasPrefix(issuer, httpsIssuerPrefix) && issuer != h.o.Override {
			console = append(console, c)
		}
	}
	r.Console = console
	return r
}

// leftBehind are the URIs a switch from the issuer from and the domain
// fromDomain registered that the new ones don't use: an https issuer's
// <issuer>/console, and the console's URIs under the old domain (taken
// from an https issuer's name when serendipd started since). The
// install's issuer and an override are never HTTPS's to remove.
func (h *HTTPS) leftBehind(from, fromDomain, target, domain string) Redirects {
	var r Redirects
	managed := strings.HasPrefix(from, httpsIssuerPrefix) && from != h.o.Override
	if managed && from != target {
		r.Console = []string{from + "/console"}
	}
	if fromDomain == "" && managed {
		fromDomain = strings.TrimPrefix(from, httpsIssuerPrefix)
	}
	if fromDomain != "" && fromDomain != domain && h.o.Console != nil {
		c := h.o.Console(fromDomain)
		r.Callback, r.PostLogout = nonEmpty(c.Callback), nonEmpty(c.PostLogout)
	}
	return r
}

// edit signs in under the first of issuers that works and registers add
// and removes remove, one edit at a time.
func (h *HTTPS) edit(ctx context.Context, issuers []string, add, remove Redirects) error {
	return h.managing(ctx, issuers, func(hc *http.Client, token string) error {
		return updateRedirects(ctx, h.base, hc, token, add, remove)
	})
}

// managing signs in to the management API under the first of issuers that
// works and runs do, one at a time: every change of a client reads it and
// replaces it whole.
func (h *HTTPS) managing(ctx context.Context, issuers []string, do func(hc *http.Client, token string) error) error {
	select {
	case h.editing <- struct{}{}:
	case <-ctx.Done():
		return fmt.Errorf("thunderid: wait for another edit of the clients: %w", ctx.Err())
	}
	defer func() { <-h.editing }()
	password, err := AdminPassword(ctx, h.client)
	if err != nil {
		return err
	}
	hc := noRedirects(h.mgmt)
	token, err := managementTokenFirst(ctx, h.base, hc, issuers, h.deployer.AdminUsername(), string(password))
	if err != nil {
		return err
	}
	return do(hc, token)
}

func (h *HTTPS) lock(ctx context.Context) error {
	select {
	case h.applying <- struct{}{}:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("thunderid: wait for the issuer's switch: %w", ctx.Err())
	}
}

func (h *HTTPS) unlock() { <-h.applying }

// managementClient reaches ThunderID's management API through the
// API server's port-forward (kubernetes.Client.ServiceDialer), the one
// channel that keeps the Authorization header (ADR 0015).
func managementClient(client *kubernetes.Client) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DialContext: client.ServiceDialer(Namespace, ServiceName, ServicePort),
			// Idle tunnels are dropped soon, so a restarted pod is picked up
			// by the next connection's lookup.
			IdleConnTimeout: 30 * time.Second,
			MaxIdleConns:    2,
		},
		Timeout: 15 * time.Second,
	}
}

func merge(a, b Redirects) Redirects {
	add := func(list []string, more []string) []string {
		for _, u := range more {
			if !slices.Contains(list, u) {
				list = append(list, u)
			}
		}
		return list
	}
	return Redirects{Console: add(a.Console, b.Console), Callback: add(a.Callback, b.Callback), PostLogout: add(a.PostLogout, b.PostLogout)}
}

func nonEmpty(s string) []string {
	if s == "" {
		return nil
	}
	return []string{s}
}
