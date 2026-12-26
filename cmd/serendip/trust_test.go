package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/mcp"
)

// testCA is a CA of the test's own, as the platform's internal CA would be.
type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

func newTestCA(t *testing.T, name string) *testCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return &testCA{cert: c, key: key}
}

func (ca *testCA) pem() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.cert.Raw})
}

// issue signs a server certificate for names; the chain served is the leaf
// alone, as the platform's console serves it.
func (ca *testCA) issue(t *testing.T, names ...string) (tls.Certificate, []byte, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: names[0]},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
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
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	return pair, certPEM, keyPEM
}

// tlsHost is the TLS world's name; *.localhost resolves to loopback in the
// CLI (newHTTPClient).
const tlsHost = "serendip.localhost"

// serveTLS serves h over TLS with pair, at 127.0.0.1.
func serveTLS(t *testing.T, h http.Handler, pair tls.Certificate) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(h)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{pair}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

func portOf(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	return port
}

// newTLSWorld is newWorld served as https://serendip.localhost:<port>, with
// sign-in at https://identity.serendip.localhost:<port>, both with a
// certificate from ca for the name and the names under it, and ca at GET
// /v1/platform/https/ca, as an install with Serendip's own CA serves them.
func newTLSWorld(t *testing.T, ca *testCA) *world {
	t.Helper()
	w := newWorldWith(t, nil, api.WithHTTPS(api.HTTPSOptions{CA: func(context.Context) ([]byte, error) { return ca.pem(), nil }}))
	pair, _, _ := ca.issue(t, tlsHost, "*."+tlsHost)
	apiTLS := serveTLS(t, w.api.Config.Handler, pair)
	w.server = "https://" + tlsHost + ":" + portOf(t, apiTLS)
	issuer := &fakeIssuer{}
	issuer.srv = serveTLS(t, issuer.handler(), pair)
	issuer.base = "https://identity." + tlsHost + ":" + portOf(t, issuer.srv)
	w.issuer = issuer
	return w
}

// loginTLS runs serendip login against the world, answering stdin.
func (w *world) loginTLS(t *testing.T, stdin string, args ...string) result {
	t.Helper()
	listen := freePort(t)
	return w.cliWith(nil, strings.NewReader(stdin), loginOptions{listen: listen, openBrowser: browser(t, listen, "c1")}, append([]string{"login"}, args...)...)
}

func keptRoots(t *testing.T, dir string) map[string]trustedRoot {
	t.Helper()
	m, err := loadRoots(dir)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// The first login shows the root's SHA-256 and keeps the root after the
// yes; a later login, and every command, then verify with it alone.
func TestLogin_KeepsThePlatformsRootAfterTheYes(t *testing.T) {
	ca := newTestCA(t, "Serendip internal CA")
	w := newTLSWorld(t, ca)
	fp := fingerprint(ca.cert)

	// Saying no keeps nothing and signs nobody in.
	if r := w.loginTLS(t, "n\n"); r.code != exitError || !strings.Contains(r.stderr, "not trusted") || !strings.Contains(r.stderr, fp) {
		t.Fatalf("no: %d %s", r.code, r.stderr)
	}
	if m := keptRoots(t, w.dir); len(m) != 0 {
		t.Fatalf("kept after a no: %v", m)
	}
	if c, _ := loadCredentials(w.dir); c != nil {
		t.Fatal("signed in after a no")
	}

	// The yes (the root, then the identity provider).
	r := w.loginTLS(t, "y\ny\n")
	if r.code != exitOK {
		t.Fatalf("login: %d %s", r.code, r.stderr)
	}
	for _, want := range []string{"SHA-256 " + fp, "Serendip internal CA", "Trust this root for " + tlsHost, "Trusted the root"} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("login's prompt lacks %q:\n%s", want, r.stderr)
		}
	}
	kept := keptRoots(t, w.dir)[tlsHost]
	if kept.SHA256 != fp || !strings.Contains(kept.Certificate, "BEGIN CERTIFICATE") {
		t.Fatalf("kept = %+v", kept)
	}
	if st, err := os.Stat(rootsPath(w.dir)); err != nil || (st.Mode().Perm()&0o077 != 0 && !isWindows()) {
		t.Errorf("trusted-roots.json: %v %v", st, err)
	}
	if c, _ := loadCredentials(w.dir); c == nil || c.Issuer != w.issuer.url() || c.TokenURL != w.issuer.url()+"/oauth2/token" {
		t.Fatalf("sign-in = %+v", c)
	}

	// A command verifies with the kept root.
	if r := w.cli(nil, "", "applications", "get", w.appID); r.code != exitOK || !strings.Contains(r.stdout, "shop") {
		t.Errorf("a command over TLS: %d %s %s", r.code, r.stdout, r.stderr)
	}
	// So does sign-in under it: a renewal at identity.<host>.
	if tok, err := freshTokenWithExpiry(t, w); err != nil || tok != "at-2" {
		t.Errorf("renewal at the issuer under the host: %q %v", tok, err)
	}
	// A second login asks nothing.
	if r := w.loginTLS(t, ""); r.code != exitOK || strings.Contains(r.stderr, "Trust this root") {
		t.Errorf("second login: %d %s", r.code, r.stderr)
	}
	// And MCP uses the same trust.
	if r, got := w.session(t, nil, nil, call(1, "applications_get", fmt.Sprintf(`{"id":%q}`, w.appID))); r.code != exitOK {
		t.Errorf("serendip mcp over TLS: %d %s", r.code, r.stderr)
	} else if text, isErr := toolText(t, got[1]); isErr || !strings.Contains(text, "shop") {
		t.Errorf("serendip mcp over TLS: %v %s", isErr, text)
	}
}

func isWindows() bool { return filepath.Separator == '\\' }

// freshTokenWithExpiry makes the stored sign-in due for renewal and renews
// it with the CLI's client for the world.
func freshTokenWithExpiry(t *testing.T, w *world) (string, error) {
	t.Helper()
	c, err := loadCredentials(w.dir)
	if err != nil || c == nil {
		t.Fatalf("no sign-in: %v", err)
	}
	c.Expiry = time.Now()
	if err := saveCredentials(w.dir, c); err != nil {
		t.Fatal(err)
	}
	trust, err := loadTrust(w.dir, w.serverURL())
	if err != nil {
		t.Fatal(err)
	}
	return freshToken(context.Background(), newHTTPClient(trust), w.dir, w.serverURL())
}

// A different root on the same address later is refused by every command
// and by login, naming both SHA-256s and --reset-trust; --reset-trust then
// asks again.
func TestLogin_ADifferentRootLaterIsRefusedNamingBoth(t *testing.T) {
	before, now := newTestCA(t, "Serendip internal CA"), newTestCA(t, "Another CA")
	w := newTLSWorld(t, now)
	if err := keepRoot(w.dir, tlsHost, before.cert); err != nil {
		t.Fatal(err)
	}
	w.signIn(t)
	for _, r := range []result{
		w.cli(nil, "", "applications", "get", w.appID),
		w.cli(ops, "", "applications", "get", w.appID),
		w.loginTLS(t, "y\ny\n"),
		w.loginTLS(t, "", "--yes", "--ca-sha256", fingerprint(now.cert)),
	} {
		if r.code == exitOK {
			t.Fatalf("a different root was accepted: %s", r.stdout)
		}
		for _, want := range []string{"another root", fingerprint(now.cert), fingerprint(before.cert), "serendip login --reset-trust"} {
			if !strings.Contains(r.stderr, want) {
				t.Errorf("refusal lacks %q: %s", want, r.stderr)
			}
		}
	}
	if kept := keptRoots(t, w.dir)[tlsHost]; kept.SHA256 != fingerprint(before.cert) {
		t.Fatalf("the kept root changed: %+v", kept)
	}
	// MCP refuses at start, naming them too.
	if r := w.cli(nil, "", "mcp"); r.code == exitOK || !strings.Contains(r.stderr, fingerprint(now.cert)) {
		t.Errorf("serendip mcp: %d %s", r.code, r.stderr)
	}

	r := w.loginTLS(t, "y\ny\n", "--reset-trust")
	if r.code != exitOK || !strings.Contains(r.stderr, "Forgot the root trusted for "+tlsHost) || !strings.Contains(r.stderr, fingerprint(now.cert)) {
		t.Fatalf("--reset-trust: %d %s", r.code, r.stderr)
	}
	if kept := keptRoots(t, w.dir)[tlsHost]; kept.SHA256 != fingerprint(now.cert) {
		t.Errorf("after --reset-trust, kept = %+v", kept)
	}
}

// --ca-sha256 trusts the root without asking when it's the root's, and
// refuses any other; --yes alone never trusts a root.
func TestLogin_CASHA256ForScripts(t *testing.T) {
	ca := newTestCA(t, "Serendip internal CA")
	w := newTLSWorld(t, ca)
	fp := fingerprint(ca.cert)
	other := fingerprint(newTestCA(t, "x").cert)

	if r := w.loginTLS(t, "", "--yes"); r.code != exitError || !strings.Contains(r.stderr, "--yes doesn't trust a root") || !strings.Contains(r.stderr, "--ca-sha256 "+fp) {
		t.Errorf("--yes alone: %d %s", r.code, r.stderr)
	}
	if r := w.loginTLS(t, "", "--yes", "--ca-sha256", other); r.code != exitError || !strings.Contains(r.stderr, fp) || !strings.Contains(r.stderr, other) {
		t.Errorf("another SHA-256: %d %s", r.code, r.stderr)
	}
	for _, bad := range []string{"zz", fp[:62], fp + "00"} {
		if r := w.loginTLS(t, "", "--ca-sha256", bad); r.code != exitUsage {
			t.Errorf("--ca-sha256 %q: %d %s", bad, r.code, r.stderr)
		}
	}
	if m := keptRoots(t, w.dir); len(m) != 0 {
		t.Fatalf("kept after refusals: %v", m)
	}
	// As browsers print it: upper case, with colons.
	var pairs []string
	for i := 0; i < len(fp); i += 2 {
		pairs = append(pairs, strings.ToUpper(fp[i:i+2]))
	}
	r := w.loginTLS(t, "", "--yes", "--ca-sha256="+strings.Join(pairs, ":"))
	if r.code != exitOK || strings.Contains(r.stderr, "[y/N]") {
		t.Fatalf("--ca-sha256: %d %s", r.code, r.stderr)
	}
	if kept := keptRoots(t, w.dir)[tlsHost]; kept.SHA256 != fp {
		t.Errorf("kept = %+v", kept)
	}
	// With a root kept, another SHA-256 is refused, naming both, and the
	// kept one stays; the same one again is fine (T022's review).
	if r := w.loginTLS(t, "", "--yes", "--ca-sha256", other); r.code != exitError || !strings.Contains(r.stderr, fp) ||
		!strings.Contains(r.stderr, other) || !strings.Contains(r.stderr, "--reset-trust") {
		t.Errorf("another SHA-256 with a root kept: %d %s", r.code, r.stderr)
	}
	if kept := keptRoots(t, w.dir)[tlsHost]; kept.SHA256 != fp {
		t.Errorf("kept after the refusal = %+v", kept)
	}
	if r := w.loginTLS(t, "", "--yes", "--ca-sha256", fp); r.code != exitOK || strings.Contains(r.stdout+r.stderr, "wasn't needed") {
		t.Errorf("the kept SHA-256 again: %d %s %s", r.code, r.stdout, r.stderr)
	}
	// Both flags are for an https server.
	pw := newWorld(t)
	for _, args := range [][]string{{"--reset-trust"}, {"--ca-sha256", fp}} {
		if r := pw.cli(nil, "", append([]string{"login", "--yes"}, args...)...); r.code != exitError || !strings.Contains(r.stderr, "for an https server") {
			t.Errorf("%v against http: %d %s", args, r.code, r.stderr)
		}
	}
}

// A server addressed by an IP address isn't offered trust by fingerprint:
// a kept root verifies names only (Go sends no name for an address), so it
// would be kept and then never verify (T022's review).
func TestLogin_NoTrustOfferedForAnAddress(t *testing.T) {
	ca := newTestCA(t, "Serendip internal CA")
	w := newWorldWith(t, nil, api.WithHTTPS(api.HTTPSOptions{CA: func(context.Context) ([]byte, error) { return ca.pem(), nil }}))
	pair, _, _ := ca.issue(t, "127.0.0.1")
	srv := serveTLS(t, w.api.Config.Handler, pair)
	w.server = "https://127.0.0.1:" + portOf(t, srv)
	r := w.loginTLS(t, "y\n", "--yes")
	if r.code != exitError || !strings.Contains(r.stderr, "verifies names only") || strings.Contains(r.stdout+r.stderr, "[y/N]") {
		t.Errorf("an address: %d %s %s", r.code, r.stdout, r.stderr)
	}
	if m := keptRoots(t, w.dir); len(m) != 0 {
		t.Errorf("kept %v", m)
	}
}

// No flag turns verification off: --insecure is about plain http only, the
// usual skip-verify flags don't exist, and no code in the CLI sets
// InsecureSkipVerify.
func TestNoFlagSkipsVerification(t *testing.T) {
	ca := newTestCA(t, "Serendip internal CA")
	w := newTLSWorld(t, ca)
	if r := w.cli(ops, "", "--insecure", "applications", "get", w.appID); r.code != exitError || !strings.Contains(r.stderr, "isn't trusted") && !strings.Contains(r.stderr, "doesn't trust") {
		t.Errorf("--insecure over TLS: %d %s", r.code, r.stderr)
	}
	if r := w.loginTLS(t, "", "--insecure"); r.code != exitError || !strings.Contains(r.stderr, "not trusted") {
		t.Errorf("login --insecure without an answer: %d %s", r.code, r.stderr)
	}
	for _, flag := range []string{"-k", "--insecure-skip-tls-verify", "--skip-tls-verify", "--no-verify", "--tls-skip-verify"} {
		if r := w.loginTLS(t, "", flag); r.code != exitUsage {
			t.Errorf("login %s: %d %s", flag, r.code, r.stderr)
		}
	}
	if m := keptRoots(t, w.dir); len(m) != 0 {
		t.Fatalf("kept: %v", m)
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "InsecureSkipVerify") {
			t.Errorf("%s sets InsecureSkipVerify", f)
		}
	}
}

// The kept root verifies only the server's host and the names under it.
func TestTrust_RootHoldsOnlyForTheServersNames(t *testing.T) {
	ca := newTestCA(t, "Serendip internal CA")
	pair, _, _ := ca.issue(t, "other.localhost", tlsHost, "identity."+tlsHost, "evil"+tlsHost)
	srv := serveTLS(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }), pair)
	port := portOf(t, srv)
	trust := &serverTrust{origin: "https://" + tlsHost + ":" + port, host: tlsHost, root: ca.cert}
	hc := newHTTPClient(trust)
	for name, ok := range map[string]bool{tlsHost: true, "identity." + tlsHost: true, "other.localhost": false, "evil" + tlsHost: false} {
		resp, err := hc.Get("https://" + name + ":" + port + "/")
		if err == nil {
			resp.Body.Close()
		}
		if (err == nil) != ok {
			t.Errorf("%s: err = %v, want verified %v", name, err, ok)
		}
	}
	// Without the kept root, nothing verifies.
	if resp, err := newHTTPClient(nil).Get("https://" + tlsHost + ":" + port + "/"); err == nil {
		resp.Body.Close()
		t.Error("verified without the root")
	}
}

// A damaged kept root is refused, not used or skipped; --reset-trust
// clears it.
func TestTrust_DamagedRootIsRefused(t *testing.T) {
	ca := newTestCA(t, "Serendip internal CA")
	w := newTLSWorld(t, ca)
	if err := keepRoot(w.dir, tlsHost, ca.cert); err != nil {
		t.Fatal(err)
	}
	m := keptRoots(t, w.dir)
	kept := m[tlsHost]
	kept.SHA256 = fingerprint(newTestCA(t, "x").cert)
	m[tlsHost] = kept
	if err := saveRoots(w.dir, m); err != nil {
		t.Fatal(err)
	}
	if r := w.cli(ops, "", "applications", "get", w.appID); r.code != exitError || !strings.Contains(r.stderr, "damaged") {
		t.Errorf("damaged root: %d %s", r.code, r.stderr)
	}
	if err := os.WriteFile(rootsPath(w.dir), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := w.cli(ops, "", "applications", "get", w.appID); r.code != exitError || !strings.Contains(r.stderr, "damaged") {
		t.Errorf("damaged file: %d %s", r.code, r.stderr)
	}
	if r := w.loginTLS(t, "y\ny\n", "--reset-trust"); r.code != exitOK {
		t.Errorf("--reset-trust over a damaged file: %d %s", r.code, r.stderr)
	}
}

// serendip https ca prints the CA and its SHA-256, worked out here, or
// writes it to a file.
func TestHTTPSCA(t *testing.T) {
	ca := newTestCA(t, "Serendip internal CA")
	w := newWorldWith(t, nil, api.WithHTTPS(api.HTTPSOptions{CA: func(context.Context) ([]byte, error) { return ca.pem(), nil }}))
	fp := fingerprint(ca.cert)
	r := w.cli(nil, "", "https", "ca")
	if r.code != exitOK || !strings.Contains(r.stdout, "SHA-256 "+fp) || !strings.Contains(r.stdout, string(ca.pem())) {
		t.Errorf("https ca: %d %s %s", r.code, r.stdout, r.stderr)
	}
	out := filepath.Join(t.TempDir(), "ca.pem")
	if r := w.cli(nil, "", "https", "ca", "--out", out); r.code != exitOK || !strings.Contains(r.stdout, fp) {
		t.Errorf("--out: %d %s %s", r.code, r.stdout, r.stderr)
	}
	if b, err := os.ReadFile(out); err != nil || string(b) != string(ca.pem()) {
		t.Errorf("written: %q %v", b, err)
	}
	r = w.cli(nil, "", "--json", "https", "ca")
	var a caAnswer
	if r.code != exitOK || json.Unmarshal([]byte(r.stdout), &a) != nil || a.SHA256 != fp {
		t.Errorf("--json: %d %s", r.code, r.stdout)
	}
	if r := w.cli(nil, "", "https", "ca", "--out"); r.code != exitUsage {
		t.Errorf("--out without a file: %d", r.code)
	}
	if r := w.cli(nil, "", "https", "ca", "--everything"); r.code != exitUsage {
		t.Errorf("unknown flag: %d", r.code)
	}
	// Without the CA, the API's reason.
	nw := newWorld(t)
	if r := nw.cli(nil, "", "https", "ca"); r.code != exitError || !strings.Contains(r.stderr, "isn't available yet") {
		t.Errorf("no CA: %d %s", r.code, r.stderr)
	}
}

// serendip mcp's certificate_import takes two paths on this machine, never
// key material: the files are read here and sent only as a certificate
// and its matching key, and nothing from them comes back to the model.
// serendipd's /mcp has no import at all.
func TestMCP_CertificateImportTakesPathsNeverTheKey(t *testing.T) {
	w := newWorld(t)
	w.signIn(t)
	ca := newTestCA(t, "Some CA")
	_, certPEM, keyPEM := ca.issue(t, "lab.example", "*.lab.example")
	_, _, otherKey := ca.issue(t, "x.example")
	dir := t.TempDir()
	write := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	certFile, keyFile, otherKeyFile := write("cert.pem", certPEM), write("key.pem", keyPEM), write("other.pem", otherKey)
	notes := write("notes.txt", []byte("password=hunter2\n"))
	args := func(c, k string) string {
		b, _ := json.Marshal(map[string]any{"certificateFile": c, "keyFile": k, "generation": 3})
		return string(b)
	}
	r, got := w.session(t, nil, nil,
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{`+meta+`}}`,
		call(2, "certificate_import", args(certFile, keyFile)),
		call(3, "certificate_import", args(certFile, otherKeyFile)),
		call(4, "certificate_import", args(certFile, notes)),
		call(5, "certificate_import", args(certFile, filepath.Join(dir, "missing.pem"))),
		call(6, "certificate_import", fmt.Sprintf(`{"certificateFile":%q,"keyFile":%q,"key":%q}`, certFile, keyFile, keyPEM)),
		call(7, "certificate_import", fmt.Sprintf(`{"certificate":%q,"key":%q}`, certPEM, keyPEM)),
	)
	if r.code != exitOK || len(got) != 7 {
		t.Fatalf("serendip mcp: %d %v %s", r.code, got, r.stderr)
	}
	var schema map[string]any
	for _, tl := range got[1]["result"].(map[string]any)["tools"].([]any) {
		if m := tl.(map[string]any); m["name"] == "certificate_import" {
			schema = m["inputSchema"].(map[string]any)["properties"].(map[string]any)
		}
	}
	if len(schema) != 3 || schema["certificateFile"] == nil || schema["keyFile"] == nil || schema["generation"] == nil {
		t.Errorf("certificate_import's arguments = %v, want the two paths and generation", schema)
	}

	// The files, read here, are what reached the API.
	var sent map[string]any
	if err := json.Unmarshal(w.body("PUT /v1/platform/certificates/imported"), &sent); err != nil {
		t.Fatalf("the import wasn't sent: %v", err)
	}
	if sent["certificate"] != string(certPEM) || sent["key"] != string(keyPEM) || sent["generation"] != float64(3) || len(sent) != 3 {
		t.Errorf("sent = %v", sent)
	}
	for id, want := range map[int]string{3: "doesn't match", 4: "isn't PEM", 5: "the key file", 6: `unknown parameter "key"`, 7: `unknown parameter`} {
		text, isErr := toolText(t, got[id])
		if !isErr || !strings.Contains(text, want) {
			t.Errorf("call %d: %v %q, want an error with %q", id, isErr, text, want)
		}
	}
	for id := 2; id <= 7; id++ {
		text, _ := toolText(t, got[id])
		if strings.Contains(text, "PRIVATE KEY") || strings.Contains(text, "BEGIN") || strings.Contains(text, "hunter2") {
			t.Errorf("call %d's answer carries a file's contents: %q", id, text)
		}
	}
	puts := 0
	for _, s := range w.sent() {
		if strings.HasPrefix(s, "PUT /v1/platform/certificates/imported") {
			puts++
		}
	}
	if puts != 1 {
		t.Errorf("%d imports sent, want only the matching pair's", puts)
	}
	for _, op := range mcp.Tools(mcp.Options{}) {
		if op.Name == "certificate_import" {
			t.Error("serendipd's /mcp offers certificate_import")
		}
	}
}

// A name under the server (its sign-in) whose certificate comes from
// another root is refused too, naming the root kept for the server; the
// server's CA route is then asked over the usual verification.
func TestTrust_ANameUnderTheServerFromAnotherRootIsRefused(t *testing.T) {
	ca, other := newTestCA(t, "Serendip internal CA"), newTestCA(t, "Another CA")
	w := newTLSWorld(t, ca)
	pair, _, _ := other.issue(t, "identity."+tlsHost)
	issuer := &fakeIssuer{}
	issuer.srv = serveTLS(t, issuer.handler(), pair)
	issuer.base = "https://identity." + tlsHost + ":" + portOf(t, issuer.srv)
	w.issuer = issuer
	if err := keepRoot(w.dir, tlsHost, ca.cert); err != nil {
		t.Fatal(err)
	}
	w.signIn(t)
	before := len(w.sent())
	_, err := freshTokenWithExpiry(t, w)
	if err == nil || !strings.Contains(err.Error(), "isn't from the root this CLI trusts") || !strings.Contains(err.Error(), fingerprint(ca.cert)) {
		t.Fatalf("renewal at a sign-in from another root: %v", err)
	}
	// The server was asked for its CA (over TLS, verified by the kept root).
	if got := w.sent()[before:]; len(got) != 1 || !strings.HasPrefix(got[0], "GET /v1/platform/https/ca") {
		t.Errorf("requests to the server = %v", got)
	}
}

// Only what makes the pair leaves the machine: the certificate file's
// certificates and the key file's one private key, encoded anew, whatever
// else the files hold; and only from an absolute path to a regular file.
func TestImportFromFiles_SendsOnlyThePair(t *testing.T) {
	ca := newTestCA(t, "Some CA")
	_, certPEM, keyPEM := ca.issue(t, "lab.example")
	_, _, otherKey := ca.issue(t, "x.example")
	dir := t.TempDir()
	write := func(name string, parts ...[]byte) string {
		p := filepath.Join(dir, name)
		var b []byte
		for _, part := range parts {
			b = append(b, part...)
		}
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	junk := []byte("token=s3cret\n")
	withHeaders := []byte(strings.Replace(string(certPEM), "-----BEGIN CERTIFICATE-----\n", "-----BEGIN CERTIFICATE-----\nNote: s3cret\n\n", 1))
	combined := write("combined.pem", junk, certPEM, ca.pem(), keyPEM, otherKey, junk)
	sendsOnlyThePair := map[string][2]string{
		"junk around the blocks": {write("c1.pem", junk, certPEM, junk), write("k1.pem", junk, keyPEM, junk)},
		"a key in the cert file": {write("c2.pem", certPEM, otherKey), write("k2.pem", keyPEM)},
		"a combined file twice":  {combined, combined},
		"a block's headers":      {write("c3.pem", withHeaders), write("k3.pem", keyPEM)},
	}
	for name, files := range sendsOnlyThePair {
		r, refused := importFromFiles([]byte(fmt.Sprintf(`{"certificateFile":%q,"keyFile":%q}`, files[0], files[1])))
		if refused != nil {
			t.Errorf("%s: refused: %s", name, refused.Body)
			continue
		}
		var sent map[string]string
		if err := json.Unmarshal(r.Body, &sent); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(r.Body), "s3cret") || strings.Contains(sent["certificate"], "PRIVATE KEY") ||
			strings.Count(sent["key"], "BEGIN") != 1 || sent["key"] != string(keyPEM) || !strings.HasPrefix(sent["certificate"], string(certPEM)) {
			t.Errorf("%s: sent %s", name, r.Body)
		}
	}
	big := write("big.pem", certPEM, []byte(strings.Repeat("#", maxPEMFile)))
	for name, c := range map[string]struct{ cert, key, want string }{
		"a relative path": {"cert.pem", filepath.Join(dir, "k1.pem"), "absolute path"},
		"a directory":     {dir, filepath.Join(dir, "k1.pem"), "isn't a regular file"},
		"too large":       {big, filepath.Join(dir, "k1.pem"), "larger than"},
		"missing":         {filepath.Join(dir, "none.pem"), filepath.Join(dir, "k1.pem"), "doesn't exist"},
		"no certificate":  {write("only-key.pem", keyPEM), filepath.Join(dir, "k1.pem"), "has no certificate"},
	} {
		_, refused := importFromFiles([]byte(fmt.Sprintf(`{"certificateFile":%q,"keyFile":%q}`, c.cert, c.key)))
		if refused == nil || !strings.Contains(string(refused.Body), c.want) || strings.Contains(string(refused.Body), "BEGIN") {
			t.Errorf("%s: %v", name, refused)
		}
	}
}

// The CA route's answer is checked here: a SHA-256 that isn't its
// certificate's, an answer that isn't a certificate, and a refusal's
// reason.
func TestFetchCA_ChecksTheAnswer(t *testing.T) {
	ca := newTestCA(t, "Serendip internal CA")
	answers := map[string]func(http.ResponseWriter){
		"/mismatch": func(w http.ResponseWriter) {
			json.NewEncoder(w).Encode(caAnswer{Certificate: string(ca.pem()), SHA256: fingerprint(newTestCA(t, "x").cert)})
		},
		"/notpem": func(w http.ResponseWriter) { json.NewEncoder(w).Encode(caAnswer{Certificate: "hello"}) },
		"/refused": func(w http.ResponseWriter) {
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte(`{"detail":"the internal CA isn't available yet"}`))
		},
		"/good": func(w http.ResponseWriter) {
			json.NewEncoder(w).Encode(caAnswer{Certificate: string(ca.pem()), SHA256: strings.ToUpper(fingerprint(ca.cert))})
		},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answers[strings.TrimSuffix(r.URL.Path, "/v1/platform/https/ca")](w)
	}))
	defer srv.Close()
	for origin, want := range map[string]string{"/mismatch": "isn't its certificate's", "/notpem": "isn't a PEM certificate", "/refused": "isn't available yet"} {
		if _, err := fetchCA(context.Background(), srv.Client(), srv.URL+origin); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", origin, err)
		}
	}
	if c, err := fetchCA(context.Background(), srv.Client(), srv.URL+"/good"); err != nil || !c.Equal(ca.cert) {
		t.Errorf("good: %v", err)
	}
}

// A root the chain carries is taken only when it's a self-signed CA that
// verifies the chain; anything else falls back to the server's CA route.
func TestPresentedRoot_TakesOnlyACAThatVerifies(t *testing.T) {
	ca := newTestCA(t, "Serendip internal CA")
	pair, _, _ := ca.issue(t, tlsHost)
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	// Not a CA, though self-signed with the CA's name and key.
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: ca.cert.Subject, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &ca.key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	notCA, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	// The server's CA route can't be reached here.
	trust := &serverTrust{origin: "https://" + tlsHost + ":1", host: tlsHost}
	base := newHTTPClient(nil).Transport.(*trustingTransport).base
	find := func(host string, chain ...*x509.Certificate) *x509.Certificate {
		return presentedRoot(context.Background(), base, trust, host, chain)
	}
	if got := find(tlsHost, leaf, ca.cert); got == nil || !got.Equal(ca.cert) {
		t.Errorf("the chain's root: %v", got)
	}
	for name, got := range map[string]*x509.Certificate{
		"not a CA":              find(tlsHost, leaf, notCA),
		"a CA that didn't sign": find(tlsHost, leaf, newTestCA(t, "Other").cert),
		"the leaf alone":        find(tlsHost, leaf),
		"for another name":      find("other.localhost", leaf, ca.cert),
	} {
		if got != nil {
			t.Errorf("%s: took %v", name, got.Subject)
		}
	}
}

// A failure repeated by every call asks the server for its CA once.
func TestTrust_RepeatedFailureAsksTheServerOnce(t *testing.T) {
	before, now := newTestCA(t, "Serendip internal CA"), newTestCA(t, "Another CA")
	w := newTLSWorld(t, now)
	if err := keepRoot(w.dir, tlsHost, before.cert); err != nil {
		t.Fatal(err)
	}
	trust, err := loadTrust(w.dir, w.serverURL())
	if err != nil {
		t.Fatal(err)
	}
	hc := newHTTPClient(trust)
	for i := 0; i < 3; i++ {
		resp, err := hc.Get(w.serverURL() + "/healthz")
		if err == nil {
			resp.Body.Close()
			t.Fatal("a different root was accepted")
		}
		if !strings.Contains(err.Error(), fingerprint(now.cert)) {
			t.Errorf("call %d: %v", i, err)
		}
	}
	asked := 0
	for _, s := range w.sent() {
		if strings.HasPrefix(s, "GET /v1/platform/https/ca") {
			asked++
		}
	}
	if asked != 1 {
		t.Errorf("the CA route was asked %d times, want once", asked)
	}
}
