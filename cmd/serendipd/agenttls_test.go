package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/agent/client"
	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 034 T013: the agent channel over TLS (plan decision 9).

var agentRef = reconcile.SecretRef{Namespace: "serendip-system", Name: resource.CertificateAgentChannel}

// caPEM is ca's certificate, PEM.
func (ca *testCA) caPEM() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.cert.Raw})
}

// pinOf is a PEM certificate's SPKI pin, as curl takes it.
func pinOf(t *testing.T, certPEM []byte) string {
	t.Helper()
	block, _ := pem.Decode(certPEM)
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(c.RawSubjectPublicKeyInfo)
	return base64.StdEncoding.EncodeToString(sum[:])
}

func newTestAgentTLS(t *testing.T, host string) (*agentTLS, *fakeSecrets, *testCA, *error) {
	t.Helper()
	secrets, ca := &fakeSecrets{}, newTestCA(t)
	var caErr error
	a := newAgentTLS(host, agentRef, secrets.read, func(context.Context) ([]byte, error) {
		if caErr != nil {
			return nil, caErr
		}
		return ca.caPEM(), nil
	})
	return a, secrets, ca, &caErr
}

func TestAgentTLS_ServesOnlyAKeyPairForItsHostFromTheCA(t *testing.T) {
	ctx := context.Background()
	a, secrets, ca, caErr := newTestAgentTLS(t, "192.168.1.22")
	expect := func(step string, ready bool, reason string) {
		t.Helper()
		r := a.Readiness(ctx)
		if r.Ready != ready || r.Reason != reason || r.Message == "" || r.Since.IsZero() {
			t.Errorf("%s: readiness %+v, want ready %t, %s", step, r, ready, reason)
		}
		if _, ok := a.Trust(); ok != ready {
			t.Errorf("%s: trust %t", step, ok)
		}
	}
	expect("before the first read", false, agentReasonStarting)
	a.reload(ctx)
	expect("not issued", false, agentReasonNotIssued)

	other := newTestCA(t)
	for name, pair := range map[string]func() ([]byte, []byte){
		"another host": func() ([]byte, []byte) { c, k, _ := ca.issue(t, 2, "192.168.1.23"); return c, k },
		"a name":       func() ([]byte, []byte) { c, k, _ := ca.issue(t, 3, "serendip.lan"); return c, k },
		"another CA":   func() ([]byte, []byte) { c, k, _ := other.issue(t, 4, "192.168.1.22"); return c, k },
		"a broken key": func() ([]byte, []byte) {
			c, _, _ := ca.issue(t, 5, "192.168.1.22")
			_, k, _ := ca.issue(t, 6, "192.168.1.22")
			return c, k
		},
	} {
		c, k := pair()
		secrets.put(agentRef, c, k)
		a.reload(ctx)
		expect(name, false, agentReasonKeyPairInvalid)
	}
	select {
	case <-a.served():
		t.Fatal("served before a good key pair")
	default:
	}

	cert, key, _ := ca.issue(t, 7, "192.168.1.22")
	secrets.put(agentRef, cert, key)
	*caErr = errors.New("the CA's Secret is gone")
	a.reload(ctx)
	expect("the CA unreadable", false, agentReasonReadFailed)
	*caErr = nil
	a.reload(ctx)
	expect("served", true, agentReasonServing)
	trust, _ := a.Trust()
	if trust.Pin != pinOf(t, cert) || string(trust.CA) != string(ca.caPEM()) {
		t.Errorf("trust = %+v, want the leaf's pin and the CA", trust)
	}
	select {
	case <-a.served():
	default:
		t.Error("served() didn't close")
	}
	if got, err := a.config().GetCertificate(&tls.ClientHelloInfo{}); err != nil || got.Leaf == nil || pinOf(t, cert) != trust.Pin {
		t.Errorf("GetCertificate = %v, %v", got, err)
	}

	// A renewal with a new key is served, and its pin is the new one.
	renewed, rkey, _ := ca.issue(t, 8, "192.168.1.22")
	secrets.put(agentRef, renewed, rkey)
	a.reload(ctx)
	if trust, _ := a.Trust(); trust.Pin != pinOf(t, renewed) || trust.Pin == pinOf(t, cert) {
		t.Errorf("after a renewal the pin is %s", trust.Pin)
	}
	// A problem later keeps the pair served, and says so.
	secrets.err = errors.New("the API server is away")
	a.reload(ctx)
	r := a.Readiness(ctx)
	if trust, ok := a.Trust(); !ok || trust.Pin != pinOf(t, renewed) || !r.Ready || !strings.Contains(r.Message, "the API server is away") {
		t.Errorf("a failed read after serving: %+v, readiness %+v", trust, r)
	}
}

// An ended certificate stays served but isn't ready, and prints no pin;
// an unchanged Secret isn't rebuilt (with or without a version); the CA
// handed out is the one certificate the leaf was verified against.
func TestAgentTLS_EndsBundlesAndVersions(t *testing.T) {
	ctx := context.Background()
	a, secrets, ca, _ := newTestAgentTLS(t, "192.168.1.22")
	cert, key, _ := ca.issue(t, 2, "192.168.1.22")
	secrets.put(agentRef, cert, key)
	a.reload(ctx)
	served := a.pair.Load()
	a.reload(ctx)
	if a.pair.Load() != served {
		t.Error("an unchanged Secret was served anew")
	}
	clock := time.Now().Add(2 * time.Hour) // past the leaf's end
	a.now = func() time.Time { return clock }
	a.reload(ctx)
	if r := a.Readiness(ctx); r.Ready || r.Reason != agentReasonExpired {
		t.Errorf("ended: readiness %+v", r)
	}
	if _, ok := a.Trust(); ok || a.pair.Load() != served {
		t.Error("an ended certificate printed a pin, or stopped being served")
	}
	secrets.err = errors.New("away")
	a.reload(ctx)
	if r := a.Readiness(ctx); r.Ready || r.Reason != agentReasonExpired {
		t.Errorf("ended and unreadable: readiness %+v", r)
	}

	// No resourceVersion: the PEM itself says whether it changed.
	b := newAgentTLS("192.168.1.22", agentRef, func(context.Context, reconcile.SecretRef) (keyPairSecret, error) {
		return keyPairSecret{cert: cert, key: key}, nil
	}, func(context.Context) ([]byte, error) { return ca.caPEM(), nil })
	b.reload(ctx)
	first := b.pair.Load()
	b.reload(ctx)
	if first == nil || b.pair.Load() != first {
		t.Error("a Secret without a version was served anew on each read")
	}

	// A bundle: the first certificate is the CA that counts.
	other := newTestCA(t)
	for name, c := range map[string]struct {
		bundle []byte
		ready  bool
	}{
		"another CA first": {append(other.caPEM(), ca.caPEM()...), false},
		"a key first":      {append([]byte("-----BEGIN EC PRIVATE KEY-----\nAAAA\n-----END EC PRIVATE KEY-----\n"), ca.caPEM()...), true},
		"a leaf, not a CA": {cert, false},
	} {
		bundle := c.bundle
		d := newAgentTLS("192.168.1.22", agentRef, secrets.read, func(context.Context) ([]byte, error) { return bundle, nil })
		secrets.err = nil
		d.reload(ctx)
		trust, ok := d.Trust()
		if ok != c.ready || (ok && string(trust.CA) != string(ca.caPEM())) {
			t.Errorf("%s: trust %t %q, readiness %+v", name, ok, trust.CA, d.Readiness(ctx))
		}
	}
}

func TestAgentTLS_NoClusterServesNothing(t *testing.T) {
	a := newAgentTLS("192.168.1.22", reconcile.SecretRef{}, nil, nil)
	a.watch(context.Background()) // returns at once
	if r := a.Readiness(context.Background()); r.Ready || r.Reason != agentReasonNoCluster {
		t.Errorf("readiness %+v", r)
	}
}

// One port, TLS and plain HTTP: through the API's real handler a new
// machine joins over TLS with the CA, a client trusting another CA sends
// nothing, plain HTTP is refused but for a joined agent's node routes, and
// a client that sends nothing holds up no one.
func TestAgentChannel_TLSAndPlainOnOnePort(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	bus := event.NewInProcessBus()
	stores := sqlite.NewNodeStores(db, bus)
	for _, code := range []string{"sjoin_one", "sjoin_two"} {
		if _, err := stores.Invitations.Create(audit.WithActor(ctx, "person:owner"), resource.JoinInvitation{Metadata: resource.Metadata{Name: code},
			Spec:   resource.JoinInvitationSpec{ExpiresAt: time.Now().Add(time.Hour)},
			Status: resource.JoinInvitationStatus{Phase: resource.InvitationActive, CodeHash: resource.InvitationCodeHash(code)}}); err != nil {
			t.Fatal(err)
		}
	}

	a, secrets, ca, _ := newTestAgentTLS(t, "127.0.0.1")
	cert, key, _ := ca.issue(t, 2, "127.0.0.1")
	secrets.put(agentRef, cert, key)
	a.reload(ctx)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	channel := &api.AgentChannel{Addr: addr, Trust: a.Trust, Readiness: a.Readiness}
	api.NewServer(db, bus, nil, nil, nil, nil, nil, api.WithAgentChannel(channel))
	srv := &http.Server{Handler: channel.Handler(), ReadHeaderTimeout: time.Second}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(newSniffListener(ln, a.config(), time.Second)) }()

	// A client that connects and sends nothing, one that hangs up at once,
	// and one that starts a TLS handshake and stalls.
	silent, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	if gone, err := net.Dial("tcp", addr); err == nil {
		gone.Close()
	}
	stalled, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer stalled.Close()
	if _, err := stalled.Write([]byte{tlsHandshakeRecord}); err != nil {
		t.Fatal(err)
	}

	report := client.Report{OS: "linux", Kernel: "6.8.0", Arch: "amd64", InitSystem: "systemd", Hostname: "worker-1", AgentVersion: "0.34.0"}
	hw := client.Hardware{CPUCores: 4, MemoryBytes: 8 << 30, DiskType: "nvme", DiskBytes: 128 << 30}
	// Another CA: refused in the handshake, the code never sent.
	wrong, err := client.NewAgent("https://"+addr, "", newTestCA(t).caPEM())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wrong.Join(ctx, "sjoin_two", "worker-2", hw, report); !errors.As(err, new(*tls.CertificateVerificationError)) {
		t.Fatalf("join trusting another CA = %v, want a verification error", err)
	}
	// The channel's CA: joined over TLS.
	agent, err := client.NewAgent("https://"+addr, "", ca.caPEM())
	if err != nil {
		t.Fatal(err)
	}
	joined, err := agent.Join(ctx, "sjoin_one", "worker-1", hw, report)
	if err != nil {
		t.Fatalf("join over TLS: %v", err)
	}
	if list, _ := stores.Nodes.List(ctx, store.ListOptions{}); len(list) != 1 {
		t.Errorf("%d Nodes, want 1: the refused client's code reached the channel", len(list))
	}
	if inv, err := stores.Invitations.GetByKey(ctx, resource.InvitationCodeHash("sjoin_two")); err != nil || inv.Status.Phase != resource.InvitationActive {
		t.Errorf("the refused client's invitation: %+v, %v", inv.Status, err)
	}

	// The install script over TLS carries the CA and the channel's address.
	pool := x509.NewCertPool()
	pool.AddCert(ca.cert)
	tlsClient := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}}
	resp, err := tlsClient.Get("https://" + addr + "/agent/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), string(ca.caPEM())) || !strings.Contains(string(body), "SERVER='https://"+addr+"'") {
		t.Errorf("install script over TLS = %d %s", resp.StatusCode, body)
	}

	// Plain HTTP: refused, but for the joined agent's node routes.
	plain := func(path, token string) int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, "http://"+addr+path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := plain("/agent/install.sh", ""); code != http.StatusForbidden {
		t.Errorf("plain install script = %d, want 403", code)
	}
	if code := plain("/agent/download/linux-amd64", ""); code != http.StatusForbidden {
		t.Errorf("plain download = %d, want 403", code)
	}
	if code := plain("/v1/agent/nodes/"+joined.NodeID+"/operations", joined.Credential); code != http.StatusOK {
		t.Errorf("plain node route with the credential = %d, want 200", code)
	}
	// The joined agent over TLS too.
	over, err := client.NewAgent("https://"+addr, joined.Credential, ca.caPEM())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := over.Operations(ctx, joined.NodeID); err != nil {
		t.Errorf("node route over TLS: %v", err)
	}

	sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		t.Errorf("shutdown: %v", err)
	}
	if err := <-served; !errors.Is(err, http.ErrServerClosed) {
		t.Errorf("Serve = %v", err)
	}
	// The silent connection was closed once its first byte didn't come,
	// and the stalled handshake within the server's timeouts.
	for name, c := range map[string]net.Conn{"silent": silent, "stalled": stalled} {
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		if _, err := io.ReadAll(c); err != nil {
			t.Errorf("the %s connection is still open: %v", name, err)
		}
	}
}

// A closed sniffing listener answers net.ErrClosed, as http.Server
// expects, and closes once.
func TestSniffListener_Close(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := newSniffListener(ln, &tls.Config{}, time.Second)
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Errorf("second Close = %v", err)
	}
	if _, err := l.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Errorf("Accept after Close = %v", err)
	}
}
