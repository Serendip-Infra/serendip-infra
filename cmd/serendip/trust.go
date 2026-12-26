package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Trust by fingerprint (spec 034 plan decision 12). A server whose
// certificate comes from Serendip's own CA can't be verified with this
// machine's roots, so the first `serendip login` shows the root's SHA-256
// and asks once, as SSH does; the root is then kept beside the CLI's
// configuration and is the only extra root, for that server's host and the
// names under it (its sign-in at identity.<host>). A different root later is
// refused, naming both fingerprints. Nothing turns verification off.

// rootsPath holds, for each server host, the root the person trusted.
func rootsPath(dir string) string { return filepath.Join(dir, "trusted-roots.json") }

// trustedRoot is one kept root.
type trustedRoot struct {
	SHA256      string    `json:"sha256"`
	Certificate string    `json:"certificate"`
	TrustedAt   time.Time `json:"trustedAt"`
}

// serverTrust is the root trusted for one server, with what the transport
// needs to explain a refusal.
type serverTrust struct {
	// origin is the server's scheme://host[:port], whose CA route names its
	// root when a certificate can't be verified.
	origin string
	// host is the server's host name: the root holds for it and the names
	// under it.
	host string
	// root is nil when the person has trusted none for this server.
	root *x509.Certificate
}

// covers says whether the server's root may verify name: the server's
// host or a name under it.
func (t *serverTrust) covers(name string) bool {
	n := normHost(name)
	return n != "" && (n == t.host || strings.HasSuffix(n, "."+t.host))
}

func normHost(h string) string { return strings.ToLower(strings.TrimSuffix(h, ".")) }

// fingerprint is a certificate's SHA-256, lower-case hex of its DER, as
// the API's GET /v1/platform/https/ca and the console show it.
func fingerprint(c *x509.Certificate) string {
	sum := sha256.Sum256(c.Raw)
	return hex.EncodeToString(sum[:])
}

// normFingerprint lets a fingerprint be typed with colons, spaces or
// either case, as browsers and openssl print them.
func normFingerprint(s string) string {
	return strings.ToLower(strings.NewReplacer(":", "", " ", "", "-", "").Replace(strings.TrimSpace(s)))
}

// validFingerprint says whether s is a SHA-256 as normFingerprint reads it.
func validFingerprint(s string) bool {
	b, err := hex.DecodeString(normFingerprint(s))
	return err == nil && len(b) == sha256.Size
}

func loadRoots(dir string) (map[string]trustedRoot, error) {
	b, err := os.ReadFile(rootsPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return map[string]trustedRoot{}, nil
	}
	if err != nil {
		return nil, err
	}
	m := map[string]trustedRoot{}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("%w: %s; run serendip login --reset-trust (%v)", errDamagedRoots, rootsPath(dir), err)
	}
	return m, nil
}

// errDamagedRoots is a kept roots file that can't be read; --reset-trust
// removes it.
var errDamagedRoots = errors.New("the file of trusted roots is damaged")

// saveRoots writes the kept roots, readable by their owner alone, through
// a temporary file renamed into place.
func saveRoots(dir string, m map[string]trustedRoot) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := makePrivate(dir); err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".trusted-roots-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), rootsPath(dir))
}

// loadTrust is the trust for server: its kept root, if any. Only an https
// server has one. A kept root that doesn't parse, or whose SHA-256 isn't the
// one recorded, is refused rather than used or ignored.
func loadTrust(dir, server string) (*serverTrust, error) {
	u, err := url.Parse(server)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return nil, nil
	}
	t := &serverTrust{origin: "https://" + u.Host, host: normHost(u.Hostname())}
	m, err := loadRoots(dir)
	if err != nil {
		return nil, err
	}
	kept, ok := m[t.host]
	if !ok {
		return t, nil
	}
	block, _ := pem.Decode([]byte(kept.Certificate))
	var c *x509.Certificate
	if block != nil && block.Type == "CERTIFICATE" {
		c, err = x509.ParseCertificate(block.Bytes)
	}
	if block == nil || err != nil || c == nil || fingerprint(c) != normFingerprint(kept.SHA256) {
		return nil, fmt.Errorf("the root kept for %s in %s is damaged; run serendip login --reset-trust", t.host, rootsPath(dir))
	}
	t.root = c
	return t, nil
}

// keepRoot records root as trusted for host.
func keepRoot(dir, host string, root *x509.Certificate) error {
	m, err := loadRoots(dir)
	if err != nil {
		return err
	}
	m[host] = trustedRoot{
		SHA256:      fingerprint(root),
		Certificate: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: root.Raw})),
		TrustedAt:   time.Now().UTC().Truncate(time.Second),
	}
	return saveRoots(dir, m)
}

// forgetRoot forgets host's root, saying whether there was one. A file
// that can't be read is removed: it can't be trusted for any host.
func forgetRoot(dir, host string) (bool, error) {
	m, err := loadRoots(dir)
	if errors.Is(err, errDamagedRoots) {
		return true, os.Remove(rootsPath(dir))
	}
	if err != nil {
		return false, err
	}
	if _, ok := m[host]; !ok {
		return false, nil
	}
	delete(m, host)
	return true, saveRoots(dir, m)
}

// tlsConfig is the transport's TLS configuration: this machine's roots,
// plus the server's kept root, which verifies only the server's host and
// the names under it.
func (t *serverTrust) tlsConfig() *tls.Config {
	if t == nil || t.root == nil {
		return nil
	}
	// SystemCertPool fails only on a machine with no roots at all, where
	// the default would verify nothing either: the kept root alone is then
	// all that can verify.
	pool, err := x509.SystemCertPool()
	if err != nil {
		pool = x509.NewCertPool()
	}
	pool.AddCert(t.root)
	root := t.root
	return &tls.Config{
		RootCAs: pool,
		VerifyConnection: func(cs tls.ConnectionState) error {
			for _, chain := range cs.VerifiedChains {
				if len(chain) > 0 && (!chain[len(chain)-1].Equal(root) || t.covers(cs.ServerName)) {
					return nil
				}
			}
			return fmt.Errorf("the root trusted for %s isn't trusted for %s", t.host, cs.ServerName)
		},
	}
}

// untrusted is a certificate the CLI couldn't verify, explained: the root
// kept for the server, if any, and the root the certificate presents, when
// it can be found.
type untrusted struct {
	host string
	// server is the server's origin when host is the server's or under it;
	// empty for any other host.
	server    string
	kept      *x509.Certificate
	presented *x509.Certificate
	// chain is what the server sent, leaf first.
	chain []*x509.Certificate
	cause error
}

func (u *untrusted) Unwrap() error { return u.cause }

func (u *untrusted) Error() string {
	switch {
	case u.server == "":
		return fmt.Sprintf("%s's certificate isn't signed by a root this machine trusts (%v)", u.host, u.cause)
	case u.kept != nil && u.presented != nil:
		return fmt.Sprintf("%s now presents a certificate from another root: SHA-256 %s, but this CLI trusts SHA-256 %s for %s. "+
			"If the platform's CA was replaced on purpose, run serendip login --reset-trust to trust the new one; otherwise don't",
			u.host, fingerprint(u.presented), fingerprint(u.kept), u.server)
	case u.kept != nil:
		return fmt.Sprintf("%s's certificate (issued by %q) isn't from the root this CLI trusts for %s, SHA-256 %s, and the server doesn't name its root. "+
			"If the platform's certificates changed on purpose, run serendip login --reset-trust; otherwise don't",
			u.host, issuerOf(u.chain), u.server, fingerprint(u.kept))
	case u.presented != nil:
		return fmt.Sprintf("%s's certificate is signed by a root this machine doesn't trust: SHA-256 %s. "+
			"If that's your platform's own CA, run serendip login to check its fingerprint and trust it",
			u.host, fingerprint(u.presented))
	}
	return fmt.Sprintf("%s's certificate (issued by %q) isn't signed by a root this machine trusts, and the server doesn't name its root (%v)",
		u.host, issuerOf(u.chain), u.cause)
}

func issuerOf(chain []*x509.Certificate) string {
	if len(chain) == 0 {
		return ""
	}
	return clean(chain[0].Issuer.String())
}

// trustingTransport is the CLI's transport: every request verifies the
// server's certificate (tlsConfig), and a certificate that can't be
// verified comes back explained (untrusted).
type trustingTransport struct {
	base  *http.Transport
	trust *serverTrust // nil for a plain http server

	// found keeps each failing certificate's presented root a while, so a
	// failure repeated by every call (serendip mcp, the watcher's polls)
	// doesn't ask the server again each time.
	mu    sync.Mutex
	found map[string]foundRoot
}

type foundRoot struct {
	root *x509.Certificate // nil when it couldn't be found
	at   time.Time
}

// Bounds on found.
const (
	foundKeep = 5 * time.Minute
	foundMax  = 16
)

// CloseIdleConnections passes through to the transport, as http.Client
// expects of its own.
func (t *trustingTransport) CloseIdleConnections() { t.base.CloseIdleConnections() }

func (t *trustingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(r)
	if err != nil {
		return nil, t.explain(r.Context(), r.URL.Hostname(), err)
	}
	return resp, nil
}

// withHeaderTimeout is the transport with another wait for an answer's
// headers (the watcher's long poll).
func (t *trustingTransport) withHeaderTimeout(d time.Duration) *trustingTransport {
	base := t.base.Clone()
	base.ResponseHeaderTimeout = d
	return &trustingTransport{base: base, trust: t.trust}
}

// explain turns a certificate verification failure into an untrusted that
// names the roots. For the server's host and the names under it, the
// presented root is looked for (presentedRoot).
func (t *trustingTransport) explain(ctx context.Context, host string, err error) error {
	var cve *tls.CertificateVerificationError
	if !errors.As(err, &cve) {
		return err
	}
	u := &untrusted{host: host, chain: cve.UnverifiedCertificates, cause: cve.Err}
	if t.trust == nil || !t.trust.covers(host) {
		return u
	}
	u.server, u.kept = t.trust.origin, t.trust.root
	if len(u.chain) == 0 {
		return u
	}
	u.presented = t.presentedRoot(ctx, host, u.chain)
	return u
}

// presentedRoot is presentedRoot, kept a while per name and certificate.
func (t *trustingTransport) presentedRoot(ctx context.Context, host string, chain []*x509.Certificate) *x509.Certificate {
	key := normHost(host) + " " + fingerprint(chain[0])
	t.mu.Lock()
	f, ok := t.found[key]
	t.mu.Unlock()
	if ok && time.Since(f.at) < foundKeep {
		return f.root
	}
	root := presentedRoot(ctx, t.base, t.trust, host, chain)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.found == nil || len(t.found) >= foundMax {
		t.found = map[string]foundRoot{}
	}
	t.found[key] = foundRoot{root: root, at: time.Now()}
	return root
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// presentedRoot finds the root of a chain the CLI couldn't verify: the
// chain's last certificate when it's a self-signed CA, or else the CA the
// server names at GET /v1/platform/https/ca (serverCA). Either must be a
// CA that verifies the chain for host on its own; otherwise nil.
func presentedRoot(ctx context.Context, base *http.Transport, trust *serverTrust, host string, chain []*x509.Certificate) *x509.Certificate {
	if len(chain) == 0 {
		return nil
	}
	verifies := func(root *x509.Certificate) bool {
		if root == nil || !root.IsCA {
			return false
		}
		roots, inter := x509.NewCertPool(), x509.NewCertPool()
		roots.AddCert(root)
		for _, c := range chain[1:] {
			inter.AddCert(c)
		}
		_, err := chain[0].Verify(x509.VerifyOptions{Roots: roots, Intermediates: inter, DNSName: host})
		return err == nil
	}
	if last := chain[len(chain)-1]; len(chain) > 1 && last.CheckSignatureFrom(last) == nil && verifies(last) {
		return last
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ca, err := serverCA(ctx, base, trust, host, chain[0])
	if err != nil || !verifies(ca) {
		return nil
	}
	return ca
}

// serverCA asks the server's CA route over a connection that accepts
// exactly the certificate the server presents: leaf, when the server's own
// name failed, or, for a name under it (sign-in), the one the server shows
// when it's asked, unless that verifies as usual.
func serverCA(ctx context.Context, base *http.Transport, trust *serverTrust, host string, leaf *x509.Certificate) (*x509.Certificate, error) {
	if normHost(host) == trust.host {
		return fetchCA(ctx, pinnedTo(base, leaf), trust.origin)
	}
	ca, err := fetchCA(ctx, &http.Client{Transport: base, Timeout: 10 * time.Second, CheckRedirect: noRedirect}, trust.origin)
	var cve *tls.CertificateVerificationError
	if errors.As(err, &cve) && len(cve.UnverifiedCertificates) > 0 {
		return fetchCA(ctx, pinnedTo(base, cve.UnverifiedCertificates[0]), trust.origin)
	}
	return ca, err
}

// pinnedTo is a client over base's dialing that trusts exactly leaf: the
// certificate is its own root, so the handshake still checks its name and
// dates, and any other certificate fails.
func pinnedTo(base *http.Transport, leaf *x509.Certificate) *http.Client {
	tr := base.Clone()
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	tr.TLSClientConfig = &tls.Config{RootCAs: pool}
	tr.DisableKeepAlives = true
	return &http.Client{Transport: tr, Timeout: 10 * time.Second, CheckRedirect: noRedirect}
}

// caAnswer is GET /v1/platform/https/ca's answer.
type caAnswer struct {
	Certificate string `json:"certificate"`
	SHA256      string `json:"sha256"`
}

// fetchCA asks origin for its internal CA, without sign-in. The SHA-256 is
// worked out here; an answer whose own doesn't match it is refused.
func fetchCA(ctx context.Context, hc *http.Client, origin string) (*x509.Certificate, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(origin, "/")+"/v1/platform/https/ca", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		var p struct {
			Detail string `json:"detail"`
		}
		if json.Unmarshal(b, &p) == nil && p.Detail != "" {
			return nil, fmt.Errorf("GET /v1/platform/https/ca: %s: %s", resp.Status, clean(p.Detail))
		}
		return nil, fmt.Errorf("GET /v1/platform/https/ca: %s", resp.Status)
	}
	var a caAnswer
	if err := json.Unmarshal(b, &a); err != nil {
		return nil, fmt.Errorf("GET /v1/platform/https/ca: %w", err)
	}
	block, _ := pem.Decode([]byte(a.Certificate))
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errors.New("GET /v1/platform/https/ca: the answer isn't a PEM certificate")
	}
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("GET /v1/platform/https/ca: %w", err)
	}
	if a.SHA256 != "" && normFingerprint(a.SHA256) != fingerprint(c) {
		return nil, errors.New("GET /v1/platform/https/ca: the answer's SHA-256 isn't its certificate's")
	}
	return c, nil
}

// trustOptions are login's trust flags.
type trustOptions struct {
	// caSHA256 trusts a root without asking when its SHA-256 is this one
	// (for scripts), and refuses any other.
	caSHA256 string
	// reset forgets the server's kept root first.
	reset bool
}

// ensureTrusted makes sure server's certificate can be verified before
// sign-in asks it anything: by this machine's roots, by the root kept for
// it, or by a root the person confirms now by its SHA-256. It returns the
// trust to build the client with, which changes when a root is kept or
// forgotten.
func ensureTrusted(ctx context.Context, server string, o loginOptions) (*serverTrust, error) {
	su, err := url.Parse(server)
	if err != nil || su.Scheme != "https" {
		if o.trust.caSHA256 != "" || o.trust.reset {
			return nil, errors.New("--ca-sha256 and --reset-trust are for an https server")
		}
		return nil, nil // plain http, to this machine or with --insecure
	}
	if o.trust.reset {
		host := normHost(su.Hostname())
		had, err := lockedRoots(ctx, o.dir, func() (bool, error) { return forgetRoot(o.dir, host) })
		if err != nil {
			return nil, err
		}
		if had {
			fmt.Fprintf(o.out, "Forgot the root trusted for %s.\n", host)
		}
	}
	trust, err := loadTrust(o.dir, server)
	if err != nil {
		return nil, err
	}
	hc := newHTTPClient(trust)
	err = probe(ctx, hc, server)
	var u *untrusted
	switch {
	case err == nil:
		want := normFingerprint(o.trust.caSHA256)
		switch {
		case want == "":
		case trust.root != nil && fingerprint(trust.root) != want:
			// The root kept for the server verified it: a script asking for
			// another mustn't go on trusting this one (T022's review).
			return nil, fmt.Errorf("the root trusted for %s is SHA-256 %s, not the %s given with --ca-sha256; nothing changed (--reset-trust forgets the one kept)",
				trust.host, fingerprint(trust.root), want)
		case trust.root == nil:
			fmt.Fprintf(o.out, "(%s's certificate verifies with this machine's roots; --ca-sha256 wasn't needed.)\n", trust.host)
		}
		return trust, nil
	case !errors.As(err, &u):
		return nil, fmt.Errorf("reach %s: %w", server, err)
	case u.kept != nil || u.server == "":
		return nil, u
	case u.presented == nil:
		return nil, fmt.Errorf("%w. Install the CA that signed it in this machine's trust store, or use the address the platform's certificate names", u)
	case net.ParseIP(trust.host) != nil:
		// A kept root verifies a server by its name (Go sends no name for an
		// address), so trusting one here couldn't work (T022's review).
		return nil, fmt.Errorf("%w. A root kept by its SHA-256 verifies names only: sign in at the platform's domain, or install the CA in this machine's trust store", u)
	}
	root := u.presented
	fp := fingerprint(root)
	switch {
	case o.trust.caSHA256 != "" && normFingerprint(o.trust.caSHA256) != fp:
		return nil, fmt.Errorf("%s's root is SHA-256 %s, not the %s given with --ca-sha256; nothing was trusted", trust.host, fp, normFingerprint(o.trust.caSHA256))
	case o.trust.caSHA256 != "":
	case o.yes:
		return nil, fmt.Errorf("%s's root, SHA-256 %s, isn't trusted yet: --yes doesn't trust a root; add --ca-sha256 %s once you've compared it", trust.host, fp, fp)
	default:
		fmt.Fprintf(o.out, "%s's certificate is signed by a root this machine doesn't trust:\n\n  %s\n  SHA-256 %s\n\n"+
			"Compare that SHA-256 with the one the console shows (Settings, Domain and certificates), or with\n"+
			"serendip https ca --server http://127.0.0.1:8088 run on the platform's node.\n"+
			"Trust this root for %s and the names under it? [y/N]: ", trust.host, clean(root.Subject.String()), fp, trust.host)
		line, _ := readLine(o.in)
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			return nil, fmt.Errorf("not trusted: %s's root, SHA-256 %s (add --ca-sha256 %s to trust it without asking)", trust.host, fp, fp)
		}
	}
	if _, err := lockedRoots(ctx, o.dir, func() (bool, error) { return true, keepRoot(o.dir, trust.host, root) }); err != nil {
		return nil, fmt.Errorf("keep the root: %w", err)
	}
	trust.root = root
	// The kept root must now verify the server, or nothing is gained.
	if err := probe(ctx, newHTTPClient(trust), server); err != nil {
		//nolint:errcheck // already failing; the probe's error says why
		lockedRoots(ctx, o.dir, func() (bool, error) { return forgetRoot(o.dir, trust.host) })
		return nil, fmt.Errorf("the root was trusted, but %s still couldn't be verified: %w", server, err)
	}
	fmt.Fprintf(o.out, "Trusted the root SHA-256 %s for %s.\n", fp, trust.host)
	return trust, nil
}

// lockedRoots runs a change to the kept roots under the CLI's lock, so two
// logins at once can't lose one's root.
func lockedRoots(ctx context.Context, dir string, change func() (bool, error)) (bool, error) {
	unlock, err := lockCredentials(ctx, dir)
	if err != nil {
		return false, err
	}
	defer unlock()
	return change()
}

// probe asks server for /healthz, which needs no sign-in, so the
// handshake's verification is tried before anything is sent that matters.
func probe(ctx context.Context, hc *http.Client, server string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(server, "/")+"/healthz", nil)
	if err != nil {
		return err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}
