package kubernetes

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
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
)

// fakeCluster is an API server that signs certificate requests with its CA
// and, like the real one, checks a client certificate's dates on every
// request, not only when the connection is made.
type fakeCluster struct {
	t     *testing.T
	srv   *httptest.Server
	ca    *x509.Certificate
	caKey *ecdsa.PrivateKey
	caPEM []byte

	mu       sync.Mutex
	signed   map[string][]byte // request name to certificate
	pending  map[string][]byte
	asked    []int64 // expirationSeconds of each request
	bound    bool
	bindings int
	refused  int             // requests answered 401
	agents   map[string]bool // User-Agent seen
	writes   []string        // query of each write
	life     time.Duration   // what it signs for, whatever is asked
	signAs   string          // signs for this name instead
	deny     bool
}

func newFakeCluster(t *testing.T, life time.Duration) *fakeCluster {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "cluster-ca"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(24 * time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := x509.ParseCertificate(der)
	f := &fakeCluster{t: t, ca: ca, caKey: key, life: life, signed: map[string][]byte{}, pending: map[string][]byte{}, agents: map[string]bool{}}
	f.srv = httptest.NewUnstartedServer(http.HandlerFunc(f.serve))
	f.srv.TLS = &tls.Config{ClientAuth: tls.RequestClientCert}
	f.srv.StartTLS()
	t.Cleanup(f.srv.Close)
	f.caPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.srv.Certificate().Raw})
	return f
}

func (f *fakeCluster) sign(name string, pub any, life time.Duration) []byte {
	now := time.Now()
	der, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{SerialNumber: big.NewInt(now.UnixNano()), Subject: pkix.Name{CommonName: name},
		NotBefore: now.Add(-time.Second), NotAfter: now.Add(life), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}, f.ca, pub, f.caKey)
	if err != nil {
		f.t.Error(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

// credential is a kubeconfig for name, as an administrator would have.
func (f *fakeCluster) credential(name string, life time.Duration) Config {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	return Config{Host: f.srv.URL, CAData: f.caPEM, ClientCertData: f.sign(name, &key.PublicKey, life),
		ClientKeyData: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})}
}

func (f *fakeCluster) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.agents[r.UserAgent()] = true
	user := ""
	if certs := r.TLS.PeerCertificates; len(certs) > 0 {
		pool := x509.NewCertPool()
		pool.AddCert(f.ca)
		if _, err := certs[0].Verify(x509.VerifyOptions{Roots: pool, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err == nil {
			user = certs[0].Subject.CommonName
		}
	}
	if user == "" {
		f.refused++
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodGet {
		f.writes = append(f.writes, r.Method+" "+r.URL.RequestURI())
	}
	answer := func(status any) {
		raw, _ := json.Marshal(status)
		json.NewEncoder(w).Encode(Object{APIVersion: "v1", Kind: "Any", Status: raw})
	}
	switch p := r.URL.Path; {
	case strings.HasSuffix(p, "/selfsubjectreviews"):
		answer(map[string]any{"userInfo": map[string]any{"username": user}})
	case strings.HasSuffix(p, "/selfsubjectaccessreviews"):
		answer(map[string]any{"allowed": user == "admin" || f.bound})
	case p == bindingPath:
		if !strings.Contains(string(body), ClusterUser) || !strings.Contains(string(body), "cluster-admin") {
			f.t.Errorf("binding = %s", body)
		}
		f.bound, f.bindings = true, f.bindings+1
		answer(nil)
	case p == csrPath:
		var got struct {
			Metadata ObjectMeta
			Spec     struct {
				Request           []byte
				ExpirationSeconds int64
			}
		}
		if err := json.Unmarshal(body, &got); err != nil {
			f.t.Error(err)
		}
		f.pending[got.Metadata.Name], f.asked = got.Spec.Request, append(f.asked, got.Spec.ExpirationSeconds)
		answer(nil)
	case strings.HasSuffix(p, "/approval"):
		name := strings.Split(strings.TrimPrefix(p, csrPath+"/"), "/")[0]
		block, _ := pem.Decode(f.pending[name])
		req, err := x509.ParseCertificateRequest(block.Bytes)
		if err != nil || req.CheckSignature() != nil || len(req.Subject.Organization) > 0 {
			f.t.Errorf("certificate request: %v, subject %s", err, req.Subject)
		}
		as := req.Subject.CommonName
		if f.signAs != "" {
			as = f.signAs
		}
		f.signed[name] = f.sign(as, req.PublicKey, f.life)
		answer(nil)
	case strings.HasPrefix(p, csrPath+"/"):
		name := strings.TrimPrefix(p, csrPath+"/")
		if f.deny {
			answer(map[string]any{"conditions": []map[string]string{{"type": "Failed", "message": "no signer"}}})
			return
		}
		answer(map[string]any{"certificate": f.signed[name]})
	default:
		answer(nil)
	}
}

func TestEnsureIdentity(t *testing.T) {
	ensure := func(t *testing.T, f *fakeCluster, admin Config, path string) (bool, Config) {
		t.Helper()
		made, _, err := EnsureIdentity(t.Context(), admin, path, nil, IdentityLifetime)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := LoadConfig(path)
		if err != nil {
			t.Fatal(err)
		}
		if !cfg.credential().Own {
			t.Error("the file isn't in Serendip's name")
		}
		return made, cfg
	}
	f := newFakeCluster(t, time.Hour)
	admin := f.credential("admin", time.Hour)
	path := filepath.Join(t.TempDir(), "kubeconfig")

	// An older install's copy of the administrator's is replaced.
	if err := writeKubeconfig(path, admin, nil); err != nil {
		t.Fatal(err)
	}
	made, first := ensure(t, f, admin, path)
	if !made || f.asked[0] != 365*24*3600 {
		t.Errorf("made = %v, asked for %v s", made, f.asked)
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), string(admin.ClientKeyData)) || string(first.ClientKeyData) == string(admin.ClientKeyData) {
		t.Error("the file holds the administrator's key")
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".kubeconfig*")); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}

	// A good one is kept, with its mode put right.
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	made, second := ensure(t, f, admin, path)
	if made || string(second.ClientCertData) != string(first.ClientCertData) {
		t.Errorf("made = %v: a good certificate was replaced", made)
	}
	if fi, _ := os.Stat(path); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %o", fi.Mode().Perm())
	}

	// One that ended, or that the cluster refuses, is replaced.
	refused := newFakeCluster(t, time.Hour).credential(ClusterUser, time.Hour)
	refused.Host, refused.CAData = admin.Host, admin.CAData
	for name, cfg := range map[string]Config{
		"ended":              f.credential(ClusterUser, -time.Millisecond),
		"another cluster's":  newFakeCluster(t, time.Hour).credential(ClusterUser, time.Hour),
		"refused":            refused,
		"another name's":     f.credential("somebody", time.Hour),
		"key doesn't belong": {Host: admin.Host, CAData: admin.CAData, ClientCertData: first.ClientCertData, ClientKeyData: admin.ClientKeyData},
	} {
		if err := writeKubeconfig(path, cfg, nil); err != nil {
			t.Fatal(err)
		}
		if made, _ := ensure(t, f, admin, path); !made {
			t.Errorf("%s: kept", name)
		}
	}
}

// A third of its life left or less: replaced, or kept when the cluster
// doesn't sign another, since it still works.
func TestEnsureIdentityNearItsEnd(t *testing.T) {
	f := newFakeCluster(t, time.Hour)
	admin := f.credential("admin", time.Hour)
	path := filepath.Join(t.TempDir(), "kubeconfig")
	// The fake dates a certificate a second back; wait past two thirds.
	old := f.credential(ClusterUser, 5*time.Second)
	if err := writeKubeconfig(path, old, nil); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Until(old.credential().RenewAt()) + 50*time.Millisecond)
	f.deny = true
	if made, cred, err := EnsureIdentity(t.Context(), admin, path, nil, IdentityLifetime); err != nil || made || cred != old.credential() {
		t.Errorf("no signer: made = %v, %v", made, err)
	}
	f.deny = false
	if made, _, err := EnsureIdentity(t.Context(), admin, path, nil, IdentityLifetime); err != nil || !made {
		t.Errorf("made = %v, %v", made, err)
	}
}

func TestEnsureIdentityRefusals(t *testing.T) {
	for name, set := range map[string]func(*fakeCluster){
		"signed for another name": func(f *fakeCluster) { f.signAs = "somebody" },
		"no signer":               func(f *fakeCluster) { f.deny = true },
	} {
		f := newFakeCluster(t, time.Hour)
		set(f)
		path := filepath.Join(t.TempDir(), "kubeconfig")
		if _, _, err := EnsureIdentity(t.Context(), f.credential("admin", time.Hour), path, nil, IdentityLifetime); err == nil {
			t.Errorf("%s: no error", name)
		}
		if _, err := os.Stat(path); err == nil {
			t.Errorf("%s: a file was written", name)
		}
	}
}

// TestRenewUnderLoad keeps requests going through three short certificates:
// none may be refused, on connections opened with an earlier one included.
func TestRenewUnderLoad(t *testing.T) {
	t.Parallel()
	const life = 4 * time.Second
	f := newFakeCluster(t, life)
	path := filepath.Join(t.TempDir(), "kubeconfig")
	if _, _, err := EnsureIdentity(t.Context(), f.credential("admin", time.Hour), path, nil, IdentityLifetime); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	id := NewClusterIdentity(client, cfg, path)

	ctx, cancel := context.WithTimeout(t.Context(), 2*life+life/2)
	defer cancel()
	var sent atomic.Int64
	var wg sync.WaitGroup
	for n := range 8 {
		wg.Go(func() {
			for ctx.Err() == nil {
				var err error
				switch n % 4 {
				case 0:
					_, err = client.Get(context.Background(), "/api/v1/nodes/a")
				case 1:
					_, err = client.Create(context.Background(), "/api/v1/namespaces", Object{})
				case 2:
					var resp *http.Response
					if resp, err = client.HTTPClient().Get(client.ProxyURL("ns", "svc", 80)); err == nil {
						if resp.StatusCode != http.StatusOK {
							err = unexpectedStatus(resp)
						}
						resp.Body.Close()
					}
				case 3: // Helm: a new process, a new read of the file
					var now Config
					now, err = LoadConfig(path)
					// Windows alone may lock a file for a moment while it's
					// replaced (ERROR_SHARING_VIOLATION).
					for runtime.GOOS == "windows" && errors.Is(err, syscall.Errno(32)) && ctx.Err() == nil {
						time.Sleep(time.Millisecond)
						now, err = LoadConfig(path)
					}
					if err == nil {
						var c *Client
						if c, err = NewClient(now); err == nil {
							_, err = c.WhoAmI(context.Background())
							c.http.CloseIdleConnections()
						}
					}
				}
				if err != nil {
					t.Errorf("request failed: %v", err)
					return
				}
				sent.Add(1)
				time.Sleep(2 * time.Millisecond)
			}
		})
	}
	reconcile.KeepClusterIdentity(ctx, id, func() {})
	wg.Wait()

	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.asked) < 4 || f.refused != 0 {
		t.Errorf("%d certificates, %d requests refused of %d", len(f.asked), f.refused, sent.Load())
	}
	if len(f.agents) != 1 || !f.agents[userAgent] {
		t.Errorf("user agents = %v", f.agents)
	}
	for _, w := range f.writes {
		if !strings.Contains(w, "fieldManager="+FieldManager) {
			t.Errorf("a write without its field manager: %s", w)
		}
	}
	if last, _ := LoadConfig(path); !last.credential().NotAfter.Equal(id.Credential().NotAfter) {
		t.Error("the file isn't the certificate in use")
	}
	t.Logf("%d requests over %d certificates", sent.Load(), len(f.asked))
}

func TestRenewKeepsTheOldOneOnFailure(t *testing.T) {
	f := newFakeCluster(t, time.Hour)
	path := filepath.Join(t.TempDir(), "kubeconfig")
	cfg := f.credential(ClusterUser, time.Hour)
	if err := writeKubeconfig(path, cfg, nil); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	client, err := NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	f.signAs = "somebody"
	id := NewClusterIdentity(client, cfg, path)
	if err := id.Renew(t.Context()); err == nil {
		t.Error("a certificate for another name was taken")
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Error("the file changed")
	}
	if who, err := id.WhoAmI(t.Context()); err != nil || who != ClusterUser {
		t.Errorf("WhoAmI() = %q, %v", who, err)
	}

	admin := f.credential("admin", time.Hour)
	c, _ := NewClient(admin)
	if id := NewClusterIdentity(c, admin, path); id.Credential().Own || id.Renew(t.Context()) == nil {
		t.Error("an administrator's credential was renewed")
	}
}
