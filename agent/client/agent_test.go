package client

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAgent_Answers(t *testing.T) {
	status := http.StatusConflict
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"title":"x","detail":"a Node named \"w1\" is already enrolled"}`))
	}))
	defer srv.Close()
	a, err := NewAgent(srv.URL+"/", "snode_c", nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	if _, err := a.Join(ctx, "sjoin_code", "w1", Hardware{}, Report{}); !errors.Is(err, ErrNameInUse) || !strings.Contains(err.Error(), "already enrolled") {
		t.Errorf("Join 409 = %v, want ErrNameInUse with the detail", err)
	}
	if auth != "" {
		t.Errorf("the redemption sent a credential: %q", auth)
	}
	err = a.Finish(ctx, "n", "op", Result{Phase: PhaseSucceeded})
	if c, ok := errors.AsType[*ConflictError](err); !ok || !strings.Contains(c.Detail, "already enrolled") {
		t.Errorf("Finish 409 = %v, want a ConflictError", err)
	}
	if auth != "Bearer snode_c" {
		t.Errorf("auth = %q", auth)
	}

	status = http.StatusUnauthorized
	if err := a.Heartbeat(ctx, "n", Heartbeat{}); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("Heartbeat 401 = %v", err)
	}
	status = http.StatusBadRequest
	err = a.Progress(ctx, "n", "op", "line")
	if se, ok := errors.AsType[*StatusError](err); !ok || se.Code != 400 {
		t.Errorf("Progress 400 = %v, want a StatusError", err)
	}
}

// Spec 034 T013: over TLS the agent trusts the channel's CA alone.

// testCA issues server certificates.
type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  []byte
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
	return &testCA{cert: cert, key: key, pem: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}
}

// serve starts a TLS server whose certificate, from ca, names ips; it
// counts the requests that reached it.
func (ca *testCA) serve(t *testing.T, ips ...string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	for _, ip := range ips {
		tmpl.IPAddresses = append(tmpl.IPAddresses, net.ParseIP(ip))
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	var reached atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"nodeId":"n1","name":"w1","credential":"snode_x"}`))
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv, &reached
}

func TestAgent_TLSTrustsTheChannelsCAAlone(t *testing.T) {
	ca, other := newTestCA(t), newTestCA(t)
	ctx := context.Background()
	join := func(a *Agent) error {
		_, err := a.Join(ctx, "sjoin_secret", "w1", Hardware{}, Report{})
		return err
	}

	// The channel's CA and a certificate naming the address: joined.
	srv, reached := ca.serve(t, "127.0.0.1")
	a, err := NewAgent(srv.URL, "", ca.pem)
	if err != nil {
		t.Fatal(err)
	}
	if err := join(a); err != nil || reached.Load() != 1 {
		t.Fatalf("right CA: %v, %d requests", err, reached.Load())
	}

	// Another CA, or the right CA for a certificate that doesn't name the
	// address: refused in the handshake, before the code is sent.
	wrongName, wrongNameReached := ca.serve(t, "10.9.9.9")
	for name, c := range map[string]struct {
		url     string
		ca      []byte
		reached *atomic.Int32
	}{
		"another CA":   {srv.URL, other.pem, reached},
		"another name": {wrongName.URL, ca.pem, wrongNameReached},
	} {
		before := c.reached.Load()
		a, err := NewAgent(c.url, "", c.ca)
		if err != nil {
			t.Fatal(err)
		}
		err = join(a)
		var verr *tls.CertificateVerificationError
		if !errors.As(err, &verr) || c.reached.Load() != before {
			t.Errorf("%s: %v (%d requests reached the server), want a verification error and none", name, err, c.reached.Load()-before)
		}
		if err != nil && strings.Contains(err.Error(), "sjoin_secret") {
			t.Errorf("%s: the error quotes the code: %v", name, err)
		}
	}

	// httptest's own client trusts its certificate; ours doesn't, nor the
	// system's roots.
	own := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("reached a server outside the CA") }))
	defer own.Close()
	if a, err := NewAgent(own.URL, "", ca.pem); err != nil || join(a) == nil {
		t.Errorf("a server outside the CA: %v", err)
	}

	// TLS needs the CA; plain HTTP takes none; anything else is refused.
	for _, c := range []struct {
		base string
		ca   []byte
	}{
		{"https://127.0.0.1:8089", nil},
		{"https://127.0.0.1:8089", []byte("not PEM")},
		{"http://127.0.0.1:8089", ca.pem},
		{"ftp://127.0.0.1:8089", nil},
		{"127.0.0.1:8089", nil},
	} {
		if _, err := NewAgent(c.base, "", c.ca); err == nil {
			t.Errorf("NewAgent(%q, CA %t) accepted", c.base, c.ca != nil)
		}
	}
}

func TestAgent_FollowsNoRedirect(t *testing.T) {
	var elsewhere atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere.Add(1) }))
	defer target.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	a, err := NewAgent(srv.URL, "snode_c", nil)
	if err != nil {
		t.Fatal(err)
	}
	err = a.Heartbeat(context.Background(), "n", Heartbeat{})
	if se, ok := errors.AsType[*StatusError](err); !ok || se.Code != http.StatusTemporaryRedirect || elsewhere.Load() != 0 {
		t.Errorf("redirect = %v, %d requests elsewhere; want the 307 and none", err, elsewhere.Load())
	}
}
