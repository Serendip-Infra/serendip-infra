package openaicompat_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/serendip-infra/serendip-infra/core/ai"
	"github.com/serendip-infra/serendip-infra/providers/ai/openaicompat"
)

const key = "sk-test-secret-123"

// server serves the given SSE data lines (each sent as "data: <line>")
// and records requests.
type server struct {
	*httptest.Server
	calls atomic.Int32
	last  atomic.Value // []byte body
	auth  atomic.Value // string
}

func newServer(t *testing.T, h func(w http.ResponseWriter, r *http.Request)) *server {
	t.Helper()
	s := &server{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.calls.Add(1)
		b, _ := io.ReadAll(r.Body)
		s.last.Store(b)
		s.auth.Store(r.Header.Get("Authorization"))
		if r.URL.Path != "/v1/chat/completions" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		h(w, r)
	}))
	t.Cleanup(s.Close)
	return s
}

func sse(lines ...string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		f := w.(http.Flusher)
		fmt.Fprint(w, ": keep-alive\n\n")
		for _, l := range lines {
			fmt.Fprintf(w, "data: %s\r\n\r\n", l)
			f.Flush()
		}
	}
}

func client(s *server) *openaicompat.Client {
	return openaicompat.New(openaicompat.Options{BaseURL: s.URL + "/v1/", APIKey: key})
}

func chat(t *testing.T, c *openaicompat.Client, ctx context.Context, req ai.ChatRequest) (ai.Response, error) {
	t.Helper()
	st, err := c.Chat(ctx, req)
	if err != nil {
		return ai.Response{}, err
	}
	return ai.Collect(st, nil)
}

func wantKind(t *testing.T, err error, kind ai.ErrorKind) *ai.Error {
	t.Helper()
	e, ok := errors.AsType[*ai.Error](err)
	if !ok {
		t.Fatalf("err = %v (%T), want *ai.Error %s", err, err, kind)
	}
	if e.Kind != kind {
		t.Fatalf("kind = %s (%v), want %s", e.Kind, e, kind)
	}
	if strings.Contains(e.Error(), key) {
		t.Fatalf("error text leaks the key: %v", e)
	}
	return e
}

func TestStreamedText(t *testing.T) {
	s := newServer(t, sse(
		`{"choices":[{"index":0,"delta":{"role":"assistant","content":null,"reasoning_content":"hmm"}}]}`,
		`{"choices":[{"index":0,"delta":{"content":"The pod "}}]}`,
		`{"choices":[{"index":0,"delta":{"content":"is OOMKilled."}}]}`,
		`{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":12,"completion_tokens":6,"total_tokens":18}}`,
		`[DONE]`,
	))
	st, err := client(s).Chat(context.Background(), ai.ChatRequest{
		Model:    "m",
		Messages: []ai.Message{{Role: ai.RoleUser, Content: "why?"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	got, err := ai.Collect(st, func(d ai.Delta) {
		if d.Content != "" {
			texts = append(texts, d.Content)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Message.Content != "The pod is OOMKilled." || got.Reasoning != "hmm" {
		t.Errorf("got %+v", got)
	}
	if len(texts) != 2 {
		t.Errorf("text deltas = %q, want two pieces as they arrived", texts)
	}
	if got.FinishReason != ai.FinishStop || got.Usage != (ai.Usage{PromptTokens: 12, CompletionTokens: 6, TotalTokens: 18}) {
		t.Errorf("finish %q usage %+v", got.FinishReason, got.Usage)
	}
	if a := s.auth.Load().(string); a != "Bearer "+key {
		t.Errorf("Authorization = %q", a)
	}
}

func TestSplitToolCallDeltas(t *testing.T) {
	s := newServer(t, sse(
		`{"choices":[{"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"get_incident","arguments":""}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"id\""}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":":\"inc-1\"}"}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":1,"id":"call_b","type":"function","function":{"name":"get_logs","arguments":"{\"component\":"}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":1,"function":{"arguments":"\"web\"}"}}]}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		`[DONE]`,
	))
	got, err := chat(t, client(s), context.Background(), ai.ChatRequest{Messages: []ai.Message{{Role: ai.RoleUser, Content: "go"}}})
	if err != nil {
		t.Fatal(err)
	}
	want := []ai.ToolCall{
		{ID: "call_a", Name: "get_incident", Arguments: `{"id":"inc-1"}`},
		{ID: "call_b", Name: "get_logs", Arguments: `{"component":"web"}`},
	}
	if fmt.Sprint(got.Message.ToolCalls) != fmt.Sprint(want) || got.FinishReason != ai.FinishToolCalls {
		t.Errorf("tool calls = %+v finish %q", got.Message.ToolCalls, got.FinishReason)
	}
	for _, tc := range got.Message.ToolCalls {
		if !json.Valid([]byte(tc.Arguments)) {
			t.Errorf("arguments %q aren't JSON", tc.Arguments)
		}
	}
}

func TestRequestShape(t *testing.T) {
	s := newServer(t, sse(`{"choices":[{"delta":{"content":"{}"},"finish_reason":"stop"}]}`, `[DONE]`))
	temp := 0.2
	_, err := chat(t, client(s), context.Background(), ai.ChatRequest{
		Model: "gemma",
		Messages: []ai.Message{
			{Role: ai.RoleSystem, Content: "method"},
			{Role: ai.RoleAssistant, ToolCalls: []ai.ToolCall{{ID: "c1", Name: "get_incident", Arguments: `{"id":"x"}`}}},
			{Role: ai.RoleTool, ToolCallID: "c1", Content: `{"title":"t"}`},
		},
		Tools:          []ai.Tool{{Name: "submit_report", Description: "d", Parameters: json.RawMessage(`{"type":"object"}`)}},
		ToolChoice:     "submit_report",
		ResponseFormat: &ai.JSONSchemaFormat{Name: "report", Schema: json.RawMessage(`{"type":"object"}`), Strict: true},
		MaxTokens:      100,
		Temperature:    &temp,
	})
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(s.last.Load().([]byte), &body); err != nil {
		t.Fatal(err)
	}
	enc := func(v any) string { b, _ := json.Marshal(v); return string(b) }
	checks := map[string]string{
		"model":           `"gemma"`,
		"stream":          `true`,
		"stream_options":  `{"include_usage":true}`,
		"max_tokens":      `100`,
		"temperature":     `0.2`,
		"tool_choice":     `{"function":{"name":"submit_report"},"type":"function"}`,
		"response_format": `{"json_schema":{"name":"report","schema":{"type":"object"},"strict":true},"type":"json_schema"}`,
		"tools":           `[{"function":{"description":"d","name":"submit_report","parameters":{"type":"object"}},"type":"function"}]`,
		"messages": `[{"content":"method","role":"system"},` +
			`{"content":null,"role":"assistant","tool_calls":[{"function":{"arguments":"{\"id\":\"x\"}","name":"get_incident"},"id":"c1","type":"function"}]},` +
			`{"content":"{\"title\":\"t\"}","role":"tool","tool_call_id":"c1"}]`,
	}
	for k, want := range checks {
		if got := enc(body[k]); got != want {
			t.Errorf("%s = %s, want %s", k, got, want)
		}
	}

	// The named choices pass through as strings; nothing optional is
	// sent when unset.
	_, err = chat(t, client(s), context.Background(), ai.ChatRequest{ToolChoice: ai.ToolChoiceRequired, Messages: []ai.Message{{Role: ai.RoleUser}}})
	if err != nil {
		t.Fatal(err)
	}
	body = nil
	_ = json.Unmarshal(s.last.Load().([]byte), &body)
	if body["tool_choice"] != "required" {
		t.Errorf("tool_choice = %v", body["tool_choice"])
	}
	for _, k := range []string{"model", "tools", "response_format", "max_tokens", "temperature"} {
		if _, ok := body[k]; ok {
			t.Errorf("%s sent when unset", k)
		}
	}
	if enc(body["messages"]) != `[{"content":"","role":"user"}]` {
		t.Errorf("messages = %s", enc(body["messages"]))
	}
}

func TestNoKeyNoAuthorization(t *testing.T) {
	s := newServer(t, sse(`{"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}`, `[DONE]`))
	c := openaicompat.New(openaicompat.Options{BaseURL: s.URL + "/v1"})
	if _, err := chat(t, c, context.Background(), ai.ChatRequest{}); err != nil {
		t.Fatal(err)
	}
	if a := s.auth.Load().(string); a != "" {
		t.Errorf("Authorization = %q, want none", a)
	}
}

func TestUnreachable(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close() // nothing listens there now
	c := openaicompat.New(openaicompat.Options{BaseURL: "http://" + addr + "/v1", APIKey: key})
	_, err = c.Chat(context.Background(), ai.ChatRequest{})
	e := wantKind(t, err, ai.ErrUnreachable)
	if ai.ReasonOf(e) != "endpointUnreachable" {
		t.Errorf("reason = %q", ai.ReasonOf(e))
	}
}

func TestTimeoutNoRetry(t *testing.T) {
	for _, tc := range []struct {
		name string
		h    func(w http.ResponseWriter, r *http.Request)
		// streamStarted: the timeout hits while reading, not on Chat.
		streamStarted bool
	}{
		{"before the answer starts", func(w http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}, false},
		{"mid-stream", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newServer(t, tc.h)
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			st, err := client(s).Chat(ctx, ai.ChatRequest{})
			if tc.streamStarted {
				if err != nil {
					t.Fatal(err)
				}
				_, err = ai.Collect(st, nil)
			}
			e := wantKind(t, err, ai.ErrTimeout)
			if ai.ReasonOf(e) != "timeout" {
				t.Errorf("reason = %q", ai.ReasonOf(e))
			}
			if n := s.calls.Load(); n != 1 {
				t.Errorf("requests = %d, want 1 (no retry)", n)
			}
		})
	}
}

func TestCancelled(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	_, err := client(s).Chat(ctx, ai.ChatRequest{})
	wantKind(t, err, ai.ErrCancelled)
}

func TestMalformed(t *testing.T) {
	for _, tc := range []struct {
		name string
		h    func(w http.ResponseWriter, r *http.Request)
	}{
		{"a chunk isn't JSON", sse(`{"choices":[{"delta":{"content":"a"}}]}`, `{not json`, `[DONE]`)},
		{"ends before finishing", sse(`{"choices":[{"delta":{"content":"a"}}]}`)},
		{"wrong content type", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<html>proxy login</html>")
		}},
		{"JSON without choices", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"object":"list"}`)
		}},
		{"a line over 1 MiB", sse(`{"choices":[{"delta":{"content":"`+strings.Repeat("x", 1<<20)+`"}}]}`, `[DONE]`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newServer(t, tc.h)
			_, err := chat(t, client(s), context.Background(), ai.ChatRequest{})
			e := wantKind(t, err, ai.ErrMalformed)
			if ai.ReasonOf(e) != "runnerError" {
				t.Errorf("reason = %q", ai.ReasonOf(e))
			}
			if n := s.calls.Load(); n != 1 {
				t.Errorf("requests = %d, want 1 (no retry)", n)
			}
		})
	}
}

func TestEndsWithoutDoneAfterFinish(t *testing.T) {
	s := newServer(t, sse(`{"choices":[{"delta":{"content":"done"},"finish_reason":"stop"}]}`))
	got, err := chat(t, client(s), context.Background(), ai.ChatRequest{})
	if err != nil || got.Message.Content != "done" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestRejected(t *testing.T) {
	for _, tc := range []struct {
		name    string
		h       func(w http.ResponseWriter, r *http.Request)
		status  int
		message string
	}{
		{"401 with an error object", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprintf(w, `{"error":{"message":"Invalid API Key %s","type":"authentication_error"}}`, key)
		}, 401, "Invalid API Key [redacted]"},
		{"400 for json_schema", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":"response_format json_schema is not supported"}`)
		}, 400, "response_format json_schema is not supported"},
		{"503 loading, plain text", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
			fmt.Fprint(w, "Loading model")
		}, 503, "Loading model"},
		{"500 empty body", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}, 500, "500 Internal Server Error"},
		{"error object mid-stream", sse(
			`{"choices":[{"delta":{"content":"a"}}]}`,
			`{"error":{"message":"context size exceeded","code":400}}`,
		), 0, "context size exceeded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newServer(t, tc.h)
			_, err := chat(t, client(s), context.Background(), ai.ChatRequest{})
			e := wantKind(t, err, ai.ErrRejected)
			if e.Status != tc.status || e.Message != tc.message {
				t.Errorf("status %d message %q, want %d %q", e.Status, e.Message, tc.status, tc.message)
			}
			if n := s.calls.Load(); n != 1 {
				t.Errorf("requests = %d, want 1 (no retry)", n)
			}
		})
	}
}

func TestNonStreamedAnswer(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"c","type":"function","function":{"name":"submit_report","arguments":"{}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3}}`)
	})
	got, err := chat(t, client(s), context.Background(), ai.ChatRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Message.ToolCalls) != 1 || got.Message.ToolCalls[0].Name != "submit_report" || got.Usage.TotalTokens != 3 || got.FinishReason != ai.FinishToolCalls {
		t.Errorf("got %+v", got)
	}
}

func TestURLCredentialsScrubbed(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	c := openaicompat.New(openaicompat.Options{BaseURL: "http://bob:hunter2pass@" + addr + "/v1?api-key=q-secret-77"})
	_, err = c.Chat(context.Background(), ai.ChatRequest{})
	e := wantKind(t, err, ai.ErrUnreachable)
	for _, s := range []string{"hunter2pass", "q-secret-77"} {
		if strings.Contains(e.Error(), s) {
			t.Errorf("error leaks %q: %v", s, e)
		}
	}
}

func TestConnectionLostMidAnswer(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n")
		w.(http.Flusher).Flush()
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			conn.Close()
		}
	})
	_, err := chat(t, client(s), context.Background(), ai.ChatRequest{})
	wantKind(t, err, ai.ErrMalformed)
}

func TestLongErrorCutOnARune(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, "x"+strings.Repeat("é", 400))
	})
	_, err := chat(t, client(s), context.Background(), ai.ChatRequest{})
	e := wantKind(t, err, ai.ErrRejected)
	if !utf8.ValidString(e.Message) || !strings.HasSuffix(e.Message, "…") || len(e.Message) > 310 {
		t.Errorf("message %q (%d bytes)", e.Message, len(e.Message))
	}
}
