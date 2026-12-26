package api_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"maps"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/httpscheck"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

const (
	httpsPath    = "/v1/platform/https"
	httpsCheck   = "/v1/platform/https/check"
	certsPath    = "/v1/platform/certificates"
	importedPath = "/v1/platform/certificates/imported"
	dnsToken     = "cf-token-NEVER-IN-AUDIT"
)

// material034 keeps what the HTTPS settings write to the cluster.
type material034 struct {
	mu      sync.Mutex
	creds   map[string]map[string][]byte
	pairs   map[string][2][]byte
	removed []string
}

func (m *material034) PutKeyPair(_ context.Context, name string, cert, key []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pairs[name] = [2][]byte{cert, key}
	return nil
}

func (m *material034) PutDNSCredentials(_ context.Context, name string, v map[string][]byte, keepOthers bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if stored, ok := m.creds[name]; ok && keepOthers {
		merged := maps.Clone(stored)
		maps.Copy(merged, v)
		v = merged
	}
	m.creds[name] = v
	return nil
}

func (m *material034) RemoveSecret(_ context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.removed = append(m.removed, name)
	return nil
}

func (m *material034) HasMaterial(_ context.Context, name string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, cred := m.creds[name]
	_, pair := m.pairs[name]
	return cred || pair, nil
}

// dns034 offers Cloudflare and checks a token against dnsToken.
type dns034 struct{}

func (dns034) DNSProviders() []reconcile.DNSProviderInfo {
	return []reconcile.DNSProviderInfo{{Name: "cloudflare", Title: "Cloudflare", Tested: true,
		Fields: []reconcile.DNSField{{Name: "apiToken", Secret: true, Required: true}}}}
}

func (dns034) CheckDNSCredentials(_ context.Context, _ resource.ACMEDNS, creds map[string][]byte, _ string) error {
	if creds != nil && string(creds["apiToken"]) != dnsToken {
		return errors.New("the provider refused the token")
	}
	return nil
}

// resolver034 answers from its tables; a name it doesn't know doesn't
// resolve.
type resolver034 struct {
	addrs map[string][]netip.Addr
	caa   map[string][]httpscheck.CAA
	// hold, when set, keeps lookups of names under slow.example.com
	// until it's closed.
	hold chan struct{}
	held *atomic.Int32
}

func (r resolver034) LookupNetIP(ctx context.Context, _, host string) ([]netip.Addr, error) {
	if r.hold != nil && strings.HasSuffix(host, "slow.example.com") {
		r.held.Add(1)
		select {
		case <-r.hold:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if a, ok := r.addrs[host]; ok {
		return a, nil
	}
	for name, a := range r.addrs {
		if strings.HasPrefix(name, "*.") && strings.HasSuffix(host, name[1:]) {
			return a, nil
		}
	}
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

func (r resolver034) LookupCAA(_ context.Context, name string) ([]httpscheck.CAA, error) {
	return r.caa[name], nil
}

type https034 struct {
	*authzWorld
	material *material034
	resolver *resolver034
	acme     *httptest.Server
	caReads  *atomic.Int32
	// caCtx is what the last CA read's context said as it began.
	caCtx atomic.Value // caRead
	// release lets held lookups go, once.
	release func()
	// local, when set, are this machine's addresses; ranges the cluster's.
	local  []netip.Addr
	ranges []netip.Prefix
}

var node034 = netip.MustParseAddr("192.168.1.22")

func newHTTPSWorld(t *testing.T) *https034 {
	t.Helper()
	withAgentTokens(t)
	acme := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"newNonce":"https://acme.test/nonce","newAccount":"https://acme.test/acct","newOrder":"https://acme.test/order","meta":{"caaIdentities":["letsencrypt.org"]}}`))
	}))
	t.Cleanup(acme.Close)
	client := httpscheck.NewHTTPClient(acme.Client().Transport.(*http.Transport), httpscheck.AllowLoopback())
	h := &https034{material: &material034{creds: map[string]map[string][]byte{}, pairs: map[string][2][]byte{}},
		resolver: &resolver034{addrs: map[string][]netip.Addr{}, caa: map[string][]httpscheck.CAA{}, hold: make(chan struct{}), held: &atomic.Int32{}}, acme: acme, caReads: &atomic.Int32{}}
	h.release = sync.OnceFunc(func() { close(h.resolver.hold) })
	t.Cleanup(h.release)
	var settings *reconcile.HTTPSSettings
	h.authzWorld = newAuthzWorld(t, func(w *authzWorld) {
		w.grant("tok-owner", policy.OwnerRoleID, "/")
		w.grant("tok-admin", policy.OwnerRoleID, "/")
		w.grant("tok-contrib", policy.ContributorRoleID, "/")
		w.grant("tok-reader", policy.ReaderRoleID, "/")
		w.grant("tok-mixed", policy.ContributorRoleID, "projA") // not at "/"
		grantAgentRoot(t, w, "am-dev/agent-1", policy.OwnerRoleID, "sub-owner")
		settings = reconcile.NewHTTPSSettings(reconcile.HTTPSSettingsOptions{Store: sqlite.NewHTTPS(w.db), Material: h.material, DNS: dns034{}})
	}, api.WithHTTPSLate(func() api.HTTPSOptions {
		return api.HTTPSOptions{
			Settings:        settings,
			Checker:         httpscheck.Checker{Resolver: h.resolver, HTTP: client, DNS: dns034{}},
			AddressNameZone: "sslip.io",
			ACMEDirectories: []api.ACMEDirectoryOption{{Name: "Test CA", URL: acme.URL + "/dir"}},
			LocalAddresses: func() ([]netip.Addr, error) {
				if h.local != nil {
					return h.local, nil
				}
				return []netip.Addr{netip.MustParseAddr("127.0.0.1"), node034}, nil
			},
			ClusterRanges: func(context.Context) ([]netip.Prefix, error) { return h.ranges, nil },
			CA: func(ctx context.Context) ([]byte, error) {
				h.caReads.Add(1)
				d, ok := ctx.Deadline()
				h.caCtx.Store(caRead{err: ctx.Err(), deadline: d, hasDeadline: ok})
				c, _ := selfSigned034(t, 3650, "Serendip CA")
				return c, nil
			},
		}
	}))
	return h
}

func grantAgentRoot(t *testing.T, w *authzWorld, agentID, role, sponsor string) {
	t.Helper()
	s := sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](w.db, resource.KindRoleAssignment)
	if _, err := s.Create(context.Background(), resource.RoleAssignment{
		Metadata: resource.Metadata{Name: "agent-root"},
		Spec: resource.RoleAssignmentSpec{Principal: resource.PrincipalRef{Type: resource.PrincipalAgent, ID: agentID,
			Sponsor: &resource.PrincipalRef{Type: resource.PrincipalPerson, ID: sponsor}}, RoleDefinitionID: role, Scope: resource.RootScope},
	}); err != nil {
		t.Fatal(err)
	}
}

func (w *https034) acmeBody(domain string, creds map[string]any) map[string]any {
	dns := map[string]any{"provider": "cloudflare"}
	if creds != nil {
		dns["credentials"] = creds
	}
	return map[string]any{"domainSource": "ownDomain", "domain": domain, "certificateSource": "acme",
		"acme": map[string]any{"directory": w.acme.URL + "/dir", "email": "ops@example.com", "dns": dns}}
}

func (w *https034) view(token string) api.HTTPSView {
	w.t.Helper()
	got := w.do(token, http.MethodGet, httpsPath, nil)
	var v api.HTTPSView
	if got.Code != http.StatusOK || json.Unmarshal(got.Body.Bytes(), &v) != nil {
		w.t.Fatalf("GET %s: %d %s", httpsPath, got.Code, got.Body)
	}
	return v
}

// auditRows are the HTTPS audit rows' actor, resource and after, oldest
// first.
func (w *https034) auditRows() [][3]string {
	w.t.Helper()
	rows, err := w.db.Query(`SELECT actor, resource_id, COALESCE(after, '') || COALESCE(before, '') FROM audit_log WHERE kind = 'PlatformHTTPS' ORDER BY at, rowid`)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	var out [][3]string
	for rows.Next() {
		var r [3]string
		if err := rows.Scan(&r[0], &r[1], &r[2]); err != nil {
			w.t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func selfSigned034(t *testing.T, days int, names ...string) ([]byte, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: names[0]}, DNSNames: names,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Duration(days) * 24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	k, _ := x509.MarshalECPrivateKey(key)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: k})
}

// The CA's read has its own bound: a caller that hangs up doesn't cancel
// it (everyone else waits on it, and its failure would be kept), and it
// can't hang for ever (T022's review).
func TestSpec034_CAReadOutlivesTheCaller(t *testing.T) {
	w := newHTTPSWorld(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/platform/https/ca", nil).WithContext(ctx))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET ca with the caller gone = %d %s", rec.Code, rec.Body)
	}
	got, ok := w.caCtx.Load().(caRead)
	if !ok || got.err != nil {
		t.Fatalf("the read's context = %+v (read %v)", got, ok)
	}
	if !got.hasDeadline || time.Until(got.deadline) > 5*time.Second {
		t.Errorf("the read's deadline = %+v; want its own, within 5 s", got)
	}
}

type caRead struct {
	err         error
	deadline    time.Time
	hasDeadline bool
}

// Each role's allow and deny on every route (spec 034 plan decision 13).
func TestSpec034_Roles(t *testing.T) {
	people["tok-owner-ai"] = identity.Principal{Subject: "sub-owner", Name: "owner", Via: "serendip-mcp"}
	t.Cleanup(func() { delete(people, "tok-owner-ai") })
	w := newHTTPSWorld(t)
	local := map[string]any{"domainSource": "localhost"}
	cert, key := selfSigned034(t, 90, "lab.example.com", "*.lab.example.com")
	upload := map[string]any{"certificate": string(cert), "key": string(key)}

	for _, tok := range []string{"tok-owner", "tok-contrib", "tok-reader"} {
		w.expect(tok, http.MethodGet, httpsPath, nil, http.StatusOK)
		w.expect(tok, http.MethodGet, certsPath, nil, http.StatusOK)
	}
	for _, tok := range []string{"tok-nobody", "tok-mixed"} {
		w.expect(tok, http.MethodGet, httpsPath, nil, http.StatusForbidden)
		w.expect(tok, http.MethodGet, certsPath, nil, http.StatusForbidden)
	}
	for _, tok := range []string{"tok-reader", "tok-nobody", "tok-mixed"} {
		w.expect(tok, http.MethodPut, httpsPath, local, http.StatusForbidden)
		w.expect(tok, http.MethodPost, httpsCheck, local, http.StatusForbidden)
		w.expect(tok, http.MethodPut, importedPath, upload, http.StatusForbidden)
		w.expect(tok, http.MethodDelete, importedPath, nil, http.StatusForbidden)
	}
	if got := w.do("tok-reader", http.MethodPut, httpsPath, local); !strings.Contains(got.Body.String(), policy.ActionHTTPSWrite) {
		t.Errorf("a Reader's refusal doesn't name the action: %s", got.Body)
	}
	// A Contributor checks a draft, but the domain also says where sign-in
	// sends its codes: changing it, or the certificates, is an Owner's
	// (T022's security review).
	w.expect("tok-contrib", http.MethodPost, httpsCheck, local, http.StatusOK)
	for _, c := range []struct {
		method, path string
		body         any
		action       string
	}{
		{http.MethodPut, httpsPath, local, policy.ActionHTTPSWrite},
		{http.MethodPut, importedPath, upload, policy.ActionCertificatesWrite},
		{http.MethodDelete, importedPath, nil, policy.ActionCertificatesDelete},
	} {
		if got := w.do("tok-contrib", c.method, c.path, c.body); got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), c.action) {
			t.Errorf("a Contributor's %s %s = %d %s, want 403 naming %s", c.method, c.path, got.Code, got.Body, c.action)
		}
	}
	w.expect("tok-owner", http.MethodPut, httpsPath, local, http.StatusAccepted)
	w.expect("tok-owner", http.MethodPost, httpsCheck, local, http.StatusOK)
	w.expect("tok-owner", http.MethodPut, importedPath, upload, http.StatusOK)
	// An Owner's assistant (the Owner through MCP) checks, changes the
	// setting and uploads, as the Owner (criterion 16), and so does an
	// agent holding an Owner's role; neither removes the uploaded key pair,
	// nor can ask for an approval to.
	for _, tok := range []string{"tok-owner-ai", "tok-agent"} {
		w.expect(tok, http.MethodPost, httpsCheck, local, http.StatusOK)
		w.expect(tok, http.MethodPut, httpsPath, local, http.StatusAccepted)
		w.expect(tok, http.MethodPut, importedPath, upload, http.StatusOK)
		if got := w.do(tok, http.MethodDelete, importedPath, nil); got.Code != http.StatusForbidden ||
			strings.Contains(got.Body.String(), "approval") && strings.Contains(got.Body.String(), "needs") {
			t.Errorf("%s's remove = %d %s, want a plain 403", tok, got.Code, got.Body)
		}
	}
	req := map[string]any{"action": map[string]any{"verb": "delete", "target": map[string]any{"kind": "ImportedCertificate", "id": "x"}}, "reason": "tidy"}
	w.expect("tok-agent", http.MethodPost, "/v1/approvals", req, http.StatusBadRequest)
	// An Owner removes it, recorded as an executed Approval.
	del := w.do("tok-owner", http.MethodDelete, importedPath, nil)
	if del.Code != http.StatusNoContent || del.Header().Get("Serendip-Approval-Id") == "" {
		t.Fatalf("remove = %d %s (approval %q)", del.Code, del.Body, del.Header().Get("Serendip-Approval-Id"))
	}
	w.expect("tok-owner", http.MethodDelete, importedPath, nil, http.StatusNotFound)
	if len(w.material.removed) != 1 || w.material.removed[0] != resource.CertificateImportedKeyPair {
		t.Errorf("removed %v", w.material.removed)
	}
	var phase, target string
	if err := w.db.QueryRow(`SELECT json_extract(status, '$.phase'), json_extract(spec, '$.action.target.kind') FROM resources WHERE kind = 'Approval'`).Scan(&phase, &target); err != nil || phase != "Executed" || target != "ImportedCertificate" {
		t.Errorf("the removal's approval: %q %q %v", phase, target, err)
	}

	// The CA's certificate needs no sign-in.
	req2 := httptest.NewRequest(http.MethodGet, "/v1/platform/https/ca", nil)
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, req2)
	var ca api.CAView
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &ca) != nil || !strings.HasPrefix(ca.Certificate, "-----BEGIN CERTIFICATE-----") || len(ca.SHA256) != 64 {
		t.Errorf("GET ca = %d %s", rec.Code, rec.Body)
	}
	// Kept a while: a loop of GETs reads the cluster once.
	for range 5 {
		rec = httptest.NewRecorder()
		w.h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/platform/https/ca", nil))
		var again api.CAView
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &again) != nil || again.SHA256 != ca.SHA256 {
			t.Errorf("GET ca again = %d %s", rec.Code, rec.Body)
		}
	}
	if n := w.caReads.Load(); n != 1 {
		t.Errorf("the CA was read %d times, want once", n)
	}
}

// What the body may hold, and how many checks run at once.
func TestSpec034_BodyAndLimits(t *testing.T) {
	w := newHTTPSWorld(t)
	for name, raw := range map[string]string{
		"a second value":   `{"domainSource":"localhost"}{"domainSource":"ownDomain"}`,
		"trailing text":    `{"domainSource":"localhost"} junk`,
		"an unknown field": `{"domainSource":"localhost","credentialsSecret":"x"}`,
	} {
		req := httptest.NewRequest(http.MethodPut, httpsPath, strings.NewReader(raw))
		req.Header.Set("Authorization", "Bearer tok-owner")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		w.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	// Two checks run at once; a third is told to wait.
	slow := map[string]any{"domainSource": "ownDomain", "domain": "slow.example.com", "certificateSource": "internalCA"}
	done := make(chan int, maxChecks034)
	for range maxChecks034 {
		go func() { done <- w.do("tok-owner", http.MethodPost, httpsCheck, slow).Code }()
	}
	// Each held check waits on its three names.
	for deadline := time.Now().Add(5 * time.Second); w.resolver.held.Load() < 3*maxChecks034 && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	third := w.do("tok-owner", http.MethodPost, httpsCheck, map[string]any{"domainSource": "localhost"})
	if third.Code != http.StatusTooManyRequests || third.Header().Get("Retry-After") == "" {
		t.Errorf("a third check = %d %s", third.Code, third.Body)
	}
	w.release()
	for range maxChecks034 {
		if code := <-done; code != http.StatusOK {
			t.Errorf("a held check = %d", code)
		}
	}
}

// maxChecks034 is the API's limit on checks at once.
const maxChecks034 = 2

// A 400 for each combination that isn't one, and for what the server
// names; the form's options.
func TestSpec034_Invalid(t *testing.T) {
	w := newHTTPSWorld(t)
	own := func(cs string) map[string]any {
		return map[string]any{"domainSource": "ownDomain", "domain": "lab.example.com", "certificateSource": cs}
	}
	named := w.acmeBody("lab.example.com", map[string]any{"apiToken": dnsToken})
	named["acme"].(map[string]any)["dns"].(map[string]any)["credentialsSecret"] = "kube-root-ca"
	for name, body := range map[string]map[string]any{
		"localhost with a certificate":   {"domainSource": "localhost", "certificateSource": "internalCA"},
		"localhost with a domain":        {"domainSource": "localhost", "domain": "lab.example.com"},
		"an address name with ACME":      {"domainSource": "addressName", "domain": "192-168-1-22.sslip.io", "certificateSource": "acme"},
		"an address name imported":       {"domainSource": "addressName", "domain": "192-168-1-22.sslip.io", "certificateSource": "imported"},
		"an own domain without a source": {"domainSource": "ownDomain", "domain": "lab.example.com"},
		"an own domain without a domain": {"domainSource": "ownDomain", "certificateSource": "internalCA"},
		"ACME without its settings":      own("acme"),
		"imported with none uploaded":    own("imported"),
		"internal CA with ACME settings": func() map[string]any {
			b := w.acmeBody("lab.example.com", nil)
			b["certificateSource"] = "internalCA"
			return b
		}(),
		"ACME without the credentials": w.acmeBody("lab.example.com", nil),
		"ACME on plain HTTP": func() map[string]any {
			b := w.acmeBody("lab.example.com", map[string]any{"apiToken": dnsToken})
			b["acme"].(map[string]any)["directory"] = "http://acme.test/dir"
			return b
		}(),
		"an unknown DNS provider": func() map[string]any {
			b := w.acmeBody("lab.example.com", map[string]any{"apiToken": dnsToken})
			b["acme"].(map[string]any)["dns"].(map[string]any)["provider"] = "nope"
			return b
		}(),
		"a credential it doesn't take":     w.acmeBody("lab.example.com", map[string]any{"apiKey": "k"}),
		"a Secret the client names":        named,
		"an unknown field":                 {"domainSource": "localhost", "status": map[string]any{"phase": "Ready"}},
		"an unknown domain source":         {"domainSource": "somewhere"},
		"a domain that isn't one":          {"domainSource": "ownDomain", "domain": "lab_example!", "certificateSource": "internalCA"},
		"a wildcard domain":                {"domainSource": "ownDomain", "domain": "*.example.com", "certificateSource": "internalCA"},
		"an address name outside its zone": {"domainSource": "addressName", "domain": "lab.example.com", "certificateSource": "internalCA"},
	} {
		got := w.do("tok-owner", http.MethodPut, httpsPath, body)
		if got.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, got.Code, got.Body)
		}
		if strings.Contains(got.Body.String(), dnsToken) {
			t.Errorf("%s: the answer echoes the token", name)
		}
		if name == "imported with none uploaded" {
			// The check reports it, with what to upload.
			r := w.check(body)
			if c := result(r, httpscheck.CheckImportedCertificate, ""); r.OK || c.Result != httpscheck.Failed {
				t.Errorf("%s: check = %+v", name, r)
			}
			continue
		}
		w.expect("tok-owner", http.MethodPost, httpsCheck, body, http.StatusBadRequest)
	}
	if rows := w.auditRows(); len(rows) != 0 {
		t.Errorf("refused changes were audited as writes: %v", rows)
	}
	w.expect("tok-owner", http.MethodPut, importedPath, map[string]any{"certificate": "not PEM", "key": "nope"}, http.StatusBadRequest)
	w.expect("tok-owner", http.MethodPut, httpsPath, map[string]any{"domainSource": "localhost", "generation": 7}, http.StatusConflict)

	v := w.view("tok-reader")
	o := v.Options
	if v.Spec.DomainSource != resource.DomainLocalhost || v.Generation != 0 || len(o.Combinations) != 3 || len(o.DNSProviders) != 1 ||
		o.AddressesFrom != "thisMachine" || len(o.Addresses) != 1 || o.Addresses[0] != node034.String() ||
		len(o.AddressNames) != 1 || o.AddressNames[0] != "192-168-1-22.sslip.io" || len(o.ACMEDirectories) != 1 {
		t.Errorf("view = %+v", v)
	}
}

// Every write leaves one audit row, with no secret in it; credentials are
// answered "<set>".
func TestSpec034_AuditWithoutSecrets(t *testing.T) {
	w := newHTTPSWorld(t)
	// The change's answer says what clients must update; GET doesn't.
	put := w.do("tok-owner", http.MethodPut, httpsPath, w.acmeBody("Lab.Example.com", map[string]any{"apiToken": dnsToken}))
	var answered api.HTTPSView
	if put.Code != http.StatusAccepted || json.Unmarshal(put.Body.Bytes(), &answered) != nil {
		t.Fatalf("PUT: %d %s", put.Code, put.Body)
	}
	if raw := put.Body.String(); strings.Contains(raw[strings.Index(raw, `"clientUpdates"`):], `\u003c`) {
		t.Errorf("clientUpdates carry an escaped angle bracket, as the CLI and MCP would show it: %s", raw)
	}
	if n := len(answered.ClientUpdates); n != 6 || answered.ClientUpdates[2].Client != "cli" ||
		!strings.HasPrefix(answered.ClientUpdates[2].Action, "On each machine with the CLI: serendip login --server https://lab.example.com (") {
		t.Errorf("clientUpdates = %+v", answered.ClientUpdates)
	}
	if got := string(w.material.creds[resource.CertificateDNSCredentials]["apiToken"]); got != dnsToken {
		t.Fatalf("the token wasn't written to its Secret: %q", got)
	}
	v := w.view("tok-reader")
	if v.Generation != 1 || v.Spec.Domain != "lab.example.com" || v.Spec.ACME == nil || v.Spec.ACME.DNS.Credentials["apiToken"] != resource.SecretSet ||
		len(v.Options.Records) != 2 || v.UpdatedBy != "person:owner" || v.ClientUpdates != nil {
		t.Errorf("view = %+v", v)
	}
	// Sent back as read: no change, no row, and nothing for clients to do.
	same := w.acmeBody("lab.example.com", map[string]any{"apiToken": resource.SecretSet})
	same["generation"] = 1
	if got := w.do("tok-admin", http.MethodPut, httpsPath, same); got.Code != http.StatusAccepted || strings.Contains(got.Body.String(), "clientUpdates") {
		t.Errorf("the same setting again: %d %s", got.Code, got.Body)
	}
	// The token again: a change, its own row.
	w.expect("tok-admin", http.MethodPut, httpsPath, w.acmeBody("lab.example.com", map[string]any{"apiToken": dnsToken}), http.StatusAccepted)
	cert, key := selfSigned034(t, 90, "lab.example.com", "*.lab.example.com")
	w.expect("tok-owner", http.MethodPut, importedPath, map[string]any{"certificate": string(cert), "key": string(key)}, http.StatusOK)
	w.expect("tok-owner", http.MethodDelete, importedPath, nil, http.StatusNoContent)

	rows := w.auditRows()
	want := [][2]string{{"person:owner", "https"}, {"person:admin", "https"}, {"person:owner", "imported-certificate"}, {"person:owner", "imported-certificate"}}
	if len(rows) != len(want) {
		t.Fatalf("%d audit rows, want %d: %v", len(rows), len(want), rows)
	}
	for i, r := range rows {
		if r[0] != want[i][0] || r[1] != want[i][1] {
			t.Errorf("row %d = %s %s, want %v", i, r[0], r[1], want[i])
		}
		if strings.Contains(r[2], dnsToken) || strings.Contains(r[2], "PRIVATE KEY") {
			t.Errorf("row %d holds a secret: %s", i, r[2])
		}
	}
	if !strings.Contains(rows[0][2], `"credentials":{"apiToken":"\u003cset\u003e"}`) {
		t.Errorf("the first row doesn't name the credentials written: %s", rows[0][2])
	}
	var decision string
	if err := w.db.QueryRow(`SELECT COALESCE(policy_decision, '') FROM audit_log WHERE kind = 'PlatformHTTPS' ORDER BY at, rowid LIMIT 1`).Scan(&decision); err != nil || !strings.HasPrefix(decision, "allow:") {
		t.Errorf("the row's decision = %q, %v", decision, err)
	}
}

func (w *https034) check(body map[string]any) httpscheck.Report {
	w.t.Helper()
	got := w.do("tok-contrib", http.MethodPost, httpsCheck, body)
	var r api.HTTPSCheckView
	if got.Code != http.StatusOK || json.Unmarshal(got.Body.Bytes(), &r) != nil {
		w.t.Fatalf("check: %d %s", got.Code, got.Body)
	}
	return r.Report
}

func result(r httpscheck.Report, name, target string) httpscheck.Check {
	for _, c := range r.Checks {
		if c.Name == name && (target == "" || c.Target == target) {
			return c
		}
	}
	return httpscheck.Check{}
}

// The pod network's addresses on the Node are left out of the addresses
// offered, the address names and the check's; the Node's public addresses
// are left out of the records and listed apart (spec 034 T019).
func TestSpec034_ClusterAndPublicAddresses(t *testing.T) {
	w := newHTTPSWorld(t)
	pod, public := netip.MustParseAddr("10.42.0.214"), netip.MustParseAddr("2606:4700::6810:1")
	w.local = []netip.Addr{node034, pod, public}
	w.ranges = []netip.Prefix{netip.MustParsePrefix("10.42.0.0/16"), netip.MustParsePrefix("10.43.0.0/16"), netip.PrefixFrom(node034, 32)}
	v := w.view("tok-owner")
	if slices.Contains(v.Options.Addresses, pod.String()) || !slices.Contains(v.Options.Addresses, node034.String()) || !slices.Contains(v.Options.Addresses, public.String()) {
		t.Errorf("addresses = %v, want the Node's own and its public one, not the pod network's", v.Options.Addresses)
	}
	if slices.Contains(v.Options.AddressNames, "10-42-0-214.sslip.io") || !slices.Contains(v.Options.AddressNames, "192-168-1-22.sslip.io") {
		t.Errorf("address names = %v", v.Options.AddressNames)
	}
	// A public IPv4 address listed first: no name for it while the LAN one is there.
	w.local = []netip.Addr{netip.MustParseAddr("1.1.1.1"), node034}
	if v := w.view("tok-owner"); strings.Join(v.Options.AddressNames, ",") != "192-168-1-22.sslip.io" {
		t.Errorf("address names with a public address first = %v, want the LAN one only", v.Options.AddressNames)
	}
	w.local = []netip.Addr{node034, pod, public}
	r := w.check(w.acmeBody("lab.example.com", map[string]any{"apiToken": dnsToken}))
	if slices.Contains(r.NodeAddresses, pod.String()) {
		t.Errorf("the check compared with %v, the pod network's address among them", r.NodeAddresses)
	}
	var recs []string
	for _, rec := range r.Records {
		recs = append(recs, rec.Name+" "+rec.Type+" "+strings.Join(rec.Values, "|"))
	}
	if strings.Join(recs, "; ") != `lab.example.com A 192.168.1.22; *.lab.example.com A 192.168.1.22; lab.example.com CAA 0 issue "letsencrypt.org"` ||
		strings.Join(r.PublicAddresses, ",") != public.String() {
		t.Errorf("records = %v, public = %v: want the LAN address only, the public one apart", recs, r.PublicAddresses)
	}
}

// The check's answers for a missing record, a wrong address, and a missing
// or disallowing CAA record; it writes nothing.
func TestSpec034_Check(t *testing.T) {
	w := newHTTPSWorld(t)
	body := w.acmeBody("lab.example.com", map[string]any{"apiToken": dnsToken})

	// Nothing made yet: the records are missing.
	r := w.check(body)
	// The records to make: D and *.D, and the CAA record the CA's
	// directory names.
	if r.OK || result(r, httpscheck.CheckName, "lab.example.com").Result != httpscheck.Failed || len(r.Records) != 3 ||
		r.Records[0].Values[0] != node034.String() || r.Records[2].Type != "CAA" || r.Records[2].Values[0] != `0 issue "letsencrypt.org"` {
		t.Errorf("missing record: %+v", r)
	}
	// The records point elsewhere.
	w.resolver.addrs["lab.example.com"] = []netip.Addr{netip.MustParseAddr("203.0.113.9")}
	w.resolver.addrs["*.lab.example.com"] = []netip.Addr{netip.MustParseAddr("203.0.113.9")}
	r = w.check(body)
	if c := result(r, httpscheck.CheckName, "lab.example.com"); c.Result != httpscheck.Failed || !strings.Contains(c.Message, node034.String()) {
		t.Errorf("wrong address: %+v", c)
	}
	// Right, but no CAA record: a warning, with the record to make.
	w.resolver.addrs["lab.example.com"] = []netip.Addr{node034}
	w.resolver.addrs["*.lab.example.com"] = []netip.Addr{node034}
	r = w.check(body)
	if c := result(r, httpscheck.CheckCAA, ""); c.Result != httpscheck.Warning || !r.OK {
		t.Errorf("no CAA: %+v (ok %v)", c, r.OK)
	}
	// A CAA record for another CA.
	w.resolver.caa["example.com"] = []httpscheck.CAA{{Tag: "issue", Value: "pki.goog"}}
	r = w.check(body)
	if c := result(r, httpscheck.CheckCAA, ""); c.Result != httpscheck.Failed || r.OK || !strings.Contains(c.Message, "letsencrypt.org") {
		t.Errorf("another CA's CAA: %+v", c)
	}
	// Allowed: all passes; a wrong token fails.
	w.resolver.caa["example.com"] = []httpscheck.CAA{{Tag: "issue", Value: "letsencrypt.org"}}
	r = w.check(body)
	if !r.OK {
		t.Errorf("all well: %+v", r)
	}
	r = w.check(w.acmeBody("lab.example.com", map[string]any{"apiToken": "wrong"}))
	if c := result(r, httpscheck.CheckDNSCredentials, ""); c.Result != httpscheck.Failed || r.OK || strings.Contains(c.Message, "wrong") {
		t.Errorf("wrong token: %+v", c)
	}
	if v := w.view("tok-reader"); v.Generation != 0 || len(w.material.creds) != 0 {
		t.Errorf("the check wrote: %+v, %v", v, w.material.creds)
	}
	if rows := w.auditRows(); len(rows) != 0 {
		t.Errorf("the check was audited as a write: %v", rows)
	}
}
