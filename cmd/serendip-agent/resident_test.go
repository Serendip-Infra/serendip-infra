package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/serendip-infra/serendip-infra/agent/client"
	agentrun "github.com/serendip-infra/serendip-infra/agent/run"
)

const goodCode = "sjoin_good"

// joinPlane answers /agent/join and /agent/join/status like serendipd:
// one 401 for every refused code, the reason only by the code's hash.
func joinPlane(t *testing.T, states map[string]string) (*httptest.Server, *[]string) {
	t.Helper()
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &bodies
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
	if err := runJoin([]string{goodCode, "--server", srv.URL, "--state-dir", dir}); err != nil {
		t.Fatal(err)
	}
	st, cred, err := agentrun.Load(dir)
	if err != nil || st.NodeID != "node-7" || st.Name != "worker-1" || st.Server != srv.URL || cred != "snode_secret" {
		t.Fatalf("state = %+v, %q, %v", st, cred, err)
	}
	// The flags may come first, the code last.
	if err := runJoin([]string{"--server", srv.URL, "--state-dir", dir, goodCode}); err != nil {
		t.Fatalf("a second join = %v, want nil (joined already)", err)
	}
	if len(*bodies) != 1 {
		t.Errorf("requests = %d, want 1: a joined machine doesn't redeem again", len(*bodies))
	}
}

func TestJoin_ARefusedCodeSaysWhy(t *testing.T) {
	fakeHost(t)
	srv, bodies := joinPlane(t, map[string]string{"sjoin_used": "used", "sjoin_old": "expired", "sjoin_off": "revoked"})
	for code, want := range map[string]string{
		"sjoin_used": "used already", "sjoin_old": "expired", "sjoin_off": "revoked", "sjoin_nope": "isn't known",
	} {
		dir := filepath.Join(t.TempDir(), "state")
		err := runJoin([]string{code, "--server", srv.URL, "--state-dir", dir})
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
	for _, args := range [][]string{
		{"--server", "http://10.0.0.1:8089"},                 // no code
		{goodCode},                                           // no server
		{goodCode, "--server", "ftp://10.0.0.1"},             // not http
		{goodCode, "--server", "http://u:p@10.0.0.1:8089"},   // a user
		{goodCode, "--server", "http://10.0.0.1:8089/x?y=1"}, // more than an address
		{goodCode, "--server", "http://10.0.0.1:8089", "extra"},
	} {
		if err := runJoin(append(args, "--state-dir", t.TempDir())); err == nil {
			t.Errorf("runJoin(%q) = nil, want an error", args)
		}
	}
}
