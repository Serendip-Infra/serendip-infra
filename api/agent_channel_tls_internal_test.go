package api

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/provider"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// Spec 034 T013: the agent channel over TLS (plan decision 9).

// channelCA is a CA and a key pair it issued for the channel's address.
type channelCA struct {
	caPEM []byte
	pair  tls.Certificate
	pin   string
}

func newChannelCA(t *testing.T, ips ...string) channelCA {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := x509.ParseCertificate(caDER)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	for _, ip := range ips {
		tmpl.IPAddresses = append(tmpl.IPAddresses, net.ParseIP(ip))
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(der)
	sum := sha256.Sum256(leaf.RawSubjectPublicKeyInfo)
	return channelCA{caPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}),
		pair: tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, pin: base64.StdEncoding.EncodeToString(sum[:])}
}

func (c channelCA) trust() (AgentTrust, bool) { return AgentTrust{Pin: c.pin, CA: c.caPEM}, true }

// viaTLS serves h as serendipd's listener hands it a TLS connection.
func viaTLS(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.Clone(r.Context())
		r.TLS = &tls.ConnectionState{Version: tls.VersionTLS13, HandshakeComplete: true}
		h.ServeHTTP(w, r)
	})
}

// Over plain HTTP the channel serves only a joined agent's node routes,
// with a node credential: the install script, the binaries, a redemption
// and its status are refused, and nothing reaches their handlers.
func TestAgentChannel_PlainHTTPServesOnlyNodeRoutesWithACredential(t *testing.T) {
	w := newChannelWorld(t)
	w.write(t, "serendip-agent-linux-amd64", "ELF")
	inv := w.invite(t, "code-plain", resource.InvitationActive, time.Hour)
	a := w.joined(t, "n1")
	for _, c := range []struct {
		method, path, token string
		body                any
	}{
		{http.MethodGet, "/agent/install.sh", "", nil},
		{http.MethodGet, "/agent/download/linux-amd64", "", nil},
		{http.MethodPost, "/agent/join", "", joinRequest{Code: "code-plain", Name: "n2", Report: goodReport}},
		{http.MethodPost, "/agent/join/status", "", joinStatusRequest{CodeHash: resource.InvitationCodeHash("code-plain")}},
		// A node credential doesn't open the rest of the channel.
		{http.MethodGet, "/agent/install.sh", a.Credential, nil},
		{http.MethodPost, "/agent/join", a.Credential, joinRequest{Code: "code-plain", Name: "n2", Report: goodReport}},
		{http.MethodGet, "/v1/agent/nodes/../../agent/install.sh", a.Credential, nil},
		{http.MethodGet, "/v1/agent/nodes/%2e%2e/%2e%2e/agent/install.sh", a.Credential, nil},
		{http.MethodGet, "//agent/install.sh", a.Credential, nil},
		{http.MethodGet, "/v1/agent/nodes", a.Credential, nil},
		// Node routes without a node credential.
		{http.MethodGet, "/v1/agent/nodes/" + a.NodeID + "/operations", "", nil},
		{http.MethodGet, "/v1/agent/nodes/" + a.NodeID + "/operations", "key-owner", nil},
	} {
		rec := w.sendPlain(t, c.token, c.method, c.path, c.body)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "only over TLS") || rec.Header().Get("X-Request-Id") == "" {
			t.Errorf("plain %s %s (token %t) = %d %s, want 403 TLS required", c.method, c.path, c.token != "", rec.Code, rec.Body)
		}
	}
	// Only the header's exact "Bearer snode_" passes the plain gate; a
	// token that only looks like a node's then gets the middleware's 401.
	lower := httptest.NewRequest(http.MethodGet, "/v1/agent/nodes/"+a.NodeID+"/operations", nil)
	lower.Header.Set("Authorization", "bearer "+a.Credential)
	rec := httptest.NewRecorder()
	w.agentPlain.ServeHTTP(rec, lower)
	if rec.Code != http.StatusForbidden {
		t.Errorf("plain, lower-case bearer = %d, want 403", rec.Code)
	}
	if rec := w.sendPlain(t, "snode_bogus", http.MethodGet, "/v1/agent/nodes/"+a.NodeID+"/operations", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("plain, a bogus node token = %d %s, want 401", rec.Code, rec.Body)
	}
	// The plain redemption didn't spend the code, nor create a Node.
	if got, err := w.stores.Invitations.Get(context.Background(), inv.Metadata.ID); err != nil || got.Status.Phase != resource.InvitationActive {
		t.Errorf("invitation after a plain redemption: %+v, %v", got.Status, err)
	}
	if list, _ := w.stores.Nodes.List(context.Background(), storeAll); len(list) != 1 {
		t.Errorf("%d Nodes after a plain redemption, want 1", len(list))
	}
	// A joined agent's own node routes, with its credential, are served.
	if rec := w.sendPlain(t, a.Credential, http.MethodGet, "/v1/agent/nodes/"+a.NodeID+"/operations", nil); rec.Code != http.StatusOK {
		t.Errorf("plain node route = %d %s, want 200", rec.Code, rec.Body)
	}
	if rec := w.sendPlain(t, a.Credential, http.MethodPost, "/v1/agent/nodes/"+a.NodeID+"/heartbeat", agentHeartbeat{AgentVersion: "0.31.0"}); rec.Code != http.StatusNoContent {
		t.Errorf("plain heartbeat = %d %s, want 204", rec.Code, rec.Body)
	}
	// Over TLS the same requests are served.
	if rec := w.send(t, w.agent, "", http.MethodGet, "/agent/install.sh", nil); rec.Code != http.StatusOK {
		t.Errorf("TLS install script = %d", rec.Code)
	}
	if rec := w.send(t, w.agent, "", http.MethodGet, "/agent/download/linux-amd64", nil); rec.Code != http.StatusOK || rec.Body.String() != "ELF" {
		t.Errorf("TLS download = %d", rec.Code)
	}
	if _, rec := w.join(t, "code-plain", "n2"); rec.Code != http.StatusCreated {
		t.Errorf("TLS redemption = %d %s", rec.Code, rec.Body)
	}
}

// Without a key pair served the channel prints no command and serves no
// install script; GET /v1/readiness carries the channel's own entry.
func TestAgentChannel_NoTrustNoScriptAndReadinessSaysWhy(t *testing.T) {
	w := newChannelWorld(t)
	w.trust = nil
	if rec := w.send(t, w.agent, "", http.MethodGet, "/agent/install.sh", nil); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "readiness") {
		t.Errorf("install script without a key pair = %d %s, want 503", rec.Code, rec.Body)
	}
	ready := provider.Readiness{Ready: false, Reason: "CertificateNotIssued", Message: "the agent channel's certificate isn't issued yet"}
	w.public.Readiness = func(context.Context) provider.Readiness { return ready }
	srv := NewServer(w.db, event.NewInProcessBus(), map[string]string{"key-owner": "owner"}, nil, nil, nil, nil, WithAgentChannel(w.public))
	rec := w.send(t, srv.Handler, "key-owner", http.MethodGet, "/v1/readiness", nil)
	var got map[string]provider.Readiness
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got[AgentChannelCapability].Reason != "CertificateNotIssued" {
		t.Errorf("readiness = %d %s, want the agent channel's entry", rec.Code, rec.Body)
	}
}

// The printed command pins the key served now; curl checks the pin
// before it sends a byte of the request (T001 found it on curl 8.5), so
// a channel answering with another key reads no request at all.
func TestJoinCommand_PinIsCheckedBeforeAnythingIsSent(t *testing.T) {
	curl, err := exec.LookPath("curl")
	if err != nil {
		t.Skip("no curl")
	}
	served, other := newChannelCA(t, "127.0.0.1"), newChannelCA(t, "127.0.0.1")
	var reached atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		_, _ = w.Write([]byte("#!/bin/sh\n"))
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{served.pair}}
	srv.StartTLS()
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "https://")

	run := func(c channelCA) (string, error) {
		command, note := joinCommand(addr, c.trust, "sjoin_secret")
		if command == "" {
			t.Fatalf("no command: %s", note)
		}
		// The command's curl, without the pipe to sh.
		fields := strings.Fields(strings.SplitN(command, " | ", 2)[0])
		for i, f := range fields {
			fields[i] = strings.Trim(f, "'")
		}
		out, err := exec.Command(curl, fields[1:]...).CombinedOutput()
		return string(out), err
	}
	out, err := run(served)
	if err != nil && strings.Contains(out, "pinnedpubkey") && strings.Contains(strings.ToLower(out), "not supported") {
		t.Skipf("this curl can't pin a key: %s", out)
	}
	if err != nil || reached.Load() != 1 {
		t.Fatalf("the right pin: %v %s (%d requests)", err, out, reached.Load())
	}
	out, err = run(other)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || reached.Load() != 1 {
		t.Errorf("another key's pin: %v %s, %d requests reached the channel; want curl refused before sending", err, out, reached.Load()-1)
	}
}

// The command carries the pin of the key served when the invitation was
// made: a renewed key prints its own.
func TestJoinCommand_CarriesTheCurrentPin(t *testing.T) {
	first, second := newChannelCA(t, "192.168.1.22"), newChannelCA(t, "192.168.1.22")
	current := first
	trust := func() (AgentTrust, bool) { return current.trust() }
	cmd, note := joinCommand("192.168.1.22:8089", trust, "sjoin_x")
	want := "curl -fsSL --insecure --pinnedpubkey 'sha256//" + first.pin + "' https://192.168.1.22:8089/agent/install.sh | sudo sh -s -- sjoin_x"
	if cmd != want || note != "" {
		t.Errorf("command = %q (%q), want %q", cmd, note, want)
	}
	current = second
	if cmd, _ := joinCommand("192.168.1.22:8089", trust, "sjoin_x"); !strings.Contains(cmd, "sha256//"+second.pin+"'") || strings.Contains(cmd, first.pin) {
		t.Errorf("after a renewal: %q, want the new pin only", cmd)
	}
	// A pin that isn't a SHA-256 in base64 never reaches the line.
	bad := func() (AgentTrust, bool) { return AgentTrust{Pin: "x'; id; '"}, true }
	if cmd, note := joinCommand("192.168.1.22:8089", bad, "sjoin_x"); cmd != "" || !strings.Contains(note, "TLS") {
		t.Errorf("bad pin: %q %q", cmd, note)
	}
}
