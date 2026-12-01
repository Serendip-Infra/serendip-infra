// Package openaicompat implements ai.ChatModel against any endpoint that
// speaks the OpenAI chat completions API (spec 029, plan decision 8):
// llama.cpp's llama-server, Ollama, vLLM, LM Studio, or a hosted service.
// Standard library only. One request per Chat, streamed over SSE, no
// retry; every failure is an *ai.Error with credentials stripped.
//
// Nothing is installed, so the provider has no Requirements. Its health
// check is the connection test (POST /v1/ai/connection/test, T008), one
// short completion through Chat. Upgrades: none; the client is stateless,
// and the endpoint's version is its operator's. The local-model package
// (providers/ai/llamacpp) is a separate provider that this client talks to.
package openaicompat

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/serendip-infra/serendip-infra/core/ai"
)

const (
	// maxLine bounds one SSE line (one chunk's JSON).
	maxLine = 1 << 20
	// maxBody bounds a non-streamed answer or an error body.
	maxBody = 8 << 20
	// maxErrText bounds the endpoint's error text kept in an *ai.Error.
	maxErrText = 300
	// dialTimeout is how long a connection may take to open; a longer
	// wait is reported as unreachable rather than timing out the job.
	dialTimeout = 10 * time.Second
)

// Options configure a Client.
type Options struct {
	// BaseURL is the API root, e.g. http://127.0.0.1:8080/v1; Chat posts
	// to {BaseURL}/chat/completions. Credentials belong in APIKey; any in
	// the URL (user:pass@, query values) are still kept out of errors.
	BaseURL string
	// APIKey is sent as a bearer token when set.
	APIKey string
	// HTTPClient overrides the default client (tests, port-forwards).
	// It should have no overall Timeout: the caller's context bounds a
	// job.
	HTTPClient *http.Client
}

// Client is an ai.ChatModel.
type Client struct {
	url     string
	key     string
	secrets []string // removed from every error text
	http    *http.Client
}

var _ ai.ChatModel = (*Client)(nil)

// New returns a client for opts.
func New(opts Options) *Client {
	hc := opts.HTTPClient
	if hc == nil {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.DialContext = (&net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}).DialContext
		tr.TLSHandshakeTimeout = dialTimeout
		hc = &http.Client{Transport: tr}
	}
	return &Client{
		url:     strings.TrimRight(opts.BaseURL, "/") + "/chat/completions",
		key:     opts.APIKey,
		secrets: secretsOf(opts),
		http:    hc,
	}
}

// secretsOf lists the credential strings to keep out of error text: the
// key, and any password or query value in the base URL (a url.Error
// quotes the URL).
func secretsOf(opts Options) []string {
	var out []string
	add := func(s string) {
		if len(s) >= 4 {
			out = append(out, s, url.QueryEscape(s))
		}
	}
	add(opts.APIKey)
	if u, err := url.Parse(opts.BaseURL); err == nil {
		if u.User != nil {
			add(u.User.String())
			if p, ok := u.User.Password(); ok {
				add(p)
			}
		}
		for _, vs := range u.Query() {
			for _, v := range vs {
				add(v)
			}
		}
		add(u.RawQuery)
	}
	// Longest first, so a secret that contains another goes whole.
	sort.Slice(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return out
}

// Wire types (the OpenAI chat completions shape).

type wireFunction struct {
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
}

type wireToolCall struct {
	Index    *int         `json:"index,omitempty"`
	ID       string       `json:"id,omitempty"`
	Type     string       `json:"type,omitempty"`
	Function wireFunction `json:"function"`
}

type wireMessage struct {
	Role       string         `json:"role"`
	Content    *string        `json:"content"`
	ToolCalls  []wireToolCall `json:"tool_calls,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
}

type wireTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description,omitempty"`
		Parameters  json.RawMessage `json:"parameters,omitempty"`
	} `json:"function"`
}

type wireRequest struct {
	Model          string         `json:"model,omitempty"`
	Messages       []wireMessage  `json:"messages"`
	Tools          []wireTool     `json:"tools,omitempty"`
	ToolChoice     any            `json:"tool_choice,omitempty"`
	ResponseFormat any            `json:"response_format,omitempty"`
	MaxTokens      int            `json:"max_tokens,omitempty"`
	Temperature    *float64       `json:"temperature,omitempty"`
	Stream         bool           `json:"stream"`
	StreamOptions  *streamOptions `json:"stream_options,omitempty"`
}

type streamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type wireUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type wireError struct {
	Message string `json:"message"`
	Type    string `json:"type"`
}

type wireDelta struct {
	Content          *string        `json:"content"`
	ReasoningContent *string        `json:"reasoning_content"`
	ToolCalls        []wireToolCall `json:"tool_calls"`
}

type wireChunk struct {
	Choices []struct {
		Delta        wireDelta  `json:"delta"`
		Message      *wireDelta `json:"message"`
		FinishReason *string    `json:"finish_reason"`
	} `json:"choices"`
	Usage *wireUsage `json:"usage"`
	// Error is how some servers report a failure mid-stream; a string
	// or an object.
	Error json.RawMessage `json:"error"`
}

func encodeRequest(req ai.ChatRequest) ([]byte, error) {
	w := wireRequest{
		Model:         req.Model,
		MaxTokens:     req.MaxTokens,
		Temperature:   req.Temperature,
		Stream:        true,
		StreamOptions: &streamOptions{IncludeUsage: true},
	}
	for _, m := range req.Messages {
		wm := wireMessage{Role: m.Role, ToolCallID: m.ToolCallID}
		// An assistant turn that only calls tools has null content;
		// every other turn sends its text, even empty.
		if m.Content != "" || len(m.ToolCalls) == 0 {
			c := m.Content
			wm.Content = &c
		}
		for _, tc := range m.ToolCalls {
			wm.ToolCalls = append(wm.ToolCalls, wireToolCall{
				ID: tc.ID, Type: "function",
				Function: wireFunction{Name: tc.Name, Arguments: tc.Arguments},
			})
		}
		w.Messages = append(w.Messages, wm)
	}
	for _, t := range req.Tools {
		var wt wireTool
		wt.Type = "function"
		wt.Function.Name = t.Name
		wt.Function.Description = t.Description
		wt.Function.Parameters = t.Parameters
		w.Tools = append(w.Tools, wt)
	}
	switch req.ToolChoice {
	case "":
	case ai.ToolChoiceAuto, ai.ToolChoiceNone, ai.ToolChoiceRequired:
		w.ToolChoice = req.ToolChoice
	default:
		w.ToolChoice = map[string]any{"type": "function", "function": map[string]string{"name": req.ToolChoice}}
	}
	if f := req.ResponseFormat; f != nil {
		js := map[string]any{"name": f.Name, "schema": f.Schema}
		if f.Strict {
			js["strict"] = true
		}
		w.ResponseFormat = map[string]any{"type": "json_schema", "json_schema": js}
	}
	return json.Marshal(w)
}

// Chat sends one streamed completion. The context bounds the whole
// answer: a deadline that passes is ErrTimeout, a cancel ErrCancelled.
func (c *Client) Chat(ctx context.Context, req ai.ChatRequest) (ai.ChatStream, error) {
	body, err := encodeRequest(req)
	if err != nil {
		return nil, &ai.Error{Kind: ai.ErrRejected, Message: "encode request: " + err.Error(), Err: err}
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return nil, &ai.Error{Kind: ai.ErrUnreachable, Message: c.scrub(err.Error()), Err: err}
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Accept", "text/event-stream")
	if c.key != "" {
		hr.Header.Set("Authorization", "Bearer "+c.key)
	}
	resp, err := c.http.Do(hr)
	if err != nil {
		return nil, c.transportError(ctx, err)
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxBody))
		return nil, &ai.Error{Kind: ai.ErrRejected, Status: resp.StatusCode, Message: c.errorText(raw, resp.Status)}
	}
	mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	switch mt {
	case "text/event-stream":
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 64<<10), maxLine)
		return &stream{c: c, ctx: ctx, body: resp.Body, sc: sc}, nil
	case "application/json":
		// The endpoint ignored stream: true; one whole answer.
		defer resp.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
		if err != nil {
			return nil, c.transportError(ctx, err)
		}
		d, err := c.decodeChunk(raw, true)
		if err != nil {
			return nil, err
		}
		return &whole{d: d}, nil
	default:
		resp.Body.Close()
		return nil, &ai.Error{Kind: ai.ErrMalformed, Message: fmt.Sprintf("unexpected content type %q", resp.Header.Get("Content-Type"))}
	}
}

// transportError classifies a failure to reach the endpoint or to read
// its answer.
func (c *Client) transportError(ctx context.Context, err error) *ai.Error {
	if ce := ctx.Err(); ce != nil {
		if errors.Is(ce, context.DeadlineExceeded) {
			return &ai.Error{Kind: ai.ErrTimeout, Message: "the deadline passed before the answer ended", Err: err}
		}
		return &ai.Error{Kind: ai.ErrCancelled, Message: "cancelled", Err: err}
	}
	msg := c.scrub(err.Error())
	if ne, ok := errors.AsType[net.Error](err); ok && ne.Timeout() {
		// A dial or TLS timeout: the endpoint isn't answering at all.
		return &ai.Error{Kind: ai.ErrUnreachable, Message: msg, Err: err}
	}
	if _, ok := errors.AsType[*net.OpError](err); ok {
		return &ai.Error{Kind: ai.ErrUnreachable, Message: msg, Err: err}
	}
	if _, ok := errors.AsType[*net.DNSError](err); ok {
		return &ai.Error{Kind: ai.ErrUnreachable, Message: msg, Err: err}
	}
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		return &ai.Error{Kind: ai.ErrMalformed, Message: "the connection closed mid-answer", Err: err}
	}
	return &ai.Error{Kind: ai.ErrUnreachable, Message: msg, Err: err}
}

// scrub removes credentials from text that may be shown or stored.
func (c *Client) scrub(s string) string {
	for _, sec := range c.secrets {
		s = strings.ReplaceAll(s, sec, "[redacted]")
	}
	return s
}

// errorText is the endpoint's own error message when the body has one,
// else the HTTP status, cut short and scrubbed.
func (c *Client) errorText(raw []byte, fallback string) string {
	msg := strings.TrimSpace(string(raw))
	var e struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(raw, &e) == nil && len(e.Error) > 0 {
		msg = errorMessage(e.Error)
	}
	if msg == "" {
		msg = fallback
	}
	msg = c.scrub(msg)
	if len(msg) > maxErrText {
		cut := maxErrText
		for cut > 0 && !utf8.RuneStart(msg[cut]) {
			cut--
		}
		msg = msg[:cut] + "…"
	}
	return msg
}

func errorMessage(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var we wireError
	if json.Unmarshal(raw, &we) == nil && we.Message != "" {
		return we.Message
	}
	return string(raw)
}

// decodeChunk turns one chunk (or, when whole, a non-streamed answer)
// into a Delta.
func (c *Client) decodeChunk(raw []byte, whole bool) (ai.Delta, error) {
	var ch wireChunk
	if err := json.Unmarshal(raw, &ch); err != nil {
		return ai.Delta{}, &ai.Error{Kind: ai.ErrMalformed, Message: "a chunk isn't JSON: " + err.Error(), Err: err}
	}
	if len(ch.Error) > 0 && string(ch.Error) != "null" {
		return ai.Delta{}, &ai.Error{Kind: ai.ErrRejected, Message: c.errorText(raw, "error in stream")}
	}
	var d ai.Delta
	if ch.Usage != nil {
		d.Usage = &ai.Usage{PromptTokens: ch.Usage.PromptTokens, CompletionTokens: ch.Usage.CompletionTokens, TotalTokens: ch.Usage.TotalTokens}
	}
	if len(ch.Choices) == 0 {
		if whole {
			return ai.Delta{}, &ai.Error{Kind: ai.ErrMalformed, Message: "the answer has no choices"}
		}
		return d, nil
	}
	// One choice is requested; others are ignored.
	ch0 := ch.Choices[0]
	wd := ch0.Delta
	if whole {
		if ch0.Message == nil {
			return ai.Delta{}, &ai.Error{Kind: ai.ErrMalformed, Message: "the answer has no message"}
		}
		wd = *ch0.Message
	}
	if wd.Content != nil {
		d.Content = *wd.Content
	}
	if wd.ReasoningContent != nil {
		d.Reasoning = *wd.ReasoningContent
	}
	for i, tc := range wd.ToolCalls {
		idx := i
		if tc.Index != nil {
			idx = *tc.Index
		}
		d.ToolCalls = append(d.ToolCalls, ai.ToolCallDelta{Index: idx, ID: tc.ID, Name: tc.Function.Name, Arguments: tc.Function.Arguments})
	}
	if ch0.FinishReason != nil {
		d.FinishReason = *ch0.FinishReason
	}
	return d, nil
}

// stream reads SSE: "data: <json>" lines, ended by "data: [DONE]".
type stream struct {
	c        *Client
	ctx      context.Context
	body     io.ReadCloser
	sc       *bufio.Scanner
	finished bool // a finish_reason arrived
	done     bool
	err      error
}

func (s *stream) Recv() (ai.Delta, error) {
	if s.err != nil {
		return ai.Delta{}, s.err
	}
	if s.done {
		return ai.Delta{}, io.EOF
	}
	d, err := s.next()
	if err != nil {
		if errors.Is(err, io.EOF) {
			s.done = true
		} else {
			s.err = err
		}
		s.body.Close()
	}
	return d, err
}

func (s *stream) next() (ai.Delta, error) {
	for s.sc.Scan() {
		line := strings.TrimRight(s.sc.Text(), "\r")
		if line == "" || strings.HasPrefix(line, ":") {
			continue // event separator or comment (keep-alive)
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		if field != "data" {
			// event:, id:, retry:. A named error event's data line
			// follows, and decodeChunk reports its error object.
			continue
		}
		if value == "[DONE]" {
			return ai.Delta{}, io.EOF
		}
		d, err := s.c.decodeChunk([]byte(value), false)
		if err != nil {
			return ai.Delta{}, err
		}
		if d.FinishReason != "" {
			s.finished = true
		}
		return d, nil
	}
	if err := s.sc.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return ai.Delta{}, &ai.Error{Kind: ai.ErrMalformed, Message: "a stream line is over 1 MiB", Err: err}
		}
		if s.ctx.Err() != nil {
			return ai.Delta{}, s.c.transportError(s.ctx, err)
		}
		// The endpoint was reached; losing it mid-answer is a broken
		// stream, not an unreachable endpoint.
		return ai.Delta{}, &ai.Error{Kind: ai.ErrMalformed, Message: "the connection failed mid-answer: " + s.c.scrub(err.Error()), Err: err}
	}
	if ce := s.ctx.Err(); ce != nil {
		return ai.Delta{}, s.c.transportError(s.ctx, ce)
	}
	if s.finished {
		// Ended without [DONE] after a finish reason: a complete answer.
		return ai.Delta{}, io.EOF
	}
	return ai.Delta{}, &ai.Error{Kind: ai.ErrMalformed, Message: "the stream ended before the answer finished"}
}

func (s *stream) Close() error { return s.body.Close() }

// whole is a non-streamed answer served as one Delta.
type whole struct {
	d    ai.Delta
	sent bool
}

func (w *whole) Recv() (ai.Delta, error) {
	if w.sent {
		return ai.Delta{}, io.EOF
	}
	w.sent = true
	return w.d, nil
}

func (w *whole) Close() error { return nil }
