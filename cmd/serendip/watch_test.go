package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/api/catalog"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/mcp"
)

// TestMain lets the test binary stand in for claude (when started under
// that name) and for serendip itself (when Claude Code, here the fake,
// starts serendip mcp --relay).
func TestMain(m *testing.M) {
	if strings.HasPrefix(strings.ToLower(filepath.Base(os.Args[0])), "claude") {
		os.Exit(fakeClaude())
	}
	if len(os.Args) > 1 && os.Args[1] == "mcp" {
		os.Exit(run(context.Background(), os.Args[1:], os.Getenv, os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

const (
	invToken  = "srun_investigationTOKENvalue"
	turnToken = "srun_turnTOKENvalue"
)

// fakeRecord is what the fake claude saw of one start.
type fakeRecord struct {
	Args      []string `json:"args"`
	APIKey    bool     `json:"apiKey"`
	Relay     bool     `json:"relay"`
	Prompt    string   `json:"prompt"`
	ClaimText string   `json:"claimText"`
	ReadText  string   `json:"readText"`
}

// fakeClaude acts as Claude Code by FAKE_CLAUDE_MODE: it answers
// --version and --help, and in a run starts the MCP server from
// --mcp-config, as Claude Code does, and uses its tools.
func fakeClaude() int {
	args := os.Args[1:]
	mode := os.Getenv("FAKE_CLAUDE_MODE")
	switch {
	case slices.Contains(args, "--version"):
		if mode == "old" {
			fmt.Println("1.0.3 (Claude Code)")
		} else {
			fmt.Println("2.1.333 (Claude Code)")
		}
		return 0
	case slices.Contains(args, "--help"):
		flags := slices.Clone(claudeFlags)
		if mode == "renamed" {
			flags = slices.DeleteFunc(flags, func(f string) bool { return f == "--permission-prompts" })
		}
		fmt.Println("Usage: claude [options]\n  " + strings.Join(flags, "\n  "))
		return 0
	}
	rec := fakeRecord{Args: args, APIKey: os.Getenv("ANTHROPIC_API_KEY") != "", Relay: os.Getenv(relayEnv) != ""}
	defer func() {
		b, _ := json.Marshal(rec)
		f, err := os.OpenFile(os.Getenv("FAKE_CLAUDE_RECORD"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err == nil {
			f.Write(append(b, '\n'))
			f.Close()
		}
	}()
	emit := func(v any) {
		b, _ := json.Marshal(v)
		os.Stdout.Write(append(b, '\n'))
	}
	prompt, _ := io.ReadAll(os.Stdin)
	rec.Prompt = string(prompt)
	if slices.Contains(args, "--resume") && slices.Contains(args, "gone-session") {
		emit(map[string]any{"type": "result", "subtype": "error_during_execution", "is_error": true, "result": ""})
		fmt.Fprintln(os.Stderr, "No conversation found with session ID: gone-session")
		return 1
	}
	emit(map[string]any{"type": "system", "subtype": "init", "session_id": "s"})
	flag := func(name string) string {
		if i := slices.Index(args, name); i >= 0 && i+1 < len(args) {
			return args[i+1]
		}
		return ""
	}
	switch mode {
	case "planlimit":
		emit(map[string]any{"type": "result", "subtype": "success", "is_error": true, "result": "You've hit your session limit · resets 3pm (UTC)"})
		return 1
	case "crash":
		fmt.Fprintln(os.Stderr, "boom: something broke")
		return 3
	case "nosubmit":
		emit(map[string]any{"type": "result", "subtype": "success", "result": "I looked around."})
		return 0
	}
	c, err := startMCP(flag("--mcp-config"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "fake claude:", err)
		return 4
	}
	defer c.close()
	switch mode {
	case "good":
		f := strings.Fields(rec.Prompt)
		id, iid := f[slices.Index(f, "--incident")+1], f[slices.Index(f, "--investigation")+1]
		rec.ClaimText = c.call("investigation_claim", map[string]any{"id": id, "iid": iid})
		rec.ReadText = c.call("incidents_get", map[string]any{"id": id})
		c.call("investigation_submit", map[string]any{"id": id, "iid": iid, "report": map[string]any{"summary": "the pods crash"}})
		emit(map[string]any{"type": "result", "subtype": "success", "result": "Submitted."})
	case "chat":
		rec.ReadText = c.call("incidents_get", map[string]any{"id": "inc1"})
		delta := func(text, parent string) {
			ev := map[string]any{"type": "stream_event", "event": map[string]any{"type": "content_block_delta",
				"delta": map[string]any{"type": "text_delta", "text": text}}}
			if parent != "" {
				ev["parent_tool_use_id"] = parent
			}
			emit(ev)
		}
		start := func() {
			emit(map[string]any{"type": "stream_event", "event": map[string]any{"type": "message_start"}})
		}
		start()
		delta("Let me check.", "")
		start()
		delta("Pods are ", "")
		delta("a subagent's own words", "toolu_1")
		delta("crash-looping [read 1] [read 9].\n", "")
		delta("Restart them.", "")
		emit(map[string]any{"type": "result", "subtype": "success", "result": "Pods are crash-looping [read 1] [read 9].\nRestart them."})
	case "chataction":
		rec.ReadText = c.call("incidents_get", map[string]any{"id": "inc1"})
		rec.ClaimText = c.call(catalog.AnswerActionToolName, map[string]any{"operation": "deployments_update",
			"args": map[string]any{"id": "d1", "resource": map[string]any{"spec": map[string]any{"component": "c1", "release": "r-good"}}}})
		emit(map[string]any{"type": "stream_event", "event": map[string]any{"type": "message_start"}})
		emit(map[string]any{"type": "stream_event", "event": map[string]any{"type": "content_block_delta",
			"delta": map[string]any{"type": "text_delta", "text": "Roll back to r-good [read 1]; it's attached as action 1."}}})
		emit(map[string]any{"type": "result", "subtype": "success", "result": "Roll back to r-good [read 1]; it's attached as action 1."})
	}
	return 0
}

// mcpClient is the fake claude's side of its MCP server.
type mcpClient struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
	id  int
}

func startMCP(path string) (*mcpClient, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg struct {
		MCPServers map[string]struct {
			Command string            `json:"command"`
			Args    []string          `json:"args"`
			Env     map[string]string `json:"env"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return nil, err
	}
	s, ok := cfg.MCPServers["serendip"]
	if !ok {
		return nil, fmt.Errorf("no serendip server in %s", b)
	}
	cmd := exec.Command(s.Command, s.Args...)
	cmd.Env = os.Environ()
	for k, v := range s.Env {
		cmd.Env = append(cmd.Env, k+"="+os.ExpandEnv(v))
	}
	cmd.Stderr = os.Stderr
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	c := &mcpClient{cmd: cmd, in: in, out: bufio.NewReader(out)}
	c.rpc("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "fake", "version": "1"}})
	c.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	return c, nil
}

func (c *mcpClient) send(v any) {
	b, _ := json.Marshal(v)
	c.in.Write(append(b, '\n'))
}

func (c *mcpClient) rpc(method string, params any) map[string]any {
	c.id++
	c.send(map[string]any{"jsonrpc": "2.0", "id": c.id, "method": method, "params": params})
	for {
		line, err := c.out.ReadBytes('\n')
		if err != nil {
			return nil
		}
		var m map[string]any
		if json.Unmarshal(line, &m) == nil && m["id"] == float64(c.id) {
			return m
		}
	}
}

// call calls a tool, returning its text.
func (c *mcpClient) call(tool string, args map[string]any) string {
	m := c.rpc("tools/call", map[string]any{"name": tool, "arguments": args})
	res, _ := m["result"].(map[string]any)
	content, _ := res["content"].([]any)
	var b strings.Builder
	for _, x := range content {
		if t, ok := x.(map[string]any)["text"].(string); ok {
			b.WriteString(t)
		}
	}
	return b.String()
}

func (c *mcpClient) close() {
	c.in.Close()
	done := make(chan struct{})
	go func() { c.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		c.cmd.Process.Kill()
	}
}

// watchAPI stands in for serendipd's work, claim and run routes.
type watchAPI struct {
	mu       sync.Mutex
	work     []string // JSON work answers still to give
	requests []string // "METHOD path credential body"
	state    string   // the investigation's, after a release or submit
}

func (a *watchAPI) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.requests = append(a.requests, strings.TrimSpace(r.Method+" "+r.URL.Path+" "+strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")+" "+string(body)))
	w.Header().Set("Content-Type", "application/json")
	p := r.URL.Path
	incident := `{"metadata":{"id":"inc1","name":"INC-7"},"spec":{"title":"shop is down"}}`
	switch {
	case p == "/v1/ai/work":
		out := `{"investigations":[],"messages":[]}`
		if len(a.work) > 0 {
			out, a.work = a.work[0], a.work[1:]
		}
		w.Write([]byte(out))
	case strings.HasSuffix(p, "/investigations/v403/claim"):
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`{"detail":"no"}`))
	case strings.HasSuffix(p, "/investigations/v1/claim"):
		a.state = "running"
		w.Write([]byte(`{"runToken":"` + invToken + `","leaseExpiresAt":"2026-12-01T10:00:00Z","purpose":"diagnosis","incident":` + incident + `}`))
	case strings.Contains(p, "/messages/") && strings.HasSuffix(p, "/claim"):
		w.Write([]byte(`{"runToken":"` + turnToken + `","leaseExpiresAt":"2026-12-01T10:00:00Z","incident":` + incident + `,"messages":[` +
			`{"spec":{"role":"user","text":"what broke?"}},{"spec":{"role":"assistant","text":"the database"}},{"spec":{"role":"user","text":"why is it down?"}}]}`))
	case strings.HasSuffix(p, "/release"):
		var b struct{ Reason string }
		json.Unmarshal(body, &b)
		a.state = "failed"
		if b.Reason == "planLimit" {
			a.state = "pending"
		}
		w.Write([]byte(`{}`))
	case strings.HasSuffix(p, "/investigations/v1/submit"):
		a.state = "succeeded"
		w.Write([]byte(`{}`))
	case strings.HasSuffix(p, "/deltas"):
		w.WriteHeader(http.StatusNoContent)
	case p == "/v1/incidents/inc1":
		w.Header().Set("Serendip-Read", "1")
		w.Write([]byte(incident))
	default:
		w.Write([]byte(`{}`))
	}
}

// sent are the requests made, those to the work route left out.
func (a *watchAPI) sent() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(a.requests), func(s string) bool { return strings.HasPrefix(s, "GET /v1/ai/work") })
}

func (a *watchAPI) find(prefix string) []string {
	var out []string
	for _, s := range a.sent() {
		if strings.HasPrefix(s, prefix) {
			out = append(out, s)
		}
	}
	return out
}

// lockedBuffer is a buffer written from several goroutines.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// installFakeClaude puts the test binary on PATH as claude, ahead of any
// real one, and returns the record file it writes.
func installFakeClaude(t *testing.T, mode string) string {
	t.Helper()
	bin := t.TempDir()
	name := "claude"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, name), b, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_CLAUDE_MODE", mode)
	rec := filepath.Join(t.TempDir(), "record.jsonl")
	t.Setenv("FAKE_CLAUDE_RECORD", rec)
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-must-not-pass")
	t.Setenv("SERENDIP_CONFIG_DIR", t.TempDir()) // the relay's own CLI start-up
	return rec
}

func records(t *testing.T, path string) []fakeRecord {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the fake claude never ran: %v", err)
	}
	var out []fakeRecord
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var r fakeRecord
		if err := json.Unmarshal([]byte(l), &r); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

// testWatcher is a watcher of a watchAPI giving work, with the fake claude
// on PATH in mode.
func testWatcher(t *testing.T, mode string, work ...string) (*watcher, *watchAPI, string, *lockedBuffer) {
	t.Helper()
	rec := installFakeClaude(t, mode)
	a := &watchAPI{work: work}
	srv := httptest.NewServer(http.HandlerFunc(a.serve))
	t.Cleanup(srv.Close)
	cl, err := findClaude(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	self, _ := os.Executable()
	dir, work0, err := watcherDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	logs := &lockedBuffer{}
	hc := &http.Client{Timeout: 30 * time.Second}
	w := &watcher{
		api:    &apiClient{server: srv.URL, hc: hc, clientName: "cli", bearer: func(context.Context) (string, error) { return "person-token", nil }},
		poll:   &apiClient{server: srv.URL, hc: longPollClient(hc), clientName: "cli", bearer: func(context.Context) (string, error) { return "person-token", nil }},
		server: srv.URL, hc: hc, claude: cl, o: watchOptions{name: "laptop", scopes: []string{"/"}},
		dir: dir, work: work0, self: self, sessions: &sessionMap{path: filepath.Join(dir, "sessions.json")}, logs: logs,
		renewEvery: time.Minute, runLimit: time.Minute, turnLimit: time.Minute, wait: "0s", limitPause: time.Minute,
	}
	return w, a, rec, logs
}

const invWork = `{"investigations":[{"id":"v1","incidentId":"inc1"}],"messages":[]}`

// A good run: the watcher claims as the person, the fake claude's MCP
// server (through the relay) answers the claim already made and makes
// every call with the run token, and the skill's submit ends the run.
// The token is in no argument, file or environment variable of claude's.
func TestWatchInvestigationSubmits(t *testing.T) {
	w, a, rec, logs := testWatcher(t, "good", invWork)
	if ran, err := w.step(context.Background()); err != nil || !ran {
		t.Fatal(ran, err)
	}
	if c := a.find("POST /v1/incidents/inc1/investigations/v1/claim"); len(c) != 1 || !strings.Contains(c[0], "person-token") || !strings.Contains(c[0], `"runnerType":"watcher"`) || !strings.Contains(c[0], `"name":"laptop"`) {
		t.Errorf("claim %v", c)
	}
	if s := a.find("POST /v1/incidents/inc1/investigations/v1/submit " + invToken); len(s) != 1 {
		t.Errorf("submit with the run token: %v\n%s", a.sent(), logs)
	}
	if g := a.find("GET /v1/incidents/inc1 " + invToken); len(g) != 1 {
		t.Errorf("the read wasn't made with the run token: %v", a.sent())
	}
	if r := a.find("POST /v1/incidents/inc1/investigations/v1/release"); len(r) != 0 || a.state != "succeeded" {
		t.Errorf("released %v, state %s", r, a.state)
	}
	rs := records(t, rec)
	if len(rs) != 1 {
		t.Fatalf("records %v", rs)
	}
	r := rs[0]
	if r.APIKey {
		t.Error("claude's environment had ANTHROPIC_API_KEY")
	}
	if !r.Relay {
		t.Error("claude's environment had no relay variable")
	}
	if !strings.Contains(r.ClaimText, "INC-7") || strings.Contains(r.ClaimText, "srun_") {
		t.Errorf("the claim the model saw: %q", r.ClaimText)
	}
	if !strings.Contains(r.ReadText, "read 1") {
		t.Errorf("the read the model saw: %q", r.ReadText)
	}
	if !strings.HasPrefix(r.Prompt, "/serendip-investigate INC-7 --claimed --incident inc1 --investigation v1") {
		t.Errorf("prompt %q", r.Prompt)
	}
	args := strings.Join(r.Args, " ")
	for _, want := range []string{"-p", "--strict-mcp-config", "--disallowedTools " + watcherDisallowed,
		"--permission-prompts none", "--max-turns 40", "--session-id"} {
		if !strings.Contains(args, want) {
			t.Errorf("args lack %q: %s", want, args)
		}
	}
	if strings.Contains(args, "srun_") {
		t.Errorf("the run token is in claude's arguments: %s", args)
	}
	for _, root := range []string{w.dir, os.Getenv("SERENDIP_CONFIG_DIR"), filepath.Dir(rec)} {
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				if b, _ := os.ReadFile(p); bytes.Contains(b, []byte("srun_")) {
					t.Errorf("a run token is in %s", p)
				}
			}
			return nil
		})
	}
	if m, _ := filepath.Glob(filepath.Join(w.dir, "mcp-*.json")); len(m) != 0 {
		t.Errorf("the run's MCP config was left: %v", m)
	}
}

// A plan limit releases with planLimit and the reset time, so the run goes
// back to pending; a crash, or an end without a report, with runnerError.
func TestWatchReleases(t *testing.T) {
	for _, tc := range []struct {
		mode, reason, msg, state string
	}{
		{"planlimit", "planLimit", "resets 3pm", "pending"},
		{"crash", "runnerError", "status 3: boom", "failed"},
		{"nosubmit", "runnerError", "without submitting a report", "failed"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			w, a, _, logs := testWatcher(t, tc.mode, invWork)
			if _, err := w.step(context.Background()); err != nil {
				t.Fatal(err)
			}
			r := a.find("POST /v1/incidents/inc1/investigations/v1/release " + invToken)
			if len(r) != 1 || !strings.Contains(r[0], `"reason":"`+tc.reason+`"`) || !strings.Contains(r[0], tc.msg) {
				t.Fatalf("release %v\n%s", a.sent(), logs)
			}
			if a.state != tc.state {
				t.Errorf("state %s, want %s", a.state, tc.state)
			}
			// Only a plan limit pauses the watcher (no claim again at once).
			if paused := time.Until(w.pausedUntil) > 0; paused != (tc.reason == "planLimit") {
				t.Errorf("paused %v after %s", paused, tc.reason)
			}
		})
	}
}

// A chat answer streams the model's own text (a subagent's left out) to
// the turn in order, cites only reads the run made, and records the
// session so the next answer in the conversation resumes it.
func TestWatchChatRelaysDeltas(t *testing.T) {
	msg := func(id string) string {
		return `{"investigations":[],"messages":[{"id":"` + id + `","conversationId":"c1","incidentId":"inc1"}]}`
	}
	w, a, rec, logs := testWatcher(t, "chat", msg("m1"), msg("m2"))
	for range 2 {
		if _, err := w.step(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	var text strings.Builder
	for _, d := range a.find("POST /v1/incidents/inc1/conversations/c1/messages/m1/deltas " + turnToken) {
		var b struct{ Text string }
		json.Unmarshal([]byte(d[strings.Index(d, "{"):]), &b)
		text.WriteString(b.Text)
	}
	if want := "Let me check.\n\nPods are crash-looping [read 1] [read 9].\nRestart them."; text.String() != want {
		t.Errorf("relayed %q, want %q\n%s", text.String(), want, logs)
	}
	s := a.find("POST /v1/incidents/inc1/conversations/c1/messages/m1/submit " + turnToken)
	if len(s) != 1 || !strings.HasSuffix(s[0], `{"citations":[1]}`) {
		t.Errorf("submit %v", s)
	}
	rs := records(t, rec)
	if len(rs) != 2 {
		t.Fatalf("records %d", len(rs))
	}
	first, second := rs[0].Prompt, rs[1].Args
	if !strings.Contains(first, "why is it down?") || !strings.Contains(first, `<serendip-data name="incident">`) || !strings.Contains(first, "the database") {
		t.Errorf("the first turn's prompt: %s", first)
	}
	session, ok := w.sessions.get("c1")
	if !ok {
		t.Fatal("no session recorded for the conversation")
	}
	if i := slices.Index(second, "--resume"); i < 0 || second[i+1] != session || rs[1].Prompt != "why is it down?" {
		t.Errorf("the second answer didn't resume %s: %v", session, second)
	}
	if fi, err := os.Stat(w.sessions.path); err != nil || (runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600) {
		t.Errorf("session map: %v %v", fi, err)
	}
}

// A chat answer's answer_prepare_action calls stay in the watcher (no API
// request is made for them) and go with the answer's submit as its
// actions; the plain investigate tool set doesn't offer the tool.
func TestWatchChatPreparesActions(t *testing.T) {
	w, a, rec, logs := testWatcher(t, "chataction", `{"investigations":[],"messages":[{"id":"m1","conversationId":"c1","incidentId":"inc1"}]}`)
	if _, err := w.step(context.Background()); err != nil {
		t.Fatal(err)
	}
	rs := records(t, rec)
	if len(rs) != 1 || !strings.Contains(rs[0].ClaimText, "action 1") {
		t.Fatalf("the tool's answer: %+v\n%s", rs, logs)
	}
	if got := a.find("POST " + catalog.AnswerActionPath); len(got) != 0 {
		t.Errorf("the local tool reached the API: %v", got)
	}
	s := a.find("POST /v1/incidents/inc1/conversations/c1/messages/m1/submit " + turnToken)
	if len(s) != 1 {
		t.Fatalf("submit %v\n%s", s, logs)
	}
	var body struct {
		Citations []int                     `json:"citations"`
		Actions   []resource.PreparedAction `json:"actions"`
	}
	if err := json.Unmarshal([]byte(s[0][strings.Index(s[0], "{"):]), &body); err != nil || len(body.Actions) != 1 ||
		body.Actions[0].Operation != "deployments_update" || !strings.Contains(string(body.Actions[0].Args), "r-good") || !slices.Equal(body.Citations, []int{1}) {
		t.Errorf("submit body %s (%v)", s[0], err)
	}
	for _, op := range mcp.Tools(mcp.Options{Investigate: true}) {
		if op.Name == catalog.AnswerActionToolName {
			t.Error("the plain investigate tool set offers answer_prepare_action")
		}
	}
}

// Start-up stops with a plain message when claude is missing, too old, or
// lacks a flag the watcher passes.
func TestWatchStartUpChecksClaude(t *testing.T) {
	t.Run("missing", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		w := newWorld(t)
		r := w.cli(nil, "", "investigate", "--watch")
		if r.code != exitError || !strings.Contains(r.stderr, "claude isn't on PATH") {
			t.Errorf("%d %s", r.code, r.stderr)
		}
	})
	for mode, want := range map[string]string{"old": "needs Claude Code 2.x", "renamed": "has no --permission-prompts"} {
		t.Run(mode, func(t *testing.T) {
			installFakeClaude(t, mode)
			if _, err := findClaude(context.Background()); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%v", err)
			}
		})
	}
}

func TestParseWatchArgs(t *testing.T) {
	o, err := parseWatchArgs([]string{"--watch", "--scope", "p1", "--scope=/", "--name=box"})
	if err != nil || !slices.Equal(o.scopes, []string{"p1", "/"}) || o.name != "box" {
		t.Errorf("%+v %v", o, err)
	}
	for _, bad := range [][]string{{}, {"--scope", "p1"}, {"--watch", "--nope"}, {"--watch", "--name"}} {
		if _, err := parseWatchArgs(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	if _, err := parseMCPArgs([]string{"--relay", "--investigate"}); err == nil {
		t.Error("--relay with --investigate accepted")
	}
}

// The relay serves only a connection presenting its key, and the relay
// command refuses an address that isn't loopback.
func TestRelayKey(t *testing.T) {
	rl, err := newRelay()
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan string, 2)
	rl.serve(context.Background(), func(_ context.Context, c net.Conn) {
		b, _ := bufio.NewReader(c).ReadString('\n')
		served <- b
	})
	for _, key := range []string{"wrong", rl.key} {
		c, err := net.Dial("tcp", rl.ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(c, "%s\nhello %s\n", key, key)
		c.Close()
	}
	select {
	case got := <-served:
		if got != "hello "+rl.key+"\n" {
			t.Errorf("served %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the right key wasn't served")
	}
	// A connection that sends nothing holds up no other (the key wait is
	// 10 s), and close ends a connection still being served.
	silent, err := net.Dial("tcp", rl.ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	open, err := net.Dial("tcp", rl.ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer open.Close()
	fmt.Fprintf(open, "%s\nheld\n", rl.key)
	select {
	case got := <-served:
		if got != "held\n" {
			t.Errorf("served %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a silent connection held up the right one")
	}
	done := make(chan struct{})
	go func() { rl.close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("close waited on open connections")
	}
	if len(served) != 0 {
		t.Error("a wrong key was served")
	}
	err = runRelay(context.Background(), func(string) string { return "10.0.0.1:80 k" }, strings.NewReader(""), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Errorf("%v", err)
	}
}

// A conversation whose session is gone from this machine starts afresh,
// with the Incident and earlier messages, once.
func TestWatchChatSessionGone(t *testing.T) {
	w, a, rec, logs := testWatcher(t, "chat", `{"investigations":[],"messages":[{"id":"m1","conversationId":"c1","incidentId":"inc1"}]}`)
	if err := w.sessions.put("c1", "gone-session", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := w.step(context.Background()); err != nil {
		t.Fatal(err)
	}
	rs := records(t, rec)
	if len(rs) != 2 || !slices.Contains(rs[1].Args, "--session-id") || !strings.Contains(rs[1].Prompt, "the database") {
		t.Fatalf("records %+v\n%s", rs, logs)
	}
	if s := a.find("POST /v1/incidents/inc1/conversations/c1/messages/m1/submit"); len(s) != 1 {
		t.Errorf("submit %v", a.sent())
	}
	if got, _ := w.sessions.get("c1"); got == "gone-session" {
		t.Error("the gone session is still recorded")
	}
}

// A refused claim runs nothing, and step says so, so the loop backs off
// rather than poll again at once; IDs that aren't IDs are skipped.
func TestWatchRefusedClaimRunsNothing(t *testing.T) {
	w, a, rec, _ := testWatcher(t, "good", `{"investigations":[{"id":"v403","incidentId":"inc1"}],"messages":[]}`)
	ran, err := w.step(context.Background())
	if err != nil || ran {
		t.Errorf("ran %v, %v", ran, err)
	}
	if _, err := os.Stat(rec); err == nil {
		t.Error("claude ran without a claim")
	}
	if len(a.find("POST")) != 1 {
		t.Errorf("sent %v", a.sent())
	}
	w2, _, _, logs := testWatcher(t, "good", `{"investigations":[{"id":"../x","incidentId":"inc1"}],"messages":[]}`)
	if ran, _ := w2.step(context.Background()); ran || !strings.Contains(logs.String(), "aren't IDs") {
		t.Errorf("an ID with a path in it: %v %s", ran, logs)
	}
}

// A line longer than the limit is skipped, and the lines after it read.
func TestReadStreamLine(t *testing.T) {
	in := strings.Repeat("x", 100) + "\n" + `{"type":"result"}` + "\n"
	rd := bufio.NewReaderSize(strings.NewReader(in), 16)
	line, err := readStreamLine(rd, 50)
	if err != nil || string(line) != `{"type":"result"}` {
		t.Errorf("%q %v", line, err)
	}
}

// While paused for a plan limit the loop takes no work, and says until when.
func TestWatchPausedTakesNoWork(t *testing.T) {
	w, a, _, logs := testWatcher(t, "good", invWork)
	w.pausedUntil = time.Now().Add(time.Hour)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	w.loop(ctx)
	if s := a.sent(); len(s) != 0 {
		t.Errorf("polled or claimed while paused: %v", s)
	}
	if !strings.Contains(logs.String(), "plan limit is reached: taking no work until") {
		t.Errorf("logs: %s", logs)
	}
}
