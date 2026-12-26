package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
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

// Spec 034 T014: an agent that joined over plain HTTP moves to TLS and
// keeps its credential (plan decision 9).

// movePlane is a control plane an agent joined over plain HTTP: the same
// node routes on a plain server and a TLS one, and the plain server's
// GET …/ca answers what answer gives (the TLS server and its CA when nil).
type movePlane struct {
	plain, tls *httptest.Server
	mu         sync.Mutex
	calls      []string // "<plain|tls> <path> <credential>"
	answer     func() (int, any)
}

func newMovePlane(t *testing.T) *movePlane {
	t.Helper()
	p := &movePlane{}
	routes := func(kind string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cred := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			p.mu.Lock()
			p.calls = append(p.calls, kind+" "+r.URL.Path+" "+cred)
			answer := p.answer
			p.mu.Unlock()
			if cred != "snode_secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			switch r.URL.Path {
			case "/v1/agent/nodes/node-7/operations":
				_, _ = w.Write([]byte(`[]`))
			case "/v1/agent/nodes/node-7/heartbeat":
				w.WriteHeader(http.StatusNoContent)
			case "/v1/agent/nodes/node-7/ca":
				code, body := http.StatusOK, any(nil)
				if answer != nil {
					code, body = answer()
				} else {
					body = p.channel(p.tls.URL, caOf(p.tls))
				}
				w.WriteHeader(code)
				_ = json.NewEncoder(w).Encode(body)
			default:
				http.NotFound(w, r)
			}
		})
	}
	p.tls = httptest.NewTLSServer(routes("tls"))
	p.plain = httptest.NewServer(routes("plain"))
	t.Cleanup(p.tls.Close)
	t.Cleanup(p.plain.Close)
	return p
}

// channel is a CA answer naming server and ca, with ca's SHA-256.
func (p *movePlane) channel(server string, ca []byte) client.ChannelTLS {
	block, _ := pem.Decode(ca)
	sum := sha256.Sum256(block.Bytes)
	return client.ChannelTLS{Server: server, CA: string(ca), CASHA256: hex.EncodeToString(sum[:])}
}

func (p *movePlane) seen() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.calls...)
}

// joinedOverPlain saves the state of an agent that joined p over plain
// HTTP.
func (p *movePlane) joinedOverPlain(t *testing.T) (string, agentrun.State, *client.Agent) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "state")
	st := agentrun.State{NodeID: "node-7", Name: "worker-1", Server: p.plain.URL}
	if err := agentrun.Save(dir, st, "snode_secret"); err != nil {
		t.Fatal(err)
	}
	c, err := client.NewAgent(p.plain.URL, "snode_secret", nil)
	if err != nil {
		t.Fatal(err)
	}
	return dir, st, c
}

// The task's Verify: an agent on http:// switches and keeps its
// credential.
func TestMove_AnAgentOnHTTPMovesToTLSAndKeepsItsCredential(t *testing.T) {
	p := newMovePlane(t)
	dir, st, plain := p.joinedOverPlain(t)
	var logged []string
	m := newMoving(dir, st, "snode_secret", plain, func(f string, a ...any) { logged = append(logged, fmt.Sprintf(f, a...)) })
	ctx := context.Background()
	if err := m.Heartbeat(ctx, "node-7", client.Heartbeat{AgentVersion: "0.34.0"}); err != nil {
		t.Fatal(err)
	}
	m.run(ctx) // returns once moved

	got, cred, err := agentrun.Load(dir)
	if err != nil || got.Server != p.tls.URL || string(got.CA) != string(caOf(p.tls)) || cred != "snode_secret" || got.NodeID != "node-7" || got.Name != "worker-1" {
		t.Fatalf("state after the move = %+v, %q, %v; want the TLS server, its CA and the same credential", got, cred, err)
	}
	if err := m.Heartbeat(ctx, "node-7", client.Heartbeat{AgentVersion: "0.34.0"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Operations(ctx, "node-7"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"plain /v1/agent/nodes/node-7/heartbeat snode_secret",
		"plain /v1/agent/nodes/node-7/ca snode_secret",
		// The check over TLS comes before anything else goes there.
		"tls /v1/agent/nodes/node-7/operations snode_secret",
		"tls /v1/agent/nodes/node-7/heartbeat snode_secret",
		"tls /v1/agent/nodes/node-7/operations snode_secret",
	}
	if calls := p.seen(); strings.Join(calls, "\n") != strings.Join(want, "\n") {
		t.Errorf("calls:\n%s\nwant:\n%s", strings.Join(calls, "\n"), strings.Join(want, "\n"))
	}
	if len(logged) != 1 || !strings.Contains(logged[0], "moved to the agent channel's TLS at "+p.tls.URL) || strings.Contains(logged[0], "snode_secret") {
		t.Errorf("logged %q", logged)
	}
	// Started again, the agent runs over TLS (no mover).
	if c, err := client.NewAgent(got.Server, cred, got.CA); err != nil || c.Plain() {
		t.Errorf("a client from the saved state: %v, plain %v", err, c != nil && c.Plain())
	}
}

// `join` saving its move while run asks for the CA over plain HTTP: join's
// state stands, never replaced by the one fetched over plain HTTP
// (agent/CLAUDE.md; T022's review).
func TestMove_RunYieldsToAMoveJoinSavedMeanwhile(t *testing.T) {
	p := newMovePlane(t)
	dir, st, plain := p.joinedOverPlain(t)
	p.answer = func() (int, any) {
		joined := agentrun.State{NodeID: "node-7", Name: "worker-1-by-join", Server: p.tls.URL, CA: caOf(p.tls)}
		if err := agentrun.Save(dir, joined, "snode_secret"); err != nil {
			t.Error(err)
		}
		return http.StatusOK, p.channel(p.tls.URL, caOf(p.tls))
	}
	var logged []string
	m := newMoving(dir, st, "snode_secret", plain, func(f string, a ...any) { logged = append(logged, fmt.Sprintf(f, a...)) })
	m.run(context.Background())
	got, _, err := agentrun.Load(dir)
	if err != nil || got.Name != "worker-1-by-join" {
		t.Fatalf("state = %+v, %v; want join's kept", got, err)
	}
	if len(logged) != 1 || !strings.Contains(logged[0], "as `join` saved it") {
		t.Errorf("logged %q", logged)
	}
	if _, err := m.Operations(context.Background(), "node-7"); err != nil {
		t.Errorf("a call after the move: %v", err)
	}
}

// Whatever the answer, the agent moves only after a call over TLS with the
// CA it was given passed: otherwise it stays on plain HTTP and keeps its
// state as it was.
func TestMove_StaysOnPlainHTTPUnlessTLSWorks(t *testing.T) {
	p := newMovePlane(t)
	other := httptest.NewTLSServer(http.NotFoundHandler()) // the same CA as p.tls: httptest's
	other.Close()
	otherCA := caOfOtherCA(t)
	for name, c := range map[string]struct {
		answer func() (int, any)
		want   string
	}{
		"a control plane older than spec 034": {func() (int, any) { return http.StatusNotFound, map[string]string{"title": "not found"} }, "older than spec 034"},
		"no certificate yet": {func() (int, any) {
			return http.StatusServiceUnavailable, map[string]string{"detail": "the agent channel has no certificate to serve yet"}
		}, "no certificate to serve yet"},
		"another CA":         {func() (int, any) { return http.StatusOK, p.channel(p.tls.URL, otherCA) }, "certificate"},
		"a plain server":     {func() (int, any) { return http.StatusOK, p.channel(p.plain.URL, caOf(p.tls)) }, "https://host"},
		"a server not there": {func() (int, any) { return http.StatusOK, p.channel(other.URL, caOf(p.tls)) }, "a call over TLS"},
		"a wrong SHA-256": {func() (int, any) {
			a := p.channel(p.tls.URL, caOf(p.tls))
			a.CASHA256 = strings.Repeat("0", 64)
			return http.StatusOK, a
		}, "not the"},
		"not a CA": {func() (int, any) {
			a := p.channel(p.tls.URL, caOf(p.tls))
			a.CA = "nothing"
			return http.StatusOK, a
		}, "PEM"},
	} {
		p.mu.Lock()
		p.answer, p.calls = c.answer, nil
		p.mu.Unlock()
		dir, st, plain := p.joinedOverPlain(t)
		m := newMoving(dir, st, "snode_secret", plain, t.Logf)
		err := m.try(context.Background())
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error naming %q", name, err, c.want)
		}
		if got, cred, err := agentrun.Load(dir); err != nil || got.Server != p.plain.URL || len(got.CA) != 0 || cred != "snode_secret" {
			t.Errorf("%s: state = %+v, %q, %v; want it unchanged", name, got, cred, err)
		}
		if _, err := os.Stat(filepath.Join(dir, "ca.pem")); err == nil {
			t.Errorf("%s: a CA was kept", name)
		}
		if !m.cur.Load().Plain() {
			t.Errorf("%s: the agent moved", name)
		}
		for _, call := range p.seen() {
			if strings.HasPrefix(call, "tls ") && !strings.HasSuffix(call, "/operations snode_secret") {
				t.Errorf("%s: %q went over TLS before the move", name, call)
			}
		}
	}

	// The TLS side refusing the credential: not moved either.
	p.mu.Lock()
	p.answer = nil
	p.mu.Unlock()
	dir, st, plain := p.joinedOverPlain(t)
	m := newMoving(dir, st, "snode_other", plain, t.Logf)
	if err := m.try(context.Background()); err == nil {
		t.Error("moved with a credential the TLS side refuses")
	}
}

// run tries again every moveEvery and logs a failure once per reason.
func TestMove_RunTriesAgainAndLogsEachReasonOnce(t *testing.T) {
	was := moveEvery
	moveEvery = 5 * time.Millisecond
	t.Cleanup(func() { moveEvery = was })
	p := newMovePlane(t)
	tries := 0
	p.answer = func() (int, any) {
		tries++
		if tries <= 3 {
			return http.StatusServiceUnavailable, map[string]string{"detail": "the agent channel has no certificate to serve yet"}
		}
		return http.StatusOK, p.channel(p.tls.URL, caOf(p.tls))
	}
	dir, st, plain := p.joinedOverPlain(t)
	var mu sync.Mutex
	var logged []string
	m := newMoving(dir, st, "snode_secret", plain, func(f string, a ...any) {
		mu.Lock()
		logged = append(logged, fmt.Sprintf(f, a...))
		mu.Unlock()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	m.run(ctx)
	if m.cur.Load().Plain() {
		t.Fatal("not moved")
	}
	if len(logged) != 2 || !strings.Contains(logged[0], "still on plain HTTP") || !strings.Contains(logged[1], "moved") {
		t.Errorf("logged %q; want the 503 once, then the move", logged)
	}

	// A stopped agent stops trying.
	p.answer = func() (int, any) { return http.StatusServiceUnavailable, map[string]string{"detail": "no"} }
	dir, st, plain = p.joinedOverPlain(t)
	m = newMoving(dir, st, "snode_secret", plain, t.Logf)
	stopped, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.run(stopped); close(done) }()
	time.Sleep(20 * time.Millisecond)
	stop()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("run didn't stop with its context")
	}
}

// The install script run again (with a new invitation's command) moves an
// agent that joined over plain HTTP, with the CA the script handed over,
// and doesn't redeem the code.
func TestJoin_RunAgainMovesAnAgentOnPlainHTTP(t *testing.T) {
	fakeHost(t)
	srv, bodies := joinPlane(t, nil)
	dir := filepath.Join(t.TempDir(), "state")
	if err := agentrun.Save(dir, agentrun.State{NodeID: "node-7", Name: "worker-1", Server: "http://192.0.2.10:8089"}, "snode_secret"); err != nil {
		t.Fatal(err)
	}
	if err := runJoin(joinArgs(t, srv, goodCode, dir)); err != nil {
		t.Fatal(err)
	}
	st, cred, err := agentrun.Load(dir)
	if err != nil || st.Server != srv.URL || string(st.CA) != string(caOf(srv)) || cred != "snode_secret" || st.NodeID != "node-7" {
		t.Fatalf("state = %+v, %q, %v; want moved to %s with the same credential", st, cred, err, srv.URL)
	}
	if n := redemptions(*bodies); n != 0 {
		t.Errorf("redemptions = %d, want 0: a joined machine that moves doesn't redeem", n)
	}

	// Its credential refused there: it joins again with the code.
	if err := agentrun.Save(dir, agentrun.State{NodeID: "node-7", Name: "worker-1", Server: "http://192.0.2.10:8089"}, "snode_revoked"); err != nil {
		t.Fatal(err)
	}
	if err := runJoin(joinArgs(t, srv, goodCode, dir)); err != nil {
		t.Fatal(err)
	}
	if st, cred, _ := agentrun.Load(dir); cred != "snode_secret" || st.Server != srv.URL || redemptions(*bodies) != 1 {
		t.Errorf("state = %+v, %q, redemptions %d; want joined again", st, cred, redemptions(*bodies))
	}

	// The TLS side unreachable: an error, and the state stays.
	if err := agentrun.Save(dir, agentrun.State{NodeID: "node-7", Name: "worker-1", Server: "http://192.0.2.10:8089"}, "snode_secret"); err != nil {
		t.Fatal(err)
	}
	down := httptest.NewTLSServer(http.NotFoundHandler())
	down.Close()
	if err := runJoin(append([]string{goodCode, "--server", down.URL, "--state-dir", dir}, caArgs(t, caOf(srv))...)); err == nil || strings.Contains(err.Error(), "snode_") {
		t.Errorf("join against an unreachable TLS side = %v, want an error without the credential", err)
	}
	if st, _, _ := agentrun.Load(dir); st.Server != "http://192.0.2.10:8089" {
		t.Errorf("state = %+v; want it unchanged", st)
	}
}

// The install script run again while `run` still speaks plain HTTP: the
// mover takes the state `join` saved, with the CA behind the command's
// pin, and never fetches one over plain HTTP to replace it.
func TestMove_TakesTheStateJoinMoved(t *testing.T) {
	p := newMovePlane(t)
	dir, st, plain := p.joinedOverPlain(t)
	m := newMoving(dir, st, "snode_secret", plain, t.Logf)
	pinned := agentrun.State{NodeID: "node-7", Name: "worker-1", Server: p.tls.URL, CA: caOf(p.tls)}
	if err := agentrun.Save(dir, pinned, "snode_secret"); err != nil {
		t.Fatal(err)
	}
	if err := m.try(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := m.Heartbeat(context.Background(), "node-7", client.Heartbeat{AgentVersion: "0.34.0"}); err != nil {
		t.Fatal(err)
	}
	for _, call := range p.seen() {
		if strings.HasPrefix(call, "plain ") {
			t.Errorf("%q: the mover asked over plain HTTP though `join` had moved the state", call)
		}
	}
	if got := p.seen(); len(got) != 1 || got[0] != "tls /v1/agent/nodes/node-7/heartbeat snode_secret" {
		t.Errorf("calls = %q, want the heartbeat over TLS", got)
	}
	if got, _, _ := agentrun.Load(dir); got.Server != p.tls.URL || string(got.CA) != string(caOf(p.tls)) {
		t.Errorf("state = %+v; want join's", got)
	}
}

// Plain HTTP closed while this agent was away: it says what to run.
func TestMove_PlainHTTPClosedSaysWhatToRun(t *testing.T) {
	p := newMovePlane(t)
	p.answer = func() (int, any) {
		return http.StatusForbidden, map[string]string{"title": "TLS required", "detail": "the agent channel no longer serves plain HTTP"}
	}
	dir, st, plain := p.joinedOverPlain(t)
	m := newMoving(dir, st, "snode_secret", plain, t.Logf)
	err := m.try(context.Background())
	if err == nil || !strings.Contains(err.Error(), "no longer serves plain HTTP") || !strings.Contains(err.Error(), "new invitation") {
		t.Errorf("try = %v; want it to name the new invitation's command", err)
	}
	if got, _, _ := agentrun.Load(dir); got.Server != p.plain.URL {
		t.Errorf("state = %+v; want it unchanged", got)
	}
}
