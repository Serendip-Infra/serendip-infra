package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// The console listener's timings (spec 034 plan decision 11).
const (
	// keyPairEvery is how often the served key pair is read again, so a
	// renewal is served within a minute without a restart.
	keyPairEvery = 30 * time.Second
	// keyPairReadTimeout bounds one read of the key pair's Secret.
	keyPairReadTimeout = 5 * time.Second
	// consoleTLSShutdown is how long requests in flight get when the
	// listener closes, before their connections are cut.
	consoleTLSShutdown = 5 * time.Second
	// storedRetryFirst and storedRetryMax pace the bring-up at startup
	// while the key pair can't be read yet.
	storedRetryFirst = 10 * time.Second
	storedRetryMax   = 5 * time.Minute
)

// The console step's reasons when it isn't ready (the HTTPS setting's
// console condition).
const (
	reasonPlainNotLoopback = "PlainListenerNotLoopback"
	reasonKeyPairInvalid   = "KeyPairInvalid"
	reasonListenFailed     = "ListenFailed"
)

// errKeyPairMissing is a key pair reader's answer when its Secret isn't
// there.
var errKeyPairMissing = errors.New("the key pair's Secret isn't there")

// keyPairSecret is a key pair as stored: its Secret's version (unchanged
// means the same pair) and the PEM.
type keyPairSecret struct {
	version   string
	cert, key []byte
}

// servedKeyPair is the key pair the console's TLS listener serves.
type servedKeyPair struct {
	ref     reconcile.SecretRef
	version string
	domain  string
	cert    *tls.Certificate
	// sha256 is the leaf's fingerprint, lower-case hex, for the log.
	sha256 string
}

// consoleRun is one opening of the TLS listener.
type consoleRun struct {
	srv  *http.Server
	addr string
	// done closes when Serve returns.
	done chan struct{}
	// stopWatch ends the key pair's watcher; watched closes when it has.
	stopWatch context.CancelFunc
	watched   chan struct{}
}

// consoleListener serves the console over TLS (spec 034 plan decision 11):
// the HTTPS reconciler's ConsoleTLS. It opens SERENDIP_TLS_ADDR only while
// the setting isn't localhost, serves the API server's own handler (the
// console tells the listeners apart by the connection), and reads the key
// pair again every keyPairEvery: a renewal is served to new connections
// without a restart, and sessions, which live in memory, carry on.
//
// It binds every interface by default so the gateway can reach it, which
// puts the console's TLS port on the LAN (RP-320).
type consoleListener struct {
	addr string
	// plain is SERENDIP_ADDR, which must be a loopback address while this
	// listener is on (spec criterion 13).
	plain   string
	handler http.Handler
	// console is nil when serendipd serves the API alone.
	console *api.Console
	read    func(context.Context, reconcile.SecretRef) (keyPairSecret, error)
	listen  func(network, address string) (net.Listener, error)
	every   time.Duration

	// lock is held across a change and a reload. A channel, so a wait
	// honours the caller's context (the engine's bound).
	lock chan struct{}
	// Under lock:
	asked    bool
	domain   string
	run      *consoleRun
	watchErr string

	// pair is what GetCertificate serves.
	pair atomic.Pointer[servedKeyPair]
}

// newConsoleListener returns the console's TLS listener on addr, closed.
// plain is the plain listener's address (SERENDIP_ADDR).
func newConsoleListener(addr, plain string, handler http.Handler, console *api.Console,
	read func(context.Context, reconcile.SecretRef) (keyPairSecret, error)) *consoleListener {
	if addr == "" {
		addr = defaultTLSAddr
	}
	return &consoleListener{addr: addr, plain: plain, handler: handler, console: console, read: read,
		listen: net.Listen, every: keyPairEvery, lock: make(chan struct{}, 1)}
}

var _ reconcile.ConsoleTLS = (*consoleListener)(nil)

func (l *consoleListener) acquire(ctx context.Context) error {
	select {
	case l.lock <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (l *consoleListener) release() { <-l.lock }

// EnsureConsoleTLS serves the console over TLS for domain with the key pair
// at keyPair, or, with "", closes the TLS listener.
func (l *consoleListener) EnsureConsoleTLS(ctx context.Context, domain string, keyPair reconcile.SecretRef) (bool, string, string, error) {
	if err := l.acquire(ctx); err != nil {
		return false, "", "", err
	}
	defer l.release()
	l.asked = true
	return l.ensureLocked(ctx, domain, keyPair)
}

func (l *consoleListener) ensureLocked(ctx context.Context, domain string, ref reconcile.SecretRef) (bool, string, string, error) {
	if domain == "" {
		l.stopLocked(ctx)
		return true, "", "", nil
	}
	if !loopbackAddr(l.plain) {
		return false, reasonPlainNotLoopback, plainNotLoopback(l.plain), nil
	}
	pair, reason, message, err := l.load(ctx, domain, ref)
	if err != nil || reason != "" {
		return false, reason, message, err
	}
	// The origin is set before anything is served under it; it's cleared
	// again below if the listener can't open, so nothing (a notification's
	// link) names an origin that nothing serves.
	if l.console != nil {
		if err := l.console.SetTLSOrigin(domain); err != nil {
			return false, reconcile.ReasonHTTPSInvalidSetting, "the console's origin: " + err.Error(), nil
		}
	}
	// The first pair is logged as the listener opens.
	if old := l.pair.Swap(pair); old != pair && l.run != nil {
		log.Printf("serendipd: the console's TLS key pair is now Secret %s/%s (sha256 %s)", ref.Namespace, ref.Name, short(pair.sha256))
	}
	l.domain = domain
	if l.run != nil {
		select {
		case <-l.run.done:
			// Serve ended on its own (logged as it did): open again.
			l.closeRunLocked(ctx)
		default:
			return true, "", "", nil
		}
	}
	if err := l.startLocked(); err != nil {
		if l.console != nil {
			_ = l.console.SetTLSOrigin("")
		}
		return false, reasonListenFailed, fmt.Sprintf("the console can't listen over TLS on SERENDIP_TLS_ADDR=%s: %v", l.addr, err), nil
	}
	return true, "", "", nil
}

// load reads and checks the key pair at ref for domain. The pair served
// now is answered again when its Secret hasn't changed. A reason is a
// problem with the key pair; an error is one reading it.
func (l *consoleListener) load(ctx context.Context, domain string, ref reconcile.SecretRef) (*servedKeyPair, string, string, error) {
	rctx, cancel := context.WithTimeout(ctx, keyPairReadTimeout)
	defer cancel()
	s, err := l.read(rctx, ref)
	switch {
	case errors.Is(err, errKeyPairMissing):
		return nil, reconcile.ReasonKeyPairMissing, fmt.Sprintf("the console's key pair (Secret %s/%s) isn't there yet", ref.Namespace, ref.Name), nil
	case err != nil:
		return nil, "", "", fmt.Errorf("read the console's key pair (Secret %s/%s): %w", ref.Namespace, ref.Name, err)
	}
	if cur := l.pair.Load(); cur != nil && s.version != "" && cur.version == s.version && cur.ref == ref && cur.domain == domain {
		return cur, "", "", nil
	}
	cert, err := tls.X509KeyPair(s.cert, s.key)
	if err != nil {
		return nil, reasonKeyPairInvalid, fmt.Sprintf("the console's key pair (Secret %s/%s) doesn't load: %v", ref.Namespace, ref.Name, err), nil
	}
	leaf := cert.Leaf
	if leaf == nil {
		if leaf, err = x509.ParseCertificate(cert.Certificate[0]); err != nil {
			return nil, reasonKeyPairInvalid, fmt.Sprintf("the console's certificate (Secret %s/%s) doesn't parse: %v", ref.Namespace, ref.Name, err), nil
		}
		cert.Leaf = leaf
	}
	if err := leaf.VerifyHostname(domain); err != nil {
		return nil, reasonKeyPairInvalid, fmt.Sprintf("the console's certificate (Secret %s/%s) doesn't name %s", ref.Namespace, ref.Name, domain), nil
	}
	sum := sha256.Sum256(leaf.Raw)
	return &servedKeyPair{ref: ref, version: s.version, domain: domain, cert: &cert, sha256: hex.EncodeToString(sum[:])}, "", "", nil
}

// certificate is the TLS listener's GetCertificate: the pair served now,
// whatever name the client asked for (a client that reaches the address
// directly is redirected to the domain by the console).
func (l *consoleListener) certificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	if p := l.pair.Load(); p != nil {
		return p.cert, nil
	}
	return nil, errors.New("the console has no key pair to serve")
}

// startLocked opens the listener and its watcher.
func (l *consoleListener) startLocked() error {
	ln, err := l.listen("tcp", l.addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           l.handler,
		ReadHeaderTimeout: api.ReadHeaderTimeout,
		ReadTimeout:       api.ReadTimeout,
		WriteTimeout:      api.WriteTimeout,
		IdleTimeout:       api.IdleTimeout,
		MaxHeaderBytes:    api.MaxHeaderBytes,
		// TLS 1.2 and up; no CurvePreferences, so Go offers its
		// post-quantum hybrid key exchange (hardening backlog H2).
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: l.certificate},
	}
	wctx, stopWatch := context.WithCancel(context.Background())
	run := &consoleRun{srv: srv, addr: ln.Addr().String(), done: make(chan struct{}), stopWatch: stopWatch, watched: make(chan struct{})}
	go func() {
		defer close(run.done)
		// ServeTLS offers HTTP/2 as well, with the config's certificate.
		if err := srv.ServeTLS(ln, "", ""); !errors.Is(err, http.ErrServerClosed) {
			log.Printf("serendipd: the console's TLS listener on %s stopped: %v (opened again within %s)", run.addr, err, l.every)
		}
	}()
	go l.watch(wctx, run.watched)
	l.run = run
	log.Printf("serendipd: the console listens over TLS on %s for https://%s (certificate sha256 %s, HSTS on)", run.addr, l.domain, short(l.pair.Load().sha256))
	return nil
}

// stopLocked closes the listener, if open, then forgets the origin and the
// key pair. Requests in flight get consoleTLSShutdown, or until ctx ends.
func (l *consoleListener) stopLocked(ctx context.Context) {
	if l.run != nil {
		addr := l.run.addr
		l.closeRunLocked(ctx)
		log.Printf("serendipd: the console no longer listens over TLS on %s", addr)
	}
	if l.console != nil {
		_ = l.console.SetTLSOrigin("")
	}
	l.pair.Store(nil)
	l.domain, l.watchErr = "", ""
}

// closeRunLocked shuts the current run down: its watcher first (which
// gives up waiting for the lock once told to stop), then the server, with
// consoleTLSShutdown for requests in flight, or until ctx ends (the
// engine's bound), when their connections are cut.
func (l *consoleListener) closeRunLocked(ctx context.Context) {
	run := l.run
	l.run = nil
	run.stopWatch()
	<-run.watched
	sctx, cancel := context.WithTimeout(ctx, consoleTLSShutdown)
	defer cancel()
	if err := run.srv.Shutdown(sctx); err != nil {
		_ = run.srv.Close()
	}
	<-run.done
}

// watch reads the key pair again every l.every until ctx ends.
func (l *consoleListener) watch(ctx context.Context, done chan<- struct{}) {
	defer close(done)
	t := time.NewTicker(l.every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		l.reload(ctx)
	}
}

// reload serves the key pair's Secret anew if it changed. A pair that
// can't be read or is wrong leaves the one served in place, and is logged
// once per problem. A listener whose Serve ended on its own is opened
// again first.
func (l *consoleListener) reload(ctx context.Context) {
	if l.acquire(ctx) != nil {
		return
	}
	defer l.release()
	cur := l.pair.Load()
	if cur == nil || l.run == nil || ctx.Err() != nil {
		return
	}
	select {
	case <-l.run.done:
		l.reopenLocked()
		return
	default:
	}
	pair, _, message, err := l.load(ctx, l.domain, cur.ref)
	if err != nil {
		message = err.Error()
	}
	if message != "" {
		if message != l.watchErr {
			log.Printf("serendipd: the console's key pair wasn't read again (the one served, sha256 %s, stays): %s", short(cur.sha256), message)
		}
		l.watchErr = message
		return
	}
	if l.watchErr != "" {
		log.Printf("serendipd: the console's key pair reads again")
		l.watchErr = ""
	}
	if pair != cur {
		l.pair.Store(pair)
		log.Printf("serendipd: the console's TLS key pair changed (sha256 %s, was %s): new connections get it", short(pair.sha256), short(cur.sha256))
	}
}

// reopenLocked opens the listener again after its Serve ended on its own,
// from the watcher: it can't wait for itself, so the dead run's watcher
// (the caller) is only told to stop, and ends once reload returns.
func (l *consoleListener) reopenLocked() {
	dead := l.run
	l.run = nil
	dead.stopWatch()
	_ = dead.srv.Close()
	if err := l.startLocked(); err != nil {
		if l.console != nil {
			_ = l.console.SetTLSOrigin("")
		}
		log.Printf("serendipd: the console can't listen over TLS on %s again: %v (tried again on the HTTPS setting's next pass)", l.addr, err)
	}
}

// serveStored serves the console over TLS from the stored setting as
// serendipd starts. The HTTPS reconciler's first pass waits for setup, a
// restore's review and the engine, so without this the console would be
// unreachable at its domain after each restart until then. It retries
// while the key pair can't be read, and stands back for good once the
// reconciler has asked, or ctx ends.
func (l *consoleListener) serveStored(ctx context.Context, setting func(context.Context) (resource.HTTPSSetting, error),
	keyPair func(resource.HTTPSSetting) reconcile.SecretRef) {
	wait := storedRetryFirst
	for {
		done, problem := l.tryStored(ctx, setting, keyPair)
		if done {
			return
		}
		log.Printf("serendipd: the console isn't served over TLS yet (retrying in %s, until the HTTPS setting's first pass): %s", wait, problem)
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		wait = min(2*wait, storedRetryMax)
	}
}

// tryStored is one try of serveStored; done says to stop trying.
func (l *consoleListener) tryStored(ctx context.Context, setting func(context.Context) (resource.HTTPSSetting, error),
	keyPair func(resource.HTTPSSetting) reconcile.SecretRef) (done bool, problem string) {
	if err := l.acquire(ctx); err != nil {
		return true, ""
	}
	defer l.release()
	if l.asked {
		return true, ""
	}
	s, err := setting(ctx)
	if err != nil {
		return false, "read the HTTPS setting: " + err.Error()
	}
	if !s.Spec.On() {
		return true, ""
	}
	ready, _, message, err := l.ensureLocked(ctx, s.Spec.Domain, keyPair(s))
	switch {
	case err != nil:
		return false, err.Error()
	case !ready:
		return false, message
	}
	return true, ""
}

// Close closes the listener, if open, for good. serendipd calls it as it
// stops, once the engine has; a second call does nothing. Its wait for the
// lock isn't cancellable: whoever holds it lets go within a key pair read
// (keyPairReadTimeout) and a shutdown (consoleTLSShutdown).
func (l *consoleListener) Close() {
	l.lock <- struct{}{}
	defer l.release()
	l.asked = true
	l.stopLocked(context.Background())
}

// Addr is the address the listener is bound to, "" while closed.
func (l *consoleListener) Addr() string {
	l.lock <- struct{}{}
	defer l.release()
	if l.run == nil {
		return ""
	}
	return l.run.addr
}

// loopbackAddr says whether addr (host:port, SERENDIP_ADDR) listens on a
// loopback address only: localhost, or a loopback IP. An empty host is
// every interface.
func loopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// plainNotLoopback says why a non-loopback SERENDIP_ADDR is refused with
// HTTPS on.
func plainNotLoopback(addr string) string {
	return fmt.Sprintf("SERENDIP_ADDR=%s isn't a loopback address: with HTTPS on, the plain listener would serve the console "+
		"in clear to other machines (spec 034 criterion 13). Set SERENDIP_ADDR=127.0.0.1:<port> and restart serendipd", addr)
}

// checkPlainListener refuses to start with HTTPS on and a plain listener
// that other machines can reach (plan decision 11).
func checkPlainListener(addr string, s resource.HTTPSSetting) error {
	if s.Spec.On() && !loopbackAddr(addr) {
		return fmt.Errorf("HTTPS is on (https://%s): %s", s.Spec.Domain, plainNotLoopback(addr))
	}
	return nil
}

// kubeKeyPairs reads a key pair from its Secret (tls.crt and tls.key).
func kubeKeyPairs(client *kubernetes.Client) func(context.Context, reconcile.SecretRef) (keyPairSecret, error) {
	return func(ctx context.Context, ref reconcile.SecretRef) (keyPairSecret, error) {
		raw, err := client.GetRaw(ctx, "/api/v1/namespaces/"+url.PathEscape(ref.Namespace)+"/secrets/"+url.PathEscape(ref.Name))
		if errors.Is(err, kubernetes.ErrNotFound) {
			return keyPairSecret{}, errKeyPairMissing
		}
		if err != nil {
			return keyPairSecret{}, err
		}
		var s struct {
			Metadata struct {
				ResourceVersion string `json:"resourceVersion"`
			} `json:"metadata"`
			Data struct {
				Cert []byte `json:"tls.crt"`
				Key  []byte `json:"tls.key"`
			} `json:"data"`
		}
		if err := json.Unmarshal(raw, &s); err != nil {
			return keyPairSecret{}, fmt.Errorf("decode the Secret: %w", err)
		}
		if len(s.Data.Cert) == 0 || len(s.Data.Key) == 0 {
			// cert-manager makes the Secret before it has issued into it.
			return keyPairSecret{}, errKeyPairMissing
		}
		return keyPairSecret{version: s.Metadata.ResourceVersion, cert: s.Data.Cert, key: s.Data.Key}, nil
	}
}

// publicConsoleURL answers the console's origin as people reach it now:
// its domain while it's served over TLS, else the plain listener's origin
// (for "View in console" links in notifications).
func publicConsoleURL(c *api.Console) func() string {
	return func() string {
		if o := c.TLSOrigin(); o != nil {
			return o.String()
		}
		return c.Origin.String()
	}
}

// short is a fingerprint's first 16 hex digits, for the log.
func short(sum string) string {
	if len(sum) > 16 {
		return sum[:16]
	}
	return sum
}
