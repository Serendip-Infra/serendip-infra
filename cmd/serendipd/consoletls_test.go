package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

const consoleDomain = "console.test"

var consoleRef = reconcile.SecretRef{Namespace: "serendip-system", Name: "serendip-console"}

// testCA issues key pairs for the tests.
type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pool *x509.CertPool
}

func newTestCA(t *testing.T) *testCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return &testCA{cert: cert, key: key, pool: pool}
}

// issue is a PEM key pair for names (an IP address goes in as one), and
// its leaf's fingerprint.
func (ca *testCA) issue(t *testing.T, serial int64, names ...string) (certPEM, keyPEM []byte, sum string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(serial), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	for _, n := range names {
		if ip := net.ParseIP(n); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else {
			tmpl.DNSNames = append(tmpl.DNSNames, n)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	k, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	s := sha256.Sum256(der)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: k}), hex.EncodeToString(s[:])
}

// fakeSecrets is the key pairs' Secrets.
type fakeSecrets struct {
	mu      sync.Mutex
	pairs   map[reconcile.SecretRef]keyPairSecret
	version int
	err     error
	reads   int
}

func (f *fakeSecrets) put(ref reconcile.SecretRef, cert, key []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pairs == nil {
		f.pairs = map[reconcile.SecretRef]keyPairSecret{}
	}
	f.version++
	f.pairs[ref] = keyPairSecret{version: fmt.Sprint(f.version), cert: cert, key: key}
}

func (f *fakeSecrets) remove(ref reconcile.SecretRef) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.pairs, ref)
}

func (f *fakeSecrets) read(_ context.Context, ref reconcile.SecretRef) (keyPairSecret, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	if f.err != nil {
		return keyPairSecret{}, f.err
	}
	s, ok := f.pairs[ref]
	if !ok {
		return keyPairSecret{}, errKeyPairMissing
	}
	return s, nil
}

// fakeLogin is the identity provider, simulated: any code signs sub-1 in.
type fakeLogin struct {
	mu    sync.Mutex
	nonce string
}

func (f *fakeLogin) AuthCodeURL(_ context.Context, state, nonce, _ string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nonce = nonce
	return "https://identity.test/authorize?state=" + url.QueryEscape(state), nil
}

func (f *fakeLogin) Exchange(context.Context, string, string) (identity.Tokens, error) {
	return identity.Tokens{AccessToken: "at-1", RefreshToken: "rt-1", IDToken: "idt-1", Expiry: time.Now().Add(time.Hour)}, nil
}

func (f *fakeLogin) Refresh(context.Context, string) (identity.Tokens, error) {
	return identity.Tokens{}, identity.ErrInvalidCredential
}

func (f *fakeLogin) Revoke(context.Context, string) error { return nil }

func (f *fakeLogin) EndSessionURL(context.Context, string) (string, error) {
	return "https://identity.test/logout", nil
}

func (f *fakeLogin) VerifyIDToken(_ context.Context, _, nonce string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if nonce == "" || nonce != f.nonce {
		return "", identity.ErrInvalidCredential
	}
	return "sub-1", nil
}

type fakeAuthn struct{}

func (fakeAuthn) Authenticate(_ context.Context, token string) (identity.Principal, error) {
	if token == "at-1" {
		return identity.Principal{Subject: "sub-1", Name: "admin"}, nil
	}
	return identity.Principal{}, identity.ErrInvalidCredential
}

// consoleWorld is serendipd's API server and console, with the TLS listener
// beside them.
type consoleWorld struct {
	console  *api.Console
	listener *consoleListener
	secrets  *fakeSecrets
	ca       *testCA
}

func newConsoleWorld(t *testing.T, plain string) *consoleWorld {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	origin, err := api.ParseOrigin("http://localhost:8088", false)
	if err != nil {
		t.Fatal(err)
	}
	// One fake for both listeners' logins (spec 034 T012: over TLS the
	// console signs in through its own relying party).
	login := &fakeLogin{}
	c := &api.Console{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("shell")) }),
		Origin: origin, Login: func() identity.LoginClient { return login }, TLSLogin: func() identity.LoginClient { return login },
		Sessions: api.NewSessions(api.SessionConfig{})}
	srv := api.NewServer(db, event.NewInProcessBus(), nil, fakeAuthn{}, nil, nil, c)
	w := &consoleWorld{console: c, secrets: &fakeSecrets{}, ca: newTestCA(t)}
	w.listener = newConsoleListener("127.0.0.1:0", plain, srv.Handler, c, w.secrets.read)
	w.listener.every = 20 * time.Millisecond
	t.Cleanup(w.listener.Close)
	return w
}

// client reaches the TLS listener as a browser at https://console.test
// would: each request on a new connection, so each sees the key pair served
// then.
func (w *consoleWorld) client(t *testing.T) *http.Client {
	t.Helper()
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, w.listener.Addr())
		},
		TLSClientConfig:   &tls.Config{RootCAs: w.ca.pool, ServerName: consoleDomain, MinVersion: tls.VersionTLS12},
		DisableKeepAlives: true,
	}
	t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Transport: tr, Timeout: 5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (w *consoleWorld) ensure(t *testing.T, domain string) (bool, string, string) {
	t.Helper()
	ready, reason, message, err := w.listener.EnsureConsoleTLS(context.Background(), domain, consoleRef)
	if err != nil {
		t.Fatalf("EnsureConsoleTLS(%q): %v", domain, err)
	}
	return ready, reason, message
}

// tlsGet is a GET over the TLS listener; served is the fingerprint of the
// certificate the connection got.
func tlsGet(t *testing.T, c *http.Client, path string, cookies ...*http.Cookie) (resp *http.Response, served string) {
	t.Helper()
	r, _ := http.NewRequest(http.MethodGet, "https://"+consoleDomain+path, nil)
	r.Header.Set(api.CSRFHeader, "1")
	for _, ck := range cookies {
		r.AddCookie(ck)
	}
	resp, err := c.Do(r)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	resp.Body.Close()
	s := sha256.Sum256(resp.TLS.PeerCertificates[0].Raw)
	return resp, hex.EncodeToString(s[:])
}

func cookieNamed(resp *http.Response, name string) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// Plan decision 11, T011's verify: a replaced key pair is served without
// a restart, and a session made before keeps working.
func TestConsoleListener_ReplacedKeyPairKeepsSessions(t *testing.T) {
	w := newConsoleWorld(t, "127.0.0.1:8088")
	certA, keyA, sumA := w.ca.issue(t, 2, consoleDomain)
	w.secrets.put(consoleRef, certA, keyA)
	if ready, reason, message := w.ensure(t, consoleDomain); !ready {
		t.Fatalf("not ready: %s: %s", reason, message)
	}
	if o := w.console.TLSOrigin(); o == nil || o.String() != "https://"+consoleDomain {
		t.Fatalf("the console's TLS origin = %v", o)
	}
	addr := w.listener.Addr()
	c := w.client(t)

	// Sign in over TLS.
	resp, served := tlsGet(t, c, "/auth/login?return=/")
	if resp.StatusCode != http.StatusFound || served != sumA {
		t.Fatalf("login: %d, served %s", resp.StatusCode, short(served))
	}
	if resp.Header.Get("Strict-Transport-Security") != api.HSTS {
		t.Errorf("HSTS = %q", resp.Header.Get("Strict-Transport-Security"))
	}
	loc, _ := url.Parse(resp.Header.Get("Location"))
	resp, _ = tlsGet(t, c, "/auth/callback?code=c1&state="+url.QueryEscape(loc.Query().Get("state")), cookieNamed(resp, "__Host-serendip_login"))
	session := cookieNamed(resp, api.TLSSessionCookie)
	if resp.StatusCode != http.StatusSeeOther || session == nil || !session.Secure {
		t.Fatalf("callback: %d, session cookie %+v", resp.StatusCode, session)
	}
	if resp, served := tlsGet(t, c, "/v1/session", session); resp.StatusCode != http.StatusOK || served != sumA {
		t.Fatalf("the session before the renewal: %d, served %s", resp.StatusCode, short(served))
	}

	// The certificate is renewed: a new key pair in the same Secret.
	certB, keyB, sumB := w.ca.issue(t, 3, consoleDomain)
	w.secrets.put(consoleRef, certB, keyB)
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, served := tlsGet(t, c, "/v1/session", session)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("the session during the renewal: %d", resp.StatusCode)
		}
		if served == sumB {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("still served %s, want the renewed %s", short(served), short(sumB))
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := w.listener.Addr(); got != addr {
		t.Errorf("the listener moved from %s to %s: it was opened again", addr, got)
	}
	// The reconciler's next pass finds nothing to change.
	if ready, _, _ := w.ensure(t, consoleDomain); !ready || w.listener.Addr() != addr {
		t.Errorf("a pass after the renewal: ready %v, at %s", ready, w.listener.Addr())
	}
}

// A key pair that can't be read again, or is wrong, leaves the one served
// in place.
func TestConsoleListener_ReloadKeepsTheServedPairOnProblems(t *testing.T) {
	w := newConsoleWorld(t, "127.0.0.1:8088")
	certA, keyA, sumA := w.ca.issue(t, 2, consoleDomain)
	w.secrets.put(consoleRef, certA, keyA)
	if ready, _, _ := w.ensure(t, consoleDomain); !ready {
		t.Fatal("not ready")
	}
	c := w.client(t)
	certX, keyX, _ := w.ca.issue(t, 3, "other.test")
	for name, change := range map[string]func(){
		"gone":       func() { w.secrets.remove(consoleRef) },
		"wrong name": func() { w.secrets.put(consoleRef, certX, keyX) },
		"garbage":    func() { w.secrets.put(consoleRef, []byte("not PEM"), keyA) },
		"unreadable": func() {
			w.secrets.mu.Lock()
			w.secrets.err = errors.New("the API server is down")
			w.secrets.mu.Unlock()
		},
	} {
		change()
		reads := func() int { w.secrets.mu.Lock(); defer w.secrets.mu.Unlock(); return w.secrets.reads }
		for before := reads(); reads() < before+2; {
			time.Sleep(5 * time.Millisecond)
		}
		if _, served := tlsGet(t, c, "/healthz"); served != sumA {
			t.Errorf("%s: served %s, want the old pair", name, short(served))
		}
		w.secrets.mu.Lock()
		w.secrets.err = nil
		w.secrets.mu.Unlock()
	}
}

func TestConsoleListener_KeyPairProblemsAreNotReady(t *testing.T) {
	w := newConsoleWorld(t, "127.0.0.1:8088")
	if ready, reason, _ := w.ensure(t, consoleDomain); ready || reason != reconcile.ReasonKeyPairMissing {
		t.Errorf("no Secret: ready %v, reason %s", ready, reason)
	}
	cert, key, _ := w.ca.issue(t, 2, "other.test")
	w.secrets.put(consoleRef, cert, key)
	if ready, reason, message := w.ensure(t, consoleDomain); ready || reason != reasonKeyPairInvalid || !strings.Contains(message, "doesn't name console.test") {
		t.Errorf("another name: ready %v, %s: %s", ready, reason, message)
	}
	w.secrets.put(consoleRef, cert, []byte("not a key"))
	if ready, reason, _ := w.ensure(t, consoleDomain); ready || reason != reasonKeyPairInvalid {
		t.Errorf("a broken key: ready %v, reason %s", ready, reason)
	}
	w.secrets.err = errors.New("the API server is down")
	if _, _, _, err := w.listener.EnsureConsoleTLS(context.Background(), consoleDomain, consoleRef); err == nil {
		t.Error("a read error: no error")
	}
	if a := w.listener.Addr(); a != "" || w.console.TLSOrigin() != nil {
		t.Errorf("listening at %q with origin %v, want closed", a, w.console.TLSOrigin())
	}
}

// Turning HTTPS off closes the listener and forgets the origin; on again
// opens it.
func TestConsoleListener_OffAndOn(t *testing.T) {
	w := newConsoleWorld(t, "127.0.0.1:8088")
	cert, key, _ := w.ca.issue(t, 2, consoleDomain)
	w.secrets.put(consoleRef, cert, key)
	if ready, _, _ := w.ensure(t, consoleDomain); !ready {
		t.Fatal("not ready")
	}
	addr := w.listener.Addr()
	if ready, _, _ := w.ensure(t, ""); !ready {
		t.Fatal("off: not ready")
	}
	if w.listener.Addr() != "" || w.console.TLSOrigin() != nil {
		t.Errorf("off: listening at %q, origin %v", w.listener.Addr(), w.console.TLSOrigin())
	}
	if conn, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
		conn.Close()
		t.Errorf("off: %s still accepts connections", addr)
	}
	if ready, _, _ := w.ensure(t, ""); !ready {
		t.Error("off twice: not ready")
	}
	if ready, _, _ := w.ensure(t, consoleDomain); !ready || w.listener.Addr() == "" {
		t.Error("on again: not listening")
	}
	if resp, _ := tlsGet(t, w.client(t), "/healthz"); resp.StatusCode != http.StatusOK {
		t.Errorf("on again: %d", resp.StatusCode)
	}
}

// A listener that dies on its own is opened again: by the watcher within
// its period, or by the reconciler's next pass, whichever comes first.
func TestConsoleListener_OpensAgainAfterServeEnds(t *testing.T) {
	for _, byWatcher := range []bool{true, false} {
		w := newConsoleWorld(t, "127.0.0.1:8088")
		if !byWatcher {
			w.listener.every = time.Hour
		}
		cert, key, _ := w.ca.issue(t, 2, consoleDomain)
		w.secrets.put(consoleRef, cert, key)
		var mu sync.Mutex
		var lns []net.Listener
		opens := func() int { mu.Lock(); defer mu.Unlock(); return len(lns) }
		w.listener.listen = func(network, address string) (net.Listener, error) {
			ln, err := net.Listen(network, address)
			mu.Lock()
			lns = append(lns, ln)
			mu.Unlock()
			return ln, err
		}
		if ready, _, _ := w.ensure(t, consoleDomain); !ready {
			t.Fatal("not ready")
		}
		w.listener.lock <- struct{}{}
		run := w.listener.run
		w.listener.release()
		mu.Lock()
		lns[0].Close()
		mu.Unlock()
		<-run.done
		if byWatcher {
			for deadline := time.Now().Add(5 * time.Second); opens() < 2; time.Sleep(5 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("the watcher didn't open the listener again")
				}
			}
		} else if ready, _, _ := w.ensure(t, consoleDomain); !ready {
			t.Fatal("the pass after Serve ended: not ready")
		}
		if n := opens(); n != 2 {
			t.Errorf("by the watcher %v: %d opens, want 2", byWatcher, n)
		}
		if resp, _ := tlsGet(t, w.client(t), "/healthz"); resp.StatusCode != http.StatusOK || w.console.TLSOrigin() == nil {
			t.Errorf("by the watcher %v: opened again: %d, origin %v", byWatcher, resp.StatusCode, w.console.TLSOrigin())
		}
	}
}

// A listener that can't open names no origin, so nothing (a notification's
// link) points at a console that isn't served.
func TestConsoleListener_NoOriginWhenItCantListen(t *testing.T) {
	w := newConsoleWorld(t, "127.0.0.1:8088")
	cert, key, _ := w.ca.issue(t, 2, consoleDomain)
	w.secrets.put(consoleRef, cert, key)
	w.listener.listen = func(string, string) (net.Listener, error) { return nil, errors.New("address already in use") }
	ready, reason, message := w.ensure(t, consoleDomain)
	if ready || reason != reasonListenFailed || !strings.Contains(message, "address already in use") {
		t.Errorf("ready %v, %s: %s", ready, reason, message)
	}
	if o := w.console.TLSOrigin(); o != nil {
		t.Errorf("origin %v while nothing listens", o)
	}
}

// Criterion 13: with HTTPS on, the plain listener stays loopback only.
func TestConsoleListener_RefusesAPlainListenerOnTheNetwork(t *testing.T) {
	for _, plain := range []string{":8088", "0.0.0.0:8088", "[::]:8088", "192.168.1.22:8088", "serendip.lan:8088", "garbage"} {
		w := newConsoleWorld(t, plain)
		cert, key, _ := w.ca.issue(t, 2, consoleDomain)
		w.secrets.put(consoleRef, cert, key)
		ready, reason, message := w.ensure(t, consoleDomain)
		if ready || reason != reasonPlainNotLoopback || !strings.Contains(message, "SERENDIP_ADDR="+plain) || w.listener.Addr() != "" {
			t.Errorf("SERENDIP_ADDR=%s: ready %v, %s: %s, at %q", plain, ready, reason, message, w.listener.Addr())
		}
		if ready, _, _ := w.ensure(t, ""); !ready {
			t.Errorf("SERENDIP_ADDR=%s: off isn't ready", plain)
		}
	}
	for _, plain := range []string{"127.0.0.1:8088", "127.0.0.2:8088", "[::1]:8088", "localhost:8088", "LOCALHOST:1"} {
		if !loopbackAddr(plain) {
			t.Errorf("loopbackAddr(%q) = false", plain)
		}
	}
}

func TestCheckPlainListener(t *testing.T) {
	on := resource.HTTPSSetting{Spec: resource.HTTPSSpec{DomainSource: resource.DomainOwn, Domain: "lab.example.com"}}
	if err := checkPlainListener(":8080", on); err == nil || !strings.Contains(err.Error(), "SERENDIP_ADDR=:8080") || !strings.Contains(err.Error(), "https://lab.example.com") {
		t.Errorf("on, every interface: %v", err)
	}
	if err := checkPlainListener("127.0.0.1:8088", on); err != nil {
		t.Errorf("on, loopback: %v", err)
	}
	if err := checkPlainListener(":8080", resource.HTTPSSetting{Spec: resource.HTTPSSpec{DomainSource: resource.DomainLocalhost}}); err != nil {
		t.Errorf("off, every interface: %v", err)
	}
	// The same rule refuses a change that turns HTTPS on (wireHTTPS).
	if err := plainListenerLoopback(":8080")(); err == nil || !strings.Contains(err.Error(), "SERENDIP_ADDR=:8080") {
		t.Errorf("a change, every interface: %v", err)
	}
	if err := plainListenerLoopback("127.0.0.1:8088")(); err != nil {
		t.Errorf("a change, loopback: %v", err)
	}
}

// At startup the stored setting is served before the engine's first pass,
// and once the reconciler has asked, startup stands back.
func TestConsoleListener_ServesTheStoredSettingAtStartup(t *testing.T) {
	ctx := context.Background()
	on := resource.HTTPSSetting{Spec: resource.HTTPSSpec{DomainSource: resource.DomainOwn, Domain: consoleDomain}}
	stored := func(context.Context) (resource.HTTPSSetting, error) { return on, nil }
	keyPair := func(resource.HTTPSSetting) reconcile.SecretRef { return consoleRef }

	w := newConsoleWorld(t, "127.0.0.1:8088")
	if done, problem := w.listener.tryStored(ctx, stored, keyPair); done || !strings.Contains(problem, "isn't there yet") {
		t.Errorf("before the key pair: done %v, %q", done, problem)
	}
	cert, key, _ := w.ca.issue(t, 2, consoleDomain)
	w.secrets.put(consoleRef, cert, key)
	w.listener.serveStored(ctx, stored, keyPair)
	if w.listener.Addr() == "" || w.console.TLSOrigin() == nil {
		t.Fatal("the stored setting isn't served")
	}

	// The reconciler turned HTTPS off first: startup doesn't turn it on.
	w = newConsoleWorld(t, "127.0.0.1:8088")
	w.secrets.put(consoleRef, cert, key)
	if ready, _, _ := w.ensure(t, ""); !ready {
		t.Fatal("off: not ready")
	}
	if done, _ := w.listener.tryStored(ctx, stored, keyPair); !done || w.listener.Addr() != "" {
		t.Errorf("after the reconciler asked: done %v, listening at %q", done, w.listener.Addr())
	}

	// Off in the store: nothing to serve.
	w = newConsoleWorld(t, "127.0.0.1:8088")
	off := func(context.Context) (resource.HTTPSSetting, error) { return resource.DefaultHTTPS(), nil }
	if done, _ := w.listener.tryStored(ctx, off, keyPair); !done || w.listener.Addr() != "" {
		t.Errorf("off in the store: done %v, listening at %q", done, w.listener.Addr())
	}
}

// A wait for the listener's lock honours the caller's context (the
// engine's 10 s bound).
func TestConsoleListener_LockHonoursTheContext(t *testing.T) {
	w := newConsoleWorld(t, "127.0.0.1:8088")
	w.listener.lock <- struct{}{}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, _, _, err := w.listener.EnsureConsoleTLS(ctx, consoleDomain, consoleRef); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want the deadline", err)
	}
	w.listener.release()
}

// Notification links follow the console to its domain.
func TestPublicConsoleURL(t *testing.T) {
	w := newConsoleWorld(t, "127.0.0.1:8088")
	link := publicConsoleURL(w.console)
	if got := link(); got != "http://localhost:8088" {
		t.Errorf("before HTTPS: %q", got)
	}
	if err := w.console.SetTLSOrigin(consoleDomain); err != nil {
		t.Fatal(err)
	}
	if got := link(); got != "https://console.test" {
		t.Errorf("with HTTPS: %q", got)
	}
}
