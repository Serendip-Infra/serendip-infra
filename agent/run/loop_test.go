package run

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/serendip-infra/serendip-infra/agent/client"
)

const (
	testNode = "node-1"
	testCred = "snode_test"
)

// fakePlane is a control plane's agent channel, as far as the loop uses
// it: it records every request body.
type fakePlane struct {
	t *testing.T

	mu         sync.Mutex
	ops        []client.Operation
	tokens     map[string]string // opID -> join token in its claim
	notReady   map[string]bool   // opID -> claim answers 409
	bodies     []string          // every request body, for the secret check
	heartbeats []client.Heartbeat
	reports    int
	progress   map[string][]string
	results    map[string]client.Result
	// resultFails answers the next n result posts with this status.
	resultFails   int
	resultStatus  int
	unauthorized  atomic.Bool
	resultsPosted int
}

func newFakePlane(t *testing.T) (*fakePlane, *httptest.Server) {
	f := &fakePlane{t: t, tokens: map[string]string{}, notReady: map[string]bool{},
		progress: map[string][]string{}, results: map[string]client.Result{}}
	mux := http.NewServeMux()
	prefix := "/v1/agent/nodes/" + testNode + "/"
	mux.HandleFunc("POST "+prefix+"heartbeat", func(w http.ResponseWriter, r *http.Request) {
		var hb client.Heartbeat
		f.decode(r, &hb)
		f.mu.Lock()
		f.heartbeats = append(f.heartbeats, hb)
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST "+prefix+"report", func(w http.ResponseWriter, r *http.Request) {
		f.decode(r, &struct{}{})
		f.mu.Lock()
		f.reports++
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET "+prefix+"operations", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		out := []client.Operation{}
		for _, op := range f.ops {
			if op.Status.Phase == client.PhasePending || op.Status.Phase == client.PhaseClaimed {
				out = append(out, op)
			}
		}
		_ = json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("POST "+prefix+"operations/{op}/claim", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		id := r.PathValue("op")
		if f.notReady[id] {
			problem(w, http.StatusConflict, "no join token is held for this operation")
			return
		}
		op := f.find(id)
		if op == nil || op.Status.Phase != client.PhasePending {
			problem(w, http.StatusConflict, "not Pending")
			return
		}
		op.Status.Phase = client.PhaseClaimed
		_ = json.NewEncoder(w).Encode(client.Claimed{Operation: *op, JoinToken: f.tokens[id]})
	})
	mux.HandleFunc("POST "+prefix+"operations/{op}/progress", func(w http.ResponseWriter, r *http.Request) {
		var p struct{ Message string }
		f.decode(r, &p)
		f.mu.Lock()
		f.progress[r.PathValue("op")] = append(f.progress[r.PathValue("op")], p.Message)
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST "+prefix+"operations/{op}/result", func(w http.ResponseWriter, r *http.Request) {
		var res client.Result
		f.decode(r, &res)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.resultsPosted++
		if f.resultFails > 0 {
			f.resultFails--
			if f.resultStatus == http.StatusConflict {
				// The server's 409: the result was recorded by an earlier
				// post whose answer was lost.
				if op := f.find(r.PathValue("op")); op != nil {
					op.Status.Phase = res.Phase
				}
			}
			problem(w, f.resultStatus, "refused")
			return
		}
		op := f.find(r.PathValue("op"))
		if op == nil || op.Status.Phase != client.PhaseClaimed {
			problem(w, http.StatusConflict, "the operation is Succeeded, not Claimed")
			return
		}
		op.Status.Phase = res.Phase
		f.results[op.Metadata.ID] = res
		w.WriteHeader(http.StatusNoContent)
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testCred || f.unauthorized.Load() {
			problem(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakePlane) decode(r *http.Request, v any) {
	raw, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.bodies = append(f.bodies, string(raw))
	f.mu.Unlock()
	if err := json.Unmarshal(raw, v); err != nil {
		f.t.Errorf("decode %s: %v", r.URL.Path, err)
	}
}

// find needs f.mu held.
func (f *fakePlane) find(id string) *client.Operation {
	for i := range f.ops {
		if f.ops[i].Metadata.ID == id {
			return &f.ops[i]
		}
	}
	return nil
}

func (f *fakePlane) add(id, typ, phase string) {
	var op client.Operation
	op.Metadata.ID, op.Spec.Type, op.Status.Phase = id, typ, phase
	f.mu.Lock()
	f.ops = append(f.ops, op)
	f.mu.Unlock()
}

func (f *fakePlane) result(id string) (client.Result, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.results[id]
	return r, ok
}

func problem(w http.ResponseWriter, code int, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"title": http.StatusText(code), "detail": detail})
}

// fakeExec records what it was asked to do.
type fakeExec struct {
	mu       sync.Mutex
	runs     []string
	verifies []string
	run      func(op client.Operation, s *Session) (Outcome, error)
	verify   func(op client.Operation, s *Session) (Outcome, error)
}

func (e *fakeExec) Run(_ context.Context, op client.Operation, s *Session) (Outcome, error) {
	e.mu.Lock()
	e.runs = append(e.runs, op.Metadata.ID)
	e.mu.Unlock()
	if e.run != nil {
		return e.run(op, s)
	}
	s.Progress("working")
	return Outcome{Result: map[string]string{"clusterVersion": "v1.36.4+k3s1"}}, nil
}

func (e *fakeExec) Verify(_ context.Context, op client.Operation, s *Session) (Outcome, error) {
	e.mu.Lock()
	e.verifies = append(e.verifies, op.Metadata.ID)
	e.mu.Unlock()
	if e.verify != nil {
		return e.verify(op, s)
	}
	return Outcome{}, ErrNotDone
}

func (e *fakeExec) calls() (runs, verifies []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.runs...), append([]string(nil), e.verifies...)
}

// start runs the loop until stop is called; its error comes on the channel.
func start(t *testing.T, srv *httptest.Server, exec Executor, machine func(context.Context) client.Report, logs *logBuf) (stop func(), done <-chan error) {
	t.Helper()
	return startWith(t, srv, exec, machine, logs, func(*Config) {})
}

func startWith(t *testing.T, srv *httptest.Server, exec Executor, machine func(context.Context) client.Report, logs *logBuf, change func(*Config)) (stop func(), done <-chan error) {
	t.Helper()
	if machine == nil {
		machine = func(context.Context) client.Report { return client.Report{Hostname: "n1"} }
	}
	api, err := client.NewAgent(srv.URL, testCred, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{NodeID: testNode, API: api, Executor: exec,
		Version: "v0.1.0", Machine: machine, Hardware: &client.Hardware{CPUCores: 4}, HeartbeatEvery: 20 * time.Millisecond,
		BusyPoll: 10 * time.Millisecond, IdlePoll: 15 * time.Millisecond, ProgressEvery: time.Millisecond,
		StopGrace: 5 * time.Second, FinishFor: 5 * time.Second, Logf: logs.printf}
	change(&cfg)
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan error, 1)
	go func() { ch <- Run(ctx, cfg) }()
	return cancel, ch
}

type logBuf struct {
	mu    sync.Mutex
	lines []string
}

func (l *logBuf) printf(format string, args ...any) {
	l.mu.Lock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
	l.mu.Unlock()
}

func (l *logBuf) all() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func stopped(t *testing.T, stop func(), done <-chan error) error {
	t.Helper()
	stop()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("the loop didn't stop")
		return nil
	}
}

func TestRun_HeartbeatsCarryTheReportOnlyWhenItChanged(t *testing.T) {
	f, srv := newFakePlane(t)
	var host atomic.Value
	host.Store("n1")
	machine := func(context.Context) client.Report { return client.Report{Hostname: host.Load().(string)} }
	stop, done := start(t, srv, &fakeExec{}, machine, &logBuf{})

	eventually(t, "three heartbeats", func() bool { f.mu.Lock(); defer f.mu.Unlock(); return len(f.heartbeats) >= 3 })
	host.Store("n1-renamed")
	eventually(t, "the changed report", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, hb := range f.heartbeats {
			if hb.Report != nil {
				return true
			}
		}
		return false
	})
	n := func() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.heartbeats) }()
	eventually(t, "two more heartbeats", func() bool { f.mu.Lock(); defer f.mu.Unlock(); return len(f.heartbeats) >= n+2 })
	if err := stopped(t, stop, done); err != nil {
		t.Fatalf("Run = %v, want nil after a stop", err)
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if f.reports != 1 {
		t.Errorf("reports at start = %d, want 1", f.reports)
	}
	withReport := 0
	for _, hb := range f.heartbeats {
		if hb.AgentVersion != "v0.1.0" {
			t.Errorf("heartbeat version = %q", hb.AgentVersion)
		}
		if hb.Report != nil {
			withReport++
			if hb.Report.Hostname != "n1-renamed" || hb.Report.AgentVersion != "v0.1.0" {
				t.Errorf("heartbeat report = %+v", *hb.Report)
			}
		}
	}
	if withReport != 1 {
		t.Errorf("heartbeats with a report = %d of %d, want 1 (only the change)", withReport, len(f.heartbeats))
	}
}

func TestRun_ClaimsRunsAndReportsAnOperation(t *testing.T) {
	f, srv := newFakePlane(t)
	f.add("op-1", "adopt", client.PhasePending)
	exec := &fakeExec{}
	stop, done := start(t, srv, exec, nil, &logBuf{})
	eventually(t, "the result", func() bool { _, ok := f.result("op-1"); return ok })
	_ = stopped(t, stop, done)

	res, _ := f.result("op-1")
	if res.Phase != client.PhaseSucceeded || res.Result["clusterVersion"] != "v1.36.4+k3s1" {
		t.Errorf("result = %+v", res)
	}
	if runs, verifies := exec.calls(); len(runs) != 1 || len(verifies) != 0 {
		t.Errorf("runs %v, verifies %v; want one run", runs, verifies)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if got := f.progress["op-1"]; len(got) != 1 || got[0] != "working" {
		t.Errorf("progress = %q", got)
	}
}

func TestRun_AFailedOperationSaysWhy(t *testing.T) {
	f, srv := newFakePlane(t)
	f.add("op-1", "leave", client.PhasePending)
	exec := &fakeExec{run: func(client.Operation, *Session) (Outcome, error) {
		return Outcome{}, errors.New("the uninstall script\nexited 1")
	}}
	stop, done := start(t, srv, exec, nil, &logBuf{})
	eventually(t, "the result", func() bool { _, ok := f.result("op-1"); return ok })
	_ = stopped(t, stop, done)
	res, _ := f.result("op-1")
	if res.Phase != client.PhaseFailed || res.Error != "the uninstall script | exited 1" {
		t.Errorf("result = %+v, want Failed on one line", res)
	}
}

func TestRun_UnauthorizedStopsTheLoop(t *testing.T) {
	f, srv := newFakePlane(t)
	f.unauthorized.Store(true)
	logs := &logBuf{}
	_, done := start(t, srv, &fakeExec{}, nil, logs)
	select {
	case err := <-done:
		if !errors.Is(err, ErrRevoked) {
			t.Fatalf("Run = %v, want ErrRevoked", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a 401 didn't stop the loop")
	}
}

func TestRun_UnauthorizedMidOperationStops(t *testing.T) {
	f, srv := newFakePlane(t)
	f.add("op-1", "adopt", client.PhasePending)
	exec := &fakeExec{run: func(_ client.Operation, s *Session) (Outcome, error) {
		f.unauthorized.Store(true)
		s.Progress("half way")
		return Outcome{}, nil
	}}
	_, done := start(t, srv, exec, nil, &logBuf{})
	select {
	case err := <-done:
		if !errors.Is(err, ErrRevoked) {
			t.Fatalf("Run = %v, want ErrRevoked", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a 401 didn't stop the loop")
	}
	if _, ok := f.result("op-1"); ok {
		t.Error("a result was recorded after the credential was refused")
	}
}

func TestRun_AClaimedOperationIsVerifiedNotRerun(t *testing.T) {
	f, srv := newFakePlane(t)
	f.add("done-1", "adopt", client.PhaseClaimed)          // finished before the crash
	f.add("half-1", "restartCluster", client.PhaseClaimed) // didn't
	exec := &fakeExec{verify: func(op client.Operation, _ *Session) (Outcome, error) {
		if op.Metadata.ID == "done-1" {
			return Outcome{Result: map[string]string{"datastore": "embedded"}}, nil
		}
		return Outcome{}, ErrNotDone
	}}
	stop, done := start(t, srv, exec, nil, &logBuf{})
	eventually(t, "both results", func() bool {
		_, a := f.result("done-1")
		_, b := f.result("half-1")
		return a && b
	})
	_ = stopped(t, stop, done)

	if runs, verifies := exec.calls(); len(runs) != 0 || len(verifies) != 2 {
		t.Errorf("runs %v, verifies %v; want two verifications and no run", runs, verifies)
	}
	if res, _ := f.result("done-1"); res.Phase != client.PhaseSucceeded || res.Result["datastore"] != "embedded" {
		t.Errorf("done-1 = %+v", res)
	}
	if res, _ := f.result("half-1"); res.Phase != client.PhaseFailed || !strings.Contains(res.Error, "not re-run") {
		t.Errorf("half-1 = %+v, want Failed, not re-run", res)
	}
}

// RP-179: a Claimed join whose claim answer (and so its token) was lost is
// reported Failed and never run.
func TestRun_AClaimedJoinWithoutItsTokenFails(t *testing.T) {
	f, srv := newFakePlane(t)
	f.add("join-1", "joinWorker", client.PhaseClaimed)
	ran := false
	exec := Ops{"joinWorker": {
		Run: func(context.Context, client.Operation, *Session) (Outcome, error) {
			ran = true
			return Outcome{}, nil
		},
		Verify: func(_ context.Context, _ client.Operation, s *Session) (Outcome, error) {
			if s.JoinToken != "" {
				t.Errorf("a verification got a token")
			}
			return Outcome{}, ErrNotDone // the machine isn't in the cluster
		},
	}}
	stop, done := start(t, srv, exec, nil, &logBuf{})
	eventually(t, "the result", func() bool { _, ok := f.result("join-1"); return ok })
	_ = stopped(t, stop, done)
	if ran {
		t.Error("the join ran without its token")
	}
	res, _ := f.result("join-1")
	if res.Phase != client.PhaseFailed || !strings.Contains(res.Error, "join token was lost") {
		t.Errorf("result = %+v", res)
	}
}

func TestRun_NoTokenInProgressResultOrError(t *testing.T) {
	const claimToken = "K10claimtoken::server:abc"
	const madeToken = "K10madetoken.xyz"
	f, srv := newFakePlane(t)
	f.add("join-1", "joinWorker", client.PhasePending)
	f.add("issue-1", "issueJoinToken", client.PhasePending)
	f.add("fail-1", "joinServer", client.PhasePending)
	f.mu.Lock()
	f.tokens["join-1"], f.tokens["fail-1"] = claimToken, claimToken
	f.mu.Unlock()

	exec := Ops{
		"joinWorker": {Run: func(_ context.Context, _ client.Operation, s *Session) (Outcome, error) {
			if s.JoinToken != claimToken {
				t.Errorf("join token = %q", s.JoinToken)
			}
			s.Progress("running the installer with K3S_TOKEN=" + s.JoinToken)
			return Outcome{Result: map[string]string{"clusterName": "c " + s.JoinToken}}, nil
		}},
		"joinServer": {Run: func(_ context.Context, _ client.Operation, s *Session) (Outcome, error) {
			return Outcome{}, fmt.Errorf("installer said: bad token %s", s.JoinToken)
		}},
		"issueJoinToken": {Run: func(_ context.Context, _ client.Operation, s *Session) (Outcome, error) {
			s.Secret(madeToken)
			s.Progress("made " + madeToken)
			return Outcome{JoinToken: madeToken}, nil
		}},
	}
	logs := &logBuf{}
	stop, done := start(t, srv, exec, nil, logs)
	eventually(t, "three results", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.results) == 3
	})
	_ = stopped(t, stop, done)

	f.mu.Lock()
	defer f.mu.Unlock()
	for _, body := range f.bodies {
		if strings.Contains(body, claimToken) {
			t.Errorf("a request quotes the claim's token: %s", body)
		}
		if strings.Contains(body, madeToken) && !strings.Contains(body, `"joinToken":"`+madeToken+`"`) {
			t.Errorf("a request quotes the made token outside its hand-over: %s", body)
		}
	}
	if got := f.results["issue-1"]; got.JoinToken != madeToken || got.Phase != client.PhaseSucceeded {
		t.Errorf("issue-1 = %+v, want the token handed over", got)
	}
	if got := f.results["fail-1"]; got.Phase != client.PhaseFailed || !strings.Contains(got.Error, "[redacted]") {
		t.Errorf("fail-1 = %+v", got)
	}
	if strings.Contains(logs.all(), claimToken) || strings.Contains(logs.all(), madeToken) {
		t.Errorf("the log quotes a token:\n%s", logs.all())
	}
}

func TestRun_AConflictOnTheResultIsAlreadyRecorded(t *testing.T) {
	f, srv := newFakePlane(t)
	f.add("op-1", "adopt", client.PhasePending)
	f.resultFails, f.resultStatus = 1, http.StatusConflict
	logs := &logBuf{}
	stop, done := start(t, srv, &fakeExec{}, nil, logs)
	eventually(t, "the log line", func() bool { return strings.Contains(logs.all(), "already recorded") })
	time.Sleep(50 * time.Millisecond)
	_ = stopped(t, stop, done)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.resultsPosted != 1 {
		t.Errorf("results posted = %d, want 1 (a 409 isn't retried)", f.resultsPosted)
	}
}

func TestRun_AnUnavailableResultIsRetried(t *testing.T) {
	f, srv := newFakePlane(t)
	f.add("op-1", "adopt", client.PhasePending)
	f.resultFails, f.resultStatus = 2, http.StatusServiceUnavailable
	stop, done := start(t, srv, &fakeExec{}, nil, &logBuf{})
	eventually(t, "the result", func() bool { _, ok := f.result("op-1"); return ok })
	_ = stopped(t, stop, done)
	if res, _ := f.result("op-1"); res.Phase != client.PhaseSucceeded {
		t.Errorf("result = %+v", res)
	}
}

func TestRun_AnOperationNotReadyDoesntBlockTheNext(t *testing.T) {
	f, srv := newFakePlane(t)
	f.add("join-1", "joinWorker", client.PhasePending)
	f.add("op-2", "adopt", client.PhasePending)
	f.mu.Lock()
	f.notReady["join-1"] = true
	f.mu.Unlock()
	exec := &fakeExec{}
	stop, done := start(t, srv, exec, nil, &logBuf{})
	eventually(t, "op-2's result", func() bool { _, ok := f.result("op-2"); return ok })
	_ = stopped(t, stop, done)
	if runs, _ := exec.calls(); len(runs) != 1 || runs[0] != "op-2" {
		t.Errorf("runs = %v, want op-2 only", runs)
	}
}

func TestOps_AnUnknownTypeFails(t *testing.T) {
	f, srv := newFakePlane(t)
	f.add("op-1", "convertDatastore", client.PhasePending)
	f.add("op-2", "backupDatastore", client.PhaseClaimed)
	stop, done := start(t, srv, Ops{}, nil, &logBuf{})
	eventually(t, "both results", func() bool {
		_, a := f.result("op-1")
		_, b := f.result("op-2")
		return a && b
	})
	_ = stopped(t, stop, done)
	for _, id := range []string{"op-1", "op-2"} {
		if res, _ := f.result(id); res.Phase != client.PhaseFailed || !strings.Contains(res.Error, "can't run") {
			t.Errorf("%s = %+v", id, res)
		}
	}
}

func TestRun_WithoutHardwareTheFirstReportIsAHeartbeat(t *testing.T) {
	f, srv := newFakePlane(t)
	stop, done := startWith(t, srv, &fakeExec{}, nil, &logBuf{}, func(c *Config) { c.Hardware = nil })
	eventually(t, "two heartbeats", func() bool { f.mu.Lock(); defer f.mu.Unlock(); return len(f.heartbeats) >= 2 })
	_ = stopped(t, stop, done)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.reports != 0 {
		t.Errorf("reports = %d: an unmeasured machine would zero the stored hardware", f.reports)
	}
	if f.heartbeats[0].Report == nil || f.heartbeats[1].Report != nil {
		t.Errorf("the first heartbeat carries the report, the second doesn't: %+v", f.heartbeats[:2])
	}
}

func TestRun_OneUnauthorizedAnswerDoesntStop(t *testing.T) {
	f, srv := newFakePlane(t)
	var calls atomic.Int32
	inner := srv.Config.Handler
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 2 {
			problem(w, http.StatusUnauthorized, "a proxy's hiccup")
			return
		}
		inner.ServeHTTP(w, r)
	})
	stop, done := start(t, srv, &fakeExec{}, nil, &logBuf{})
	eventually(t, "heartbeats after the 401", func() bool { f.mu.Lock(); defer f.mu.Unlock(); return len(f.heartbeats) >= 4 })
	if err := stopped(t, stop, done); err != nil {
		t.Errorf("Run = %v, want nil: one 401 isn't a revocation", err)
	}
}

func TestRun_AStopLetsTheRunningOperationFinish(t *testing.T) {
	f, srv := newFakePlane(t)
	f.add("op-1", "leave", client.PhasePending)
	started, release := make(chan struct{}), make(chan struct{})
	exec := &fakeExec{run: func(_ client.Operation, s *Session) (Outcome, error) {
		close(started)
		<-release
		s.Progress("removed the service")
		return Outcome{Result: map[string]string{"leftovers": "none"}}, nil
	}}
	stop, done := start(t, srv, exec, nil, &logBuf{})
	<-started
	stop() // SIGTERM while the host is being changed
	time.Sleep(30 * time.Millisecond)
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the loop didn't stop")
	}
	if res, ok := f.result("op-1"); !ok || res.Phase != client.PhaseSucceeded {
		t.Errorf("result = %+v, %v; want it finished and reported despite the stop", res, ok)
	}
}

func TestRun_AStopPastItsGraceLeavesTheOperationClaimed(t *testing.T) {
	f, srv := newFakePlane(t)
	f.add("op-1", "leave", client.PhasePending)
	started := make(chan struct{})
	stop, done := startWith(t, srv, &ctxExec{fakeExec: &fakeExec{}, started: started}, nil, &logBuf{}, func(c *Config) { c.StopGrace = 20 * time.Millisecond })
	<-started
	_ = stopped(t, stop, done)
	if _, ok := f.result("op-1"); ok {
		t.Error("an operation cut short was reported")
	}
}

// ctxExec runs until its context ends.
type ctxExec struct {
	*fakeExec
	started chan struct{}
}

func (e *ctxExec) Run(ctx context.Context, _ client.Operation, _ *Session) (Outcome, error) {
	close(e.started)
	<-ctx.Done()
	return Outcome{}, ctx.Err()
}

func TestRun_LongTextIsClipped(t *testing.T) {
	f, srv := newFakePlane(t)
	f.add("op-1", "leave", client.PhasePending)
	long := strings.Repeat("é", 2000) // 4000 bytes
	exec := &fakeExec{run: func(_ client.Operation, s *Session) (Outcome, error) {
		s.Progress(long)
		return Outcome{}, errors.New(long)
	}}
	stop, done := start(t, srv, exec, nil, &logBuf{})
	eventually(t, "the result", func() bool { _, ok := f.result("op-1"); return ok })
	_ = stopped(t, stop, done)
	res, _ := f.result("op-1")
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, v := range append(f.progress["op-1"], res.Error) {
		if len(v) > maxOpText || !utf8.ValidString(v) {
			t.Errorf("a %d-byte text was sent (valid UTF-8: %v)", len(v), utf8.ValidString(v))
		}
	}
}

func TestRun_ARefusedResultIsReplacedByAFailure(t *testing.T) {
	f, srv := newFakePlane(t)
	f.add("op-1", "adopt", client.PhasePending)
	f.resultFails, f.resultStatus = 1, http.StatusBadRequest
	stop, done := start(t, srv, &fakeExec{}, nil, &logBuf{})
	eventually(t, "the result", func() bool { _, ok := f.result("op-1"); return ok })
	_ = stopped(t, stop, done)
	if res, _ := f.result("op-1"); res.Phase != client.PhaseFailed || res.Error != refusedResult {
		t.Errorf("result = %+v", res)
	}
}

// A join verified done after a crash succeeds: it ran before the crash.
// It's still never run again.
func TestRun_AJoinVerifiedDoneSucceeds(t *testing.T) {
	f, srv := newFakePlane(t)
	f.add("join-1", "joinWorker", client.PhaseClaimed)
	exec := &fakeExec{verify: func(client.Operation, *Session) (Outcome, error) {
		return Outcome{Result: map[string]string{"clusterVersion": "v1.36.4+k3s1"}}, nil
	}}
	stop, done := start(t, srv, exec, nil, &logBuf{})
	eventually(t, "the result", func() bool { _, ok := f.result("join-1"); return ok })
	_ = stopped(t, stop, done)
	if runs, _ := exec.calls(); len(runs) != 0 {
		t.Errorf("runs = %v", runs)
	}
	if res, _ := f.result("join-1"); res.Phase != client.PhaseSucceeded {
		t.Errorf("result = %+v", res)
	}
}

func TestTruncate(t *testing.T) {
	for _, c := range []struct {
		in   string
		n    int
		want string
	}{{"abc", 5, "abc"}, {"abcdef", 3, "abc"}, {"aé", 2, "a"}, {"a\xffb", 10, "a?b"}} {
		if got := truncate(c.in, c.n); got != c.want {
			t.Errorf("truncate(%q, %d) = %q, want %q", c.in, c.n, got, c.want)
		}
	}
}
