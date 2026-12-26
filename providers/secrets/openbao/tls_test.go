package openbao

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

const selfSignedIssuerPath = "/apis/cert-manager.io/v1/namespaces/serendip-system/issuers/serendip-selfsigned"

func TestTLSObjects(t *testing.T) {
	objs, err := tlsObjects()
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 3 {
		t.Fatalf("tlsObjects() = %d objects, want the CA, its Issuer and OpenBao's certificate", len(objs))
	}
	spec := func(i int) map[string]any {
		var m map[string]any
		if err := json.Unmarshal(objs[i].obj.Spec, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	for _, o := range append(objs, func() tlsObject { o, _ := selfSignedIssuer(); return o }()) {
		if o.obj.APIVersion != "cert-manager.io/v1" || o.obj.Metadata.Namespace != Namespace {
			t.Errorf("%s %s: apiVersion %q in %q", o.obj.Kind, o.obj.Metadata.Name, o.obj.APIVersion, o.obj.Metadata.Namespace)
		}
	}

	ca := spec(0)
	if objs[0].obj.Kind != "Certificate" || ca["isCA"] != true || ca["secretName"] != CAName || ca["duration"] != "87600h" {
		t.Errorf("CA certificate = %v", ca)
	}
	// The CA keeps its key across renewals, so what it signed still chains.
	if pk := ca["privateKey"].(map[string]any); pk["rotationPolicy"] != "Never" || pk["algorithm"] != "ECDSA" {
		t.Errorf("CA privateKey = %v, want ECDSA with rotationPolicy Never", pk)
	}
	if ref := ca["issuerRef"].(map[string]any); ref["name"] != SelfSignedIssuerName || ref["kind"] != "Issuer" {
		t.Errorf("CA issuerRef = %v", ref)
	}

	if objs[1].obj.Kind != "Issuer" || objs[1].obj.Metadata.Name != CAName || !strings.Contains(string(objs[1].obj.Spec), `"ca":{"secretName":"serendip-internal-ca"}`) {
		t.Errorf("CA Issuer = %+v (%s)", objs[1].obj, objs[1].obj.Spec)
	}

	leaf := spec(2)
	if objs[2].obj.Kind != "Certificate" || objs[2].obj.Metadata.Name != TLSSecretName || leaf["secretName"] != TLSSecretName {
		t.Errorf("OpenBao certificate = %v", leaf)
	}
	if leaf["duration"] != "8760h" || leaf["renewBefore"] != "720h" {
		t.Errorf("lifetime = %v / %v, want 1 year renewed 30 days early", leaf["duration"], leaf["renewBefore"])
	}
	wantNames := []any{"openbao", "openbao.serendip-system", "openbao.serendip-system.svc", "openbao.serendip-system.svc.cluster.local"}
	if names, _ := leaf["dnsNames"].([]any); !slices.Equal(names, wantNames) {
		t.Errorf("dnsNames = %v, want %v", names, wantNames)
	}
	// In-pod commands reach https://127.0.0.1:8200 (T001).
	if ips, _ := leaf["ipAddresses"].([]any); len(ips) != 1 || ips[0] != "127.0.0.1" {
		t.Errorf("ipAddresses = %v, want 127.0.0.1", ips)
	}
	if pk := leaf["privateKey"].(map[string]any); pk["rotationPolicy"] != "Always" {
		t.Errorf("OpenBao privateKey = %v, want a new key at each renewal", pk)
	}
	if ref := leaf["issuerRef"].(map[string]any); ref["name"] != CAName {
		t.Errorf("OpenBao issuerRef = %v, want the CA Issuer", ref)
	}
}

// certManagerAPI fakes the API server for Ensure's TLS steps: the
// self-signed Issuer's apply answers from issuerAnswers in turn (then 200),
// and openbao-tls's GET from secretAnswers in turn (then issued).
type certManagerAPI struct {
	t             *testing.T
	mu            sync.Mutex
	issuerAnswers []int
	secretAnswers []kubernetes.Object // a zero Object means 404
	// events records "apply <path>" and "get-secret" in order.
	events []string
}

// seen answers the events so far, read under the lock: a request the
// server still handles after Ensure gave up may append meanwhile.
func (f *certManagerAPI) seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.events)
}

func (f *certManagerAPI) handler(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if serveNoNetworkPolicy(w, r) {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodGet && r.URL.Path == tlsSecretPath:
		f.events = append(f.events, "get-secret")
		if len(f.secretAnswers) > 0 {
			ans := f.secretAnswers[0]
			f.secretAnswers = f.secretAnswers[1:]
			if ans.Kind == "" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			json.NewEncoder(w).Encode(ans)
			return
		}
		json.NewEncoder(w).Encode(issuedTLSSecret)
	case r.Method == http.MethodGet && r.URL.Path == statefulSetPath:
		json.NewEncoder(w).Encode(rolledOutStatefulSet)
	case r.Method == http.MethodPatch:
		f.events = append(f.events, "apply "+r.URL.Path)
		if r.URL.Path == selfSignedIssuerPath && len(f.issuerAnswers) > 0 {
			code := f.issuerAnswers[0]
			f.issuerAnswers = f.issuerAnswers[1:]
			if code != http.StatusOK {
				w.WriteHeader(code)
				switch code {
				case http.StatusNotFound:
					w.Write([]byte(`{"kind":"Status","message":"the server could not find the requested resource"}`))
				default:
					w.Write([]byte(`{"kind":"Status","message":"Internal error occurred: failed calling webhook \"webhook.cert-manager.io\": no endpoints available for service \"cert-manager-webhook\""}`))
				}
				return
			}
		}
		io.Copy(w, r.Body)
	default:
		f.t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}
}

func fastDeployer(client *kubernetes.Client) *Deployer {
	d := NewDeployer(client)
	d.waitReadyPollInterval = time.Millisecond
	d.certManagerPollInterval = time.Millisecond
	d.issueTimeout = time.Second
	return d
}

// The Secrets setup starts before the application platform installs
// cert-manager: until its API and webhook answer, Ensure says it's waiting
// (not failing), then goes on and says so.
func TestDeployer_Ensure_WaitsForCertManager(t *testing.T) {
	f := &certManagerAPI{t: t, issuerAnswers: []int{http.StatusNotFound, http.StatusNotFound, http.StatusInternalServerError}}
	var mu sync.Mutex
	var heard []string
	d := fastDeployer(newTestKubeClient(t, f.handler)).WithWaiting(func(m string) {
		mu.Lock()
		defer mu.Unlock()
		heard = append(heard, m)
	})
	if err := d.Ensure(context.Background()); err != nil {
		t.Fatalf("Ensure() = %v", err)
	}
	if len(heard) != 4 {
		t.Fatalf("heard %d messages, want 4: %q", len(heard), heard)
	}
	for i := range 2 {
		if !strings.HasPrefix(heard[i], "waiting for cert-manager: its API isn't installed yet") {
			t.Errorf("message %d = %q, want the API not installed", i, heard[i])
		}
	}
	if !strings.HasPrefix(heard[2], "waiting for cert-manager: its webhook isn't answering yet: Internal error occurred: failed calling webhook") {
		t.Errorf("message 2 = %q, want the webhook's own message", heard[2])
	}
	if heard[3] != "" {
		t.Errorf("last message = %q, want \"\" (the wait is over)", heard[3])
	}
	var issuerApplies int
	for _, e := range f.seen() {
		if e == "apply "+selfSignedIssuerPath {
			issuerApplies++
		}
	}
	if issuerApplies != 4 {
		t.Errorf("self-signed Issuer applied %d times, want 4 (three refused, one accepted)", issuerApplies)
	}
}

// Nothing is reported when cert-manager answers at once (an upgrade).
func TestDeployer_Ensure_NoWaitingWhenCertManagerAnswers(t *testing.T) {
	f := &certManagerAPI{t: t}
	var heard []string
	d := fastDeployer(newTestKubeClient(t, f.handler)).WithWaiting(func(m string) { heard = append(heard, m) })
	if err := d.Ensure(context.Background()); err != nil {
		t.Fatalf("Ensure() = %v", err)
	}
	if len(heard) != 0 {
		t.Errorf("heard %q, want nothing", heard)
	}
}

// Any other refusal is a real error, not a wait.
func TestDeployer_Ensure_CertManagerRefusalIsAnError(t *testing.T) {
	for _, code := range []int{http.StatusForbidden, http.StatusUnprocessableEntity} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			f := &certManagerAPI{t: t, issuerAnswers: []int{code}}
			var heard []string
			err := fastDeployer(newTestKubeClient(t, f.handler)).WithWaiting(func(m string) { heard = append(heard, m) }).Ensure(context.Background())
			if err == nil || !strings.Contains(err.Error(), "Issuer serendip-selfsigned") {
				t.Errorf("Ensure() = %v, want an error naming the Issuer", err)
			}
			if len(heard) != 0 {
				t.Errorf("heard %q, want no waiting", heard)
			}
		})
	}
}

// Waiting for cert-manager ends with ctx, saying what it waited for.
func TestDeployer_Ensure_CertManagerWaitEndsWithContext(t *testing.T) {
	f := &certManagerAPI{t: t, issuerAnswers: slices.Repeat([]int{http.StatusNotFound}, 1000)}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	err := fastDeployer(newTestKubeClient(t, f.handler)).Ensure(ctx)
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "isn't installed yet") {
		t.Errorf("Ensure() = %v, want the deadline and the reason", err)
	}
}

// The StatefulSet never mounts a Secret cert-manager hasn't issued: Ensure
// waits through a missing and a half-written Secret first.
func TestDeployer_Ensure_WaitsForTheIssuedSecret(t *testing.T) {
	half := kubernetes.Object{APIVersion: "v1", Kind: "Secret", Data: json.RawMessage(`{"tls.crt":"Y2VydA=="}`)}
	f := &certManagerAPI{t: t, secretAnswers: []kubernetes.Object{{}, half}}
	if err := fastDeployer(newTestKubeClient(t, f.handler)).Ensure(context.Background()); err != nil {
		t.Fatalf("Ensure() = %v", err)
	}
	gets := 0
	for _, e := range f.seen() {
		if e == "get-secret" {
			gets++
		}
		if e == "apply "+statefulSetPath && gets < 3 {
			t.Errorf("StatefulSet applied after %d Secret reads, want after the third (issued) one", gets)
		}
	}
	if gets != 3 {
		t.Errorf("Secret read %d times, want 3", gets)
	}
}

func TestDeployer_Ensure_IssueTimeoutNamesTheCertificate(t *testing.T) {
	f := &certManagerAPI{t: t, secretAnswers: slices.Repeat([]kubernetes.Object{{}}, 100000)}
	d := fastDeployer(newTestKubeClient(t, f.handler))
	d.issueTimeout = 20 * time.Millisecond
	err := d.Ensure(context.Background())
	if err == nil || !strings.Contains(err.Error(), "Certificate openbao-tls") {
		t.Errorf("Ensure() = %v, want it to point at the Certificate", err)
	}
	for _, e := range f.seen() {
		if e == "apply "+statefulSetPath {
			t.Error("StatefulSet applied without an issued Secret")
		}
	}
}

func TestCACertAndCAConfigMap(t *testing.T) {
	var got []appliedObject
	d := NewDeployer(newTestKubeClient(t, applyRecorder(t, &got)))
	ca, err := d.CACert(context.Background())
	if err != nil || ca != "ca" {
		t.Fatalf("CACert() = %q, %v, want the Secret's ca.crt", ca, err)
	}
	if err := d.EnsureCAConfigMap(context.Background(), "serendip-secretfiles"); err != nil {
		t.Fatalf("EnsureCAConfigMap() = %v", err)
	}
	if len(got) != 1 || got[0].path != "/api/v1/namespaces/serendip-secretfiles/configmaps/serendip-secrets-ca" || got[0].body.Kind != "ConfigMap" {
		t.Fatalf("applied %+v, want one ConfigMap serendip-secretfiles/serendip-secrets-ca", got)
	}
	var data map[string]string
	json.Unmarshal(got[0].body.Data, &data)
	if len(data) != 1 || data["ca.crt"] != "ca" {
		t.Errorf("ConfigMap data = %v, want only ca.crt", data)
	}

	notIssued := newTestKubeClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(kubernetes.Object{Kind: "Secret", Data: json.RawMessage(`{"tls.crt":"Y2VydA=="}`)})
	})
	if _, err := NewDeployer(notIssued).CACert(context.Background()); err == nil {
		t.Error("CACert() of a half-written Secret succeeded, want an error")
	}
}

// testCert makes a self-signed certificate: its DER, its PEM, and a
// tls.Certificate that serves it.
func testCert(t *testing.T, serial int64) ([]byte, []byte, tls.Certificate) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(serial),
		Subject:      pkix.Name{CommonName: "openbao"},
		DNSNames:     []string{"openbao.serendip-system.svc"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return der, pemBytes, tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func TestServedCertificate(t *testing.T) {
	der, _, cert := testCert(t, 1)
	client, server := net.Pipe()
	go func() {
		srv := tls.Server(server, &tls.Config{Certificates: []tls.Certificate{cert}})
		srv.Handshake()
		io.Copy(io.Discard, srv)
		srv.Close()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	got, err := servedCertificate(ctx, client)
	if err != nil {
		t.Fatalf("servedCertificate() = %v", err)
	}
	if !bytes.Equal(got, der) {
		t.Error("servedCertificate() isn't the certificate the server presented")
	}

	// A plain-HTTP answer is no certificate. net.Pipe is synchronous, so the
	// server drains the whole ClientHello while it answers.
	client, server = net.Pipe()
	go func() {
		go io.Copy(io.Discard, server)
		server.Write([]byte("HTTP/1.1 400 Bad Request\r\n\r\n"))
		server.Close()
	}()
	if _, err := servedCertificate(ctx, client); err == nil {
		t.Error("servedCertificate() over plain HTTP succeeded, want an error")
	}
}

// fakePod is OpenBao's pod for CertReloader: it serves one certificate,
// holds one mounted file, and on reload serves what the file holds.
type fakePod struct {
	serving     []byte // DER
	mountedPEM  []byte
	reloadErr   error
	noReload    bool // a reload that changes nothing
	calls       []string
	servedCalls int
}

func (p *fakePod) served(context.Context) ([]byte, error) {
	p.calls = append(p.calls, "served")
	p.servedCalls++
	return p.serving, nil
}

func (p *fakePod) mounted(context.Context) ([]byte, error) {
	p.calls = append(p.calls, "mounted")
	return p.mountedPEM, nil
}

func (p *fakePod) reload(context.Context) error {
	p.calls = append(p.calls, "reload")
	if p.reloadErr != nil {
		return p.reloadErr
	}
	if !p.noReload {
		block, _ := pem.Decode(p.mountedPEM)
		p.serving = block.Bytes
	}
	return nil
}

// secretServer serves openbao-tls with the given certificate and CA PEMs,
// changeable between checks.
type secretServer struct {
	mu       sync.Mutex
	cert, ca []byte
	gets     int
}

func (s *secretServer) set(cert, ca []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cert, s.ca = cert, ca
}

func (s *secretServer) handler(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gets++
	w.Header().Set("Content-Type", "application/json")
	enc := base64.StdEncoding.EncodeToString
	json.NewEncoder(w).Encode(kubernetes.Object{Kind: "Secret", Data: json.RawMessage(fmt.Sprintf(
		`{"tls.crt":%q,"tls.key":"a2V5","ca.crt":%q}`, enc(s.cert), enc(s.ca)))})
}

func newTestReloader(t *testing.T, s *secretServer, pod *fakePod, onCA func(string)) *CertReloader {
	r := NewCertReloader(newTestKubeClient(t, s.handler), onCA)
	r.pod = pod
	r.reloadWait = 20 * time.Millisecond
	return r
}

func TestCertReloader_Check(t *testing.T) {
	oldDER, oldPEM, _ := testCert(t, 1)
	newDER, newPEM, _ := testCert(t, 2)
	ca := []byte("CA-1")

	t.Run("served matches: confirmed, then only the Secret is read", func(t *testing.T) {
		s := &secretServer{}
		s.set(oldPEM, ca)
		pod := &fakePod{serving: oldDER, mountedPEM: oldPEM}
		r := newTestReloader(t, s, pod, nil)
		for range 3 {
			if reloaded, err := r.check(context.Background()); reloaded || err != nil {
				t.Fatalf("check() = %v, %v", reloaded, err)
			}
		}
		if !slices.Equal(pod.calls, []string{"served"}) {
			t.Errorf("pod calls = %v, want one handshake, then none while the Secret is unchanged", pod.calls)
		}
		if s.gets != 3 {
			t.Errorf("Secret GETs = %d, want one per check", s.gets)
		}
	})

	t.Run("renewed, file not updated yet: no signal", func(t *testing.T) {
		s := &secretServer{}
		s.set(newPEM, ca)
		pod := &fakePod{serving: oldDER, mountedPEM: oldPEM}
		r := newTestReloader(t, s, pod, nil)
		if reloaded, err := r.check(context.Background()); reloaded || err != nil {
			t.Fatalf("check() = %v, %v", reloaded, err)
		}
		if !slices.Equal(pod.calls, []string{"served", "mounted"}) {
			t.Errorf("pod calls = %v, want no reload before the kubelet updates the file", pod.calls)
		}
	})

	t.Run("renewed and file updated: SIGHUP, then confirmed", func(t *testing.T) {
		s := &secretServer{}
		s.set(oldPEM, ca)
		pod := &fakePod{serving: oldDER, mountedPEM: oldPEM}
		r := newTestReloader(t, s, pod, nil)
		r.check(context.Background())

		s.set(newPEM, ca)
		pod.mountedPEM = newPEM
		pod.calls = nil
		reloaded, err := r.check(context.Background())
		if !reloaded || err != nil {
			t.Fatalf("check() = %v, %v, want a reload", reloaded, err)
		}
		if !slices.Equal(pod.calls, []string{"served", "mounted", "reload", "served"}) {
			t.Errorf("pod calls = %v", pod.calls)
		}
		if !bytes.Equal(pod.serving, newDER) {
			t.Error("OpenBao doesn't serve the new certificate")
		}
		pod.calls = nil
		if reloaded, err := r.check(context.Background()); reloaded || err != nil || len(pod.calls) != 0 {
			t.Errorf("next check = %v, %v with pod calls %v, want nothing to do", reloaded, err, pod.calls)
		}
	})

	t.Run("the signal fails", func(t *testing.T) {
		s := &secretServer{}
		s.set(newPEM, ca)
		pod := &fakePod{serving: oldDER, mountedPEM: newPEM, reloadErr: errors.New("pods/exec forbidden")}
		r := newTestReloader(t, s, pod, nil)
		if _, err := r.check(context.Background()); err == nil || !strings.Contains(err.Error(), "SIGHUP") || !strings.Contains(err.Error(), "forbidden") {
			t.Errorf("check() = %v, want the signal's failure", err)
		}
	})

	t.Run("OpenBao keeps the old certificate after the signal", func(t *testing.T) {
		s := &secretServer{}
		s.set(newPEM, ca)
		pod := &fakePod{serving: oldDER, mountedPEM: newPEM, noReload: true}
		r := newTestReloader(t, s, pod, nil)
		_, err := r.check(context.Background())
		if err == nil || !strings.Contains(err.Error(), "still serves the old certificate") {
			t.Errorf("check() = %v", err)
		}
		if pod.servedCalls < 3 {
			t.Errorf("handshakes after the signal = %d, want a few tries within reloadWait", pod.servedCalls-1)
		}
		// The next check tries again.
		pod.noReload = false
		if reloaded, err := r.check(context.Background()); !reloaded || err != nil {
			t.Errorf("retry = %v, %v, want a reload", reloaded, err)
		}
	})

	t.Run("a changed CA is handed on once", func(t *testing.T) {
		s := &secretServer{}
		s.set(oldPEM, ca)
		pod := &fakePod{serving: oldDER, mountedPEM: oldPEM}
		var cas []string
		r := newTestReloader(t, s, pod, func(c string) { cas = append(cas, c) })
		r.check(context.Background())
		r.check(context.Background())
		s.set(oldPEM, []byte("CA-2"))
		r.check(context.Background())
		if !slices.Equal(cas, []string{"CA-1", "CA-2"}) {
			t.Errorf("onCA got %q, want CA-1 then CA-2", cas)
		}
	})

	t.Run("a Secret without a certificate", func(t *testing.T) {
		s := &secretServer{}
		s.set([]byte("not pem"), ca)
		r := newTestReloader(t, s, &fakePod{}, nil)
		if _, err := r.check(context.Background()); err == nil || !strings.Contains(err.Error(), "no PEM certificate") {
			t.Errorf("check() = %v", err)
		}
	})
}

// Run checks at once and stops when ctx ends.
func TestCertReloader_Run(t *testing.T) {
	der, certPEM, _ := testCert(t, 1)
	s := &secretServer{}
	s.set(certPEM, []byte("CA-1"))
	var mu sync.Mutex
	var cas []string
	var reports []error
	r := newTestReloader(t, s, &fakePod{serving: der, mountedPEM: certPEM}, func(c string) {
		mu.Lock()
		defer mu.Unlock()
		cas = append(cas, c)
	}).WithReport(func(err error) {
		mu.Lock()
		defer mu.Unlock()
		reports = append(reports, err)
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		r.Run(ctx, time.Hour)
		close(done)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		n := len(cas)
		mu.Unlock()
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Run didn't check at once")
		}
		time.Sleep(5 * time.Millisecond)
	}
	waitForReports := time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		n := len(reports)
		mu.Unlock()
		if n == 1 || time.Now().After(waitForReports) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run didn't stop with ctx")
	}
	if len(reports) != 1 || reports[0] != nil {
		t.Errorf("reports = %v, want one passing check", reports)
	}
}
