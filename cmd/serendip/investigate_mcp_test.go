package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/serendip-infra/serendip-infra/api/catalog"
)

// runAPI stands in for serendipd's run routes: a claim answers a run
// token, and every request's credential is recorded by path.
type runAPI struct {
	mu   sync.Mutex
	auth []string // "METHOD path credential"
}

func (f *runAPI) serve(w http.ResponseWriter, r *http.Request) {
	io.Copy(io.Discard, r.Body)
	f.mu.Lock()
	f.auth = append(f.auth, r.Method+" "+r.URL.Path+" "+strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case strings.HasSuffix(r.URL.Path, "/claim"):
		w.Write([]byte(`{"runToken":"srun_secret","leaseExpiresAt":"2026-12-01T10:00:00Z","incident":{"metadata":{"id":"i1"}}}`))
	case strings.HasSuffix(r.URL.Path, "/submit"):
		w.Write([]byte(`{"status":{"state":"succeeded"}}`))
	default:
		w.Write([]byte(`{"metadata":{"id":"i1"}}`))
	}
}

func (f *runAPI) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.auth...)
}

// fakeRunWorld is a world whose API is a runAPI.
func fakeRunWorld(t *testing.T) (*world, *runAPI) {
	w := newWorld(t)
	f := &runAPI{}
	w.api = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(w.api.Close)
	return w, f
}

// serendip mcp --investigate lists only the tool set and the run tools;
// before a claim it reads with the person's delegated token, after one
// with the run token, which the model never sees; a submit ends the run.
func TestMCPInvestigateMode(t *testing.T) {
	w, f := fakeRunWorld(t)
	w.signIn(t)
	r, got := w.session(t, nil, []string{"--investigate"},
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{`+meta+`}}`,
		call(2, "incidents_get", `{"id":"i1"}`),
		call(3, "investigation_claim", `{"id":"i1","iid":"v1"}`),
		call(4, "incidents_get", `{"id":"i1"}`),
		call(5, "investigation_submit", `{"id":"i1","iid":"v1","report":{"summary":"s"}}`),
		call(6, "incidents_get", `{"id":"i1"}`),
	)
	if r.code != exitOK || len(got) != 6 {
		t.Fatalf("serendip mcp --investigate: %d %v %s", r.code, got, r.stderr)
	}
	tools := got[1]["result"].(map[string]any)["tools"].([]any)
	if want := len(catalog.InvestigationTools()) + 3; len(tools) != want {
		t.Errorf("%d tools listed, want %d", len(tools), want)
	}
	text, isErr := toolText(t, got[3])
	if isErr || strings.Contains(text, "srun_") || !strings.Contains(text, "leaseExpiresAt") {
		t.Errorf("claim answer: %v %q", isErr, text)
	}
	calls := f.calls()
	if len(calls) != 5 {
		t.Fatalf("calls %v", calls)
	}
	cred := func(i int) string { return calls[i][strings.LastIndex(calls[i], " ")+1:] }
	if c := cred(0); c == "srun_secret" || c == "" {
		t.Errorf("read before the claim used %q, want the delegated token", c)
	}
	for _, i := range []int{2, 3} {
		if cred(i) != "srun_secret" {
			t.Errorf("after the claim, %s", calls[i])
		}
	}
	if c := cred(4); c == "srun_secret" || c != cred(0) {
		t.Errorf("after the submit, %s", calls[4])
	}
}

// With --run-token-stdin the watcher's token is used from the start,
// without a sign-in, and it comes only from standard input.
func TestMCPRunTokenStdin(t *testing.T) {
	w, f := fakeRunWorld(t)
	r, got := w.sessionAfter(t, nil, []string{"--investigate", "--run-token-stdin"}, "srun_fromwatcher",
		call(1, "incidents_get", `{"id":"i1"}`))
	if r.code != exitOK || len(got) != 1 {
		t.Fatalf("%d %v %s", r.code, got, r.stderr)
	}
	if c := f.calls(); len(c) != 1 || !strings.HasSuffix(c[0], " srun_fromwatcher") {
		t.Errorf("calls %v", c)
	}
	if r := w.cli(nil, "", "mcp", "--run-token-stdin"); r.code != exitUsage {
		t.Errorf("--run-token-stdin without --investigate: %d", r.code)
	}
	r, _ = w.sessionAfter(t, nil, []string{"--investigate", "--run-token-stdin"}, "not-a-token", call(1, "incidents_get", `{"id":"i1"}`))
	if r.code != exitUsage || !strings.Contains(r.stderr, "isn't a run token") {
		t.Errorf("a bad token line: %d %s", r.code, r.stderr)
	}
}

// --auto-start (the plugin's autoStart option) offers the start before a
// claim, sent with the person's delegated token, and refuses it while a
// claimed run is live; after the submit it works again. The flag's value
// form takes the plugin's option, and an unexpanded placeholder is off.
func TestMCPAutoStart(t *testing.T) {
	w, f := fakeRunWorld(t)
	w.signIn(t)
	r, got := w.session(t, nil, []string{"--investigate", "--auto-start=true"},
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{`+meta+`}}`,
		call(2, "incidents_investigations_start", `{"id":"i1"}`),
		call(3, "investigation_claim", `{"id":"i1","iid":"v1"}`),
		call(4, "incidents_investigations_start", `{"id":"i1"}`),
		call(5, "investigation_submit", `{"id":"i1","iid":"v1","report":{"summary":"s"}}`),
		call(6, "incidents_investigations_start", `{"id":"i1"}`),
	)
	if r.code != exitOK || len(got) != 6 {
		t.Fatalf("serendip mcp --investigate --auto-start: %d %v %s", r.code, got, r.stderr)
	}
	tools := got[1]["result"].(map[string]any)["tools"].([]any)
	if want := len(catalog.InvestigationTools()) + 4; len(tools) != want {
		t.Errorf("%d tools listed, want %d", len(tools), want)
	}
	if _, isErr := toolText(t, got[2]); isErr {
		t.Error("start before a claim refused")
	}
	if text, isErr := toolText(t, got[4]); !isErr || !strings.Contains(text, "already runs") {
		t.Errorf("start during a run: %v %q", isErr, text)
	}
	if _, isErr := toolText(t, got[6]); isErr {
		t.Error("start after the submit refused")
	}
	calls := f.calls()
	if len(calls) != 4 {
		t.Fatalf("calls %v", calls)
	}
	for _, i := range []int{0, 3} {
		if !strings.HasPrefix(calls[i], "POST /v1/incidents/i1/investigations ") || strings.HasSuffix(calls[i], " srun_secret") {
			t.Errorf("start sent %s", calls[i])
		}
	}

	for _, c := range []struct {
		args []string
		on   bool
		ok   bool
	}{
		{[]string{"--investigate", "--auto-start"}, true, true},
		{[]string{"--investigate", "--auto-start=false"}, false, true},
		{[]string{"--investigate", "--auto-start=${user_config.autoStart}"}, false, true},
		{[]string{"--investigate", "--auto-start="}, false, true},
		{[]string{"--investigate", "--auto-start=maybe"}, false, false},
		{[]string{"--auto-start"}, false, false},
		{[]string{"--investigate", "--run-token-stdin", "--auto-start"}, false, false},
	} {
		o, err := parseMCPArgs(c.args)
		if (err == nil) != c.ok || (c.ok && o.autoStart != c.on) {
			t.Errorf("%v: autoStart %v, %v", c.args, o.autoStart, err)
		}
	}
}
