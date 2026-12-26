package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/agent/client"
	agentrun "github.com/serendip-infra/serendip-infra/agent/run"
)

const goodCode = "sjoin_good"

// joinPlane answers /agent/join and /agent/join/status like serendipd:
// one 401 for every refused code, the reason only by the code's hash. It
// serves TLS (spec 034): httptest's certificate is its own CA.
func joinPlane(t *testing.T, states map[string]string) (*httptest.Server, *[]string) {
	t.Helper()
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, r.URL.Path+" "+string(raw))
		mu.Unlock()
		switch r.URL.Path {
		case "/agent/join":
			var in struct {
				Code, Name string
				Report     client.Report
			}
			_ = json.Unmarshal(raw, &in)
			if in.Code != goodCode {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"title":"unauthorized","detail":"the invitation code isn't valid"}`))
				return
			}
			name := in.Name
			if name == "" {
				name = in.Report.Hostname
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(client.Joined{NodeID: "node-7", Name: name, Credential: "snode_secret"})
		case "/agent/join/status":
			var in struct{ CodeHash string }
			_ = json.Unmarshal(raw, &in)
			state := "unknown"
			for code, s := range states {
				sum := sha256.Sum256([]byte(code))
				if hex.EncodeToString(sum[:]) == in.CodeHash {
					state = s
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"state": state})
		case "/v1/agent/nodes/node-7/operations":
			// Only the credential the good code gives works.
			if r.Header.Get("Authorization") != "Bearer snode_secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`[]`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &bodies
}

// caOfOtherCA is a CA certificate, PEM, that no test server's certificate
// chains to (every httptest server has the same certificate).
func caOfOtherCA(t *testing.T) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "another CA"}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

// caOf is srv's certificate, PEM: the channel's CA as the install script
// hands it over.
func caOf(srv *httptest.Server) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
}

// caArgs writes ca to a file and answers join's flags for it.
func caArgs(t *testing.T, ca []byte) []string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(file, ca, 0o600); err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(ca)
	sum := sha256.Sum256(block.Bytes)
	return []string{"--ca-file", file, "--ca-sha256", hex.EncodeToString(sum[:])}
}

// joinArgs are join's arguments for code against srv, with its CA.
func joinArgs(t *testing.T, srv *httptest.Server, code, dir string) []string {
	return append([]string{code, "--server", srv.URL, "--state-dir", dir}, caArgs(t, caOf(srv))...)
}

func fakeHost(t *testing.T) {
	t.Helper()
	m, h := machine, measure
	machine = func(context.Context) client.Report { return client.Report{Hostname: "worker-1"} }
	measure = func(context.Context) (client.Hardware, error) { return client.Hardware{CPUCores: 4}, nil }
	t.Cleanup(func() { machine, measure = m, h })
}

func TestJoin_SavesTheStateAndIsIdempotent(t *testing.T) {
	fakeHost(t)
	srv, bodies := joinPlane(t, nil)
	dir := filepath.Join(t.TempDir(), "state")
	if err := runJoin(joinArgs(t, srv, goodCode, dir)); err != nil {
		t.Fatal(err)
	}
	st, cred, err := agentrun.Load(dir)
	if err != nil || st.NodeID != "node-7" || st.Name != "worker-1" || st.Server != srv.URL || cred != "snode_secret" ||
		string(st.CA) != string(caOf(srv)) {
		t.Fatalf("state = %+v, %q, %v", st, cred, err)
	}
	// The flags may come first, the code last.
	if err := runJoin(append(append([]string{"--server", srv.URL, "--state-dir", dir}, caArgs(t, caOf(srv))...), goodCode)); err != nil {
		t.Fatalf("a second join = %v, want nil (joined already)", err)
	}
	if n := redemptions(*bodies); n != 1 {
		t.Errorf("redemptions = %d, want 1: a joined machine doesn't redeem again", n)
	}

	// An unreachable server keeps the state too: only a refusal shows
	// the credential is dead.
	down := httptest.NewTLSServer(http.NotFoundHandler())
	down.Close()
	if err := agentrun.Save(dir, agentrun.State{NodeID: "node-7", Name: "worker-1", Server: down.URL, CA: caOf(srv)}, "snode_secret"); err != nil {
		t.Fatal(err)
	}
	if err := runJoin(joinArgs(t, srv, goodCode, dir)); err != nil {
		t.Fatal(err)
	}
	if st, _, _ := agentrun.Load(dir); st.Server != down.URL || redemptions(*bodies) != 1 {
		t.Errorf("state = %+v, redemptions = %d: an unreachable server replaced the state", st, redemptions(*bodies))
	}
}

// T026 live: a rejected machine kept its revoked credential, and running
// the install script again with a new invitation changed nothing.
func TestJoin_ARefusedCredentialJoinsAgain(t *testing.T) {
	fakeHost(t)
	srv, bodies := joinPlane(t, nil)
	dir := filepath.Join(t.TempDir(), "state")
	if err := agentrun.Save(dir, agentrun.State{NodeID: "node-7", Name: "worker-1", Server: srv.URL, CA: caOf(srv)}, "snode_revoked"); err != nil {
		t.Fatal(err)
	}
	if err := runJoin(joinArgs(t, srv, goodCode, dir)); err != nil {
		t.Fatal(err)
	}
	if _, cred, err := agentrun.Load(dir); err != nil || cred != "snode_secret" {
		t.Fatalf("credential = %q, %v; want the new one", cred, err)
	}
	if n := redemptions(*bodies); n != 1 {
		t.Errorf("redemptions = %d, want 1", n)
	}
}

func redemptions(bodies []string) int {
	n := 0
	for _, b := range bodies {
		if strings.HasPrefix(b, "/agent/join ") {
			n++
		}
	}
	return n
}

func TestJoin_ARefusedCodeSaysWhy(t *testing.T) {
	fakeHost(t)
	srv, bodies := joinPlane(t, map[string]string{"sjoin_used": "used", "sjoin_old": "expired", "sjoin_off": "revoked"})
	for code, want := range map[string]string{
		"sjoin_used": "used already", "sjoin_old": "expired", "sjoin_off": "revoked", "sjoin_nope": "isn't known",
	} {
		dir := filepath.Join(t.TempDir(), "state")
		err := runJoin(joinArgs(t, srv, code, dir))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("join %s = %v, want %q", code, err, want)
		}
		if err != nil && strings.Contains(err.Error(), code) {
			t.Errorf("the error quotes the code: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "node.json")); err == nil {
			t.Errorf("join %s left a state behind", code)
		}
	}
	for _, b := range *bodies {
		if strings.HasPrefix(b, "/agent/join/status") && strings.Contains(b, "sjoin_") {
			t.Errorf("the status check sent the code: %s", b)
		}
	}
}

func TestJoin_Arguments(t *testing.T) {
	fakeHost(t)
	srv, bodies := joinPlane(t, nil)
	ca := caArgs(t, caOf(srv))
	with := func(args ...string) []string { return append(args, ca...) }
	for _, args := range [][]string{
		with("--server", srv.URL),                                 // no code
		with(goodCode),                                            // no server
		with(goodCode, "--server", "ftp://10.0.0.1"),              // not https
		{goodCode, "--server", srv.URL},                           // no CA
		{goodCode, "--server", srv.URL, "--ca-file", ca[1]},       // no CA's hash
		with(goodCode, "--server", "https://u:p@10.0.0.1:8089"),   // a user
		with(goodCode, "--server", "https://10.0.0.1:8089/x?y=1"), // more than an address
		with(goodCode, "--server", srv.URL, "extra"),
	} {
		if err := runJoin(append(args, "--state-dir", t.TempDir())); err == nil {
			t.Errorf("runJoin(%q) = nil, want an error", args)
		}
	}
	if len(*bodies) != 0 {
		t.Errorf("requests sent: %q", *bodies)
	}
}

// Spec 034 T013: a new machine joins over TLS only, trusting the CA the
// install script handed over, checked by its SHA-256; another CA, a CA
// whose hash isn't the one named, or a plain http:// server is refused
// before the code is sent.
func TestJoin_TrustsOnlyTheCAItWasHanded(t *testing.T) {
	fakeHost(t)
	srv, bodies := joinPlane(t, nil)
	other := caOfOtherCA(t)
	wrongSum := caArgs(t, caOf(srv))
	wrongSum[3] = strings.Repeat("0", 64)
	plain := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("a plain http server was asked") }))
	defer plain.Close()
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"another CA":      {append([]string{goodCode, "--server", srv.URL}, caArgs(t, other)...), "certificate"},
		"a wrong hash":    {append([]string{goodCode, "--server", srv.URL}, wrongSum...), "nothing was sent"},
		"plain http":      {append([]string{goodCode, "--server", plain.URL}, caArgs(t, caOf(srv))...), "TLS"},
		"not a CA's file": {[]string{goodCode, "--server", srv.URL, "--ca-file", os.Args[0], "--ca-sha256", wrongSum[3]}, "PEM"},
	} {
		dir := filepath.Join(t.TempDir(), "state")
		err := runJoin(append(c.args, "--state-dir", dir))
		if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), goodCode) {
			t.Errorf("%s: %v, want an error naming %q, not the code", name, err, c.want)
		}
		if _, err := os.Stat(filepath.Join(dir, "node.json")); err == nil {
			t.Errorf("%s: a state was kept", name)
		}
	}
	if len(*bodies) != 0 {
		t.Errorf("requests reached the channel: %q", *bodies)
	}
}
