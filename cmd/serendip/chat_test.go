package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// chatHub stands in for serendipd's conversation routes and turn hub: a
// question's answer streams as two deltas, then its done line.
type chatHub struct {
	mu       sync.Mutex
	got      []string // "METHOD path body"
	noRunner bool
}

func (h *chatHub) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	h.mu.Lock()
	h.got = append(h.got, r.Method+" "+r.URL.RequestURI()+" "+string(body))
	noRunner := h.noRunner
	h.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	const conv = "/v1/incidents/i7/conversations"
	switch {
	case r.Method == "GET" && r.URL.Path == "/v1/incidents":
		w.Write([]byte(`[{"metadata":{"id":"i9","name":"INC-9"}},{"metadata":{"id":"i7","name":"INC-7"}}]`))
	case r.Method == "POST" && r.URL.Path == conv:
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{"metadata":{"id":"c1"},"spec":{"title":"About INC-7"}}`))
	case r.Method == "POST" && r.URL.Path == conv+"/c1/access":
		w.Write([]byte(`{"metadata":{"id":"c1"},"spec":{"title":"About INC-7","access":"cluster"}}`))
	case r.Method == "POST" && r.URL.Path == conv+"/c1/messages" && noRunner:
		w.Write([]byte(`{"question":{"metadata":{"id":"q1"}},"answer":{"metadata":{"id":"a1"},"status":{"state":"failed","reason":"noRunner","message":"no runner is connected"}}}`))
	case r.Method == "POST" && r.URL.Path == conv+"/c1/messages":
		w.Write([]byte(`{"question":{"metadata":{"id":"q1"}},"answer":{"metadata":{"id":"a1"},"status":{"state":"pending"}}}`))
	case r.Method == "GET" && r.URL.Path == conv+"/c1/messages/a1/stream":
		w.Header().Set("Content-Type", "application/x-ndjson")
		f := w.(http.Flusher)
		for _, l := range []string{
			`{"delta":"The release "}`,
			`{"delta":"v2 broke it.\u001b]0;pwned\u0007\nRoll back."}`,
			`{"done":true,"message":{"metadata":{"id":"a1"},"spec":{"text":"The release v2 broke it.","citations":[1,3],` +
				`"actions":[{"operation":"deployments_promote","args":{"id":"d1","release":"v1"}}]},"status":{"state":"done"}}}`,
		} {
			io.WriteString(w, l+"\n")
			f.Flush()
		}
	default:
		http.NotFound(w, r)
	}
}

func (h *chatHub) requests() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.got...)
}

func chatWorld(t *testing.T) (*world, *chatHub) {
	w := newWorld(t)
	h := &chatHub{}
	w.api = httptest.NewServer(http.HandlerFunc(h.serve))
	t.Cleanup(w.api.Close)
	return w, h
}

// serendip incidents chat INC-7 finds the Incident, starts a conversation,
// asks each line and streams its answer as it comes, terminal-safe, then
// its cited reads and how to apply its action.
func TestChatStreams(t *testing.T) {
	w, h := chatWorld(t)
	r := w.cli(ops, "why is checkout failing?\n/quit\n", "incidents", "chat", "INC-7")
	if r.code != exitOK {
		t.Fatalf("chat: %d %s", r.code, r.stderr)
	}
	for _, want := range []string{
		"The release v2 broke it.\\x1b]0;pwned\\x07\nRoll back.\n",
		"Reads cited: 1, 3",
		`Action 1: deployments_promote {"id":"d1","release":"v1"}`,
		"serendip incidents conversations apply i7 c1 a1 1",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, r.stdout)
		}
	}
	if strings.ContainsRune(r.stdout, 0x1b) {
		t.Error("an escape sequence reached the terminal")
	}
	if !strings.Contains(r.stderr, "Conversation c1: About INC-7") {
		t.Errorf("stderr %s", r.stderr)
	}
	got := h.requests()
	want := []string{
		"GET /v1/incidents?limit=500 ",
		"POST /v1/incidents/i7/conversations {}",
		`POST /v1/incidents/i7/conversations/c1/messages {"text":"why is checkout failing?"}`,
		"GET /v1/incidents/i7/conversations/c1/messages/a1/stream ",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("requests:\n got %q\nwant %q", got, want)
	}
}

// With no runner the answer fails at once and the chat goes on; an
// unknown INC-n, a bad flag and --dry-run are refused.
func TestChatNoRunnerAndRefusals(t *testing.T) {
	w, h := chatWorld(t)
	h.noRunner = true
	r := w.cli(ops, "hello?\n", "incidents", "chat", "i7", "--title", "checkout")
	if r.code != exitOK || !strings.Contains(r.stderr, "No answer (failed, noRunner): no runner is connected") {
		t.Errorf("no runner: %d %s", r.code, r.stderr)
	}
	if got := h.requests(); len(got) < 1 || got[0] != `POST /v1/incidents/i7/conversations {"title":"checkout"}` {
		t.Errorf("requests %q", got)
	}
	if r := w.cli(ops, "", "incidents", "chat", "INC-404"); r.code != exitError || !strings.Contains(r.stderr, "no Incident INC-404") {
		t.Errorf("unknown INC-n: %d %s", r.code, r.stderr)
	}
	if r := w.cli(ops, "", "incidents", "chat", "i7", "--everything"); r.code != exitUsage {
		t.Errorf("bad flag: %d", r.code)
	}
	if r := w.cli(ops, "", "--dry-run", "incidents", "chat", "i7"); r.code != exitUsage {
		t.Errorf("--dry-run: %d", r.code)
	}
	if r := w.cli(ops, "", "incidents", "chat", "i7", "--conversation", "c1", "--title", "x"); r.code != exitUsage {
		t.Errorf("--conversation with --title: %d", r.code)
	}
	if r := w.cli(nil, "", "--help", "incidents", "chat"); r.code != exitOK || !strings.Contains(r.stdout, "only you can see") {
		t.Errorf("help: %d %s", r.code, r.stdout)
	}
}

// --access cluster raises the new conversation before the first question
// (plan decision 18); a bad level is refused.
func TestChatAccess(t *testing.T) {
	w, h := chatWorld(t)
	r := w.cli(ops, "/quit\n", "incidents", "chat", "INC-7", "--access", "cluster")
	if r.code != exitOK {
		t.Fatalf("chat: %d %s", r.code, r.stderr)
	}
	got := strings.Join(h.requests(), "|")
	if !strings.Contains(got, `POST /v1/incidents/i7/conversations {}|POST /v1/incidents/i7/conversations/c1/access {"level":"cluster"}`) {
		t.Errorf("requests %s", got)
	}
	if !strings.Contains(r.stderr, "read the live cluster") {
		t.Errorf("stderr %s", r.stderr)
	}
	if r := w.cli(ops, "", "incidents", "chat", "INC-7", "--access=everything"); r.code != exitUsage {
		t.Errorf("--access=everything: %d %s", r.code, r.stderr)
	}
}
