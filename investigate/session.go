package investigate

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/api/catalog"
	"github.com/serendip-infra/serendip-infra/core/ai"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// SubmitTool is the report's tool.
const SubmitTool = "submit_report"

// readHeader numbers a run's read (the API's Serendip-Read).
const readHeader = "Serendip-Read"

// dataOpen and dataClose fence what the API returned: data, never
// instructions (plan decision 3).
const (
	dataOpen  = "<serendip-data"
	dataClose = "</serendip-data>"
)

// session is one claimed job's run: its token and the reads it made.
type session struct {
	api   API
	token string
	// prefix is the run's own routes: …/claim's path without "claim".
	prefix string
	mu     sync.Mutex
	reads  map[int]bool
}

func newSession(a API, token, prefix string) *session {
	return &session{api: a, token: token, prefix: prefix, reads: map[int]bool{}}
}

// own calls one of the run's own routes (renew, deltas, submit, release).
func (s *session) own(ctx context.Context, verb string, body any) api.LocalResponse {
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	} else {
		b = []byte("{}")
	}
	return s.api.Call(ctx, s.token, http.MethodPost, s.prefix+verb, b)
}

// release gives the job up with reason. A session already gone is fine.
func (s *session) release(ctx context.Context, reason, message string) api.LocalResponse {
	if len(message) > 2000 {
		message = cut(message, 1990) + " [cut]"
	}
	return s.own(ctx, "release", map[string]string{"reason": reason, "message": message})
}

// keepAlive renews the lease every interval until ctx ends. A refused
// renew (the job was cancelled or reaped) cancels the job.
func (s *session) keepAlive(ctx context.Context, every time.Duration, cancel context.CancelFunc) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if got := s.own(ctx, "renew", nil); gone(got) {
				cancel()
				return
			}
		}
	}
}

// gone says the run session is over: its token refused, or its job
// finished or cancelled.
func gone(r api.LocalResponse) bool {
	return r.Status == http.StatusUnauthorized || r.Status == http.StatusConflict || r.Status == http.StatusNotFound
}

// tools are what the model may call: the investigation tool set, plus
// submit_report when it's a report.
func tools(report bool) []ai.Tool {
	ops := catalog.InvestigationTools()
	out := make([]ai.Tool, 0, len(ops)+1)
	for _, op := range ops {
		op = op.ForMCP()
		schema, _ := json.Marshal(op.InputSchema())
		out = append(out, ai.Tool{Name: op.Name, Description: op.Summary, Parameters: schema})
	}
	if report {
		out = append(out, submitTool())
	}
	return out
}

// answerActionTool is the chat's catalog.AnswerActionTool, answered by
// the runner itself (converse), never sent to the API.
func answerActionTool() ai.Tool {
	op := catalog.AnswerActionTool()
	schema, _ := json.Marshal(op.InputSchema())
	return ai.Tool{Name: op.Name, Description: op.Summary, Parameters: schema}
}

func submitTool() ai.Tool {
	return ai.Tool{Name: SubmitTool, Description: "Submit the investigation's report, once, at the end. Its arguments are the report.",
		Parameters: ReportSchema}
}

// correctionTool is submit_report for the one correction turn, its schema
// narrowed to the result the refused report chose: that result's own
// fields are required at the top level, which an endpoint that turns a
// tool's schema into a grammar (llama.cpp) enforces, where it ignores the
// schema's if/then (spec 029 T018: Gemma 4 E4B left out rootCauses twice).
func correctionTool(refused string) ai.Tool {
	var r struct {
		Result string `json:"result"`
	}
	_ = json.Unmarshal([]byte(strings.TrimSpace(refused)), &r)
	var schema map[string]any
	if json.Unmarshal(ReportSchema, &schema) != nil {
		return submitTool()
	}
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		return submitTool()
	}
	required := []any{"summary", "result"}
	switch r.Result {
	case resource.ResultRootCauseIdentified:
		causes, ok := props["rootCauses"].(map[string]any)
		if !ok {
			return submitTool()
		}
		required = append(required, "rootCauses")
		causes["minItems"] = 1
	case resource.ResultNoRootCauseIdentified:
		required = append(required, "outcome", "explanation")
	default:
		return submitTool()
	}
	props["result"] = map[string]any{"type": "string", "enum": []any{r.Result}}
	schema["required"] = required
	delete(schema, "allOf")
	b, err := json.Marshal(schema)
	if err != nil {
		return submitTool()
	}
	t := submitTool()
	t.Parameters = b
	return t
}

// call makes one tool call with the run token and answers the tool
// result the model sees. Any catalogue operation is sent, a write
// included: the server, not the runner, refuses what a run may not do.
func (s *session) call(ctx context.Context, tc ai.ToolCall, limit int) (string, int) {
	op, ok := catalog.Lookup(tc.Name)
	if !ok {
		return fmt.Sprintf("There is no tool %q. Use only the tools you were given.", tc.Name), 0
	}
	op = op.ForMCP()
	var args map[string]any
	if raw := strings.TrimSpace(tc.Arguments); raw != "" && raw != "null" {
		if err := json.Unmarshal([]byte(raw), &args); err != nil {
			return "The arguments must be a JSON object.", 0
		}
	}
	req, err := op.Request(args)
	if err != nil {
		return err.Error(), 0
	}
	got := s.api.Call(ctx, s.token, req.Method, req.Path, req.Body)
	n, _ := strconv.Atoi(got.Header.Get(readHeader))
	if n > 0 && got.OK() {
		s.mu.Lock()
		s.reads[n] = true
		s.mu.Unlock()
	}
	return fenceAt(n, got, limit), got.Status
}

// read reports whether n is a read this session made successfully.
func (s *session) read(n int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reads[n]
}

// fence is a tool result as the model sees it: the answer inside a data
// block, capped at MaxToolResult.
func fence(n int, got api.LocalResponse) string { return fenceAt(n, got, MaxToolResult) }

// fenceAt is fence with the answer capped at limit bytes (the context
// window's room; at most MaxToolResult).
func fenceAt(n int, got api.LocalResponse, limit int) string {
	limit = min(limit, MaxToolResult)
	var b strings.Builder
	b.WriteString(dataOpen)
	if n > 0 {
		fmt.Fprintf(&b, " read=\"%d\"", n)
	}
	fmt.Fprintf(&b, " status=\"%d\">\n", got.Status)
	body := got.Body
	if !got.OK() {
		var p struct {
			Title  string `json:"title"`
			Detail string `json:"detail"`
		}
		if json.Unmarshal(body, &p) == nil && (p.Title != "" || p.Detail != "") {
			body = []byte(fmt.Sprintf("Refused (HTTP %d) %s: %s", got.Status, p.Title, p.Detail))
		}
	}
	text := string(body)
	if len(text) > limit {
		text = cut(text, limit) + fmt.Sprintf("\n[Truncated at %d of %d bytes: narrow the request, such as with a filter or limit.]", limit, len(body))
	}
	// Data can't close its own fence.
	b.WriteString(strings.ReplaceAll(text, dataClose, "<\\/serendip-data>"))
	b.WriteString("\n" + dataClose)
	if n > 0 && got.OK() {
		fmt.Fprintf(&b, "\nThis is read %d: cite it as read %d.", n, n)
	}
	return b.String()
}

// dataBlock fences a JSON value or text given up front.
func dataBlock(name string, v any) string {
	var text string
	switch x := v.(type) {
	case string:
		text = x
	case json.RawMessage:
		text = string(x)
	default:
		b, _ := json.Marshal(v)
		text = string(b)
	}
	text = strings.ReplaceAll(text, dataClose, "<\\/serendip-data>")
	return dataOpen + " name=\"" + name + "\">\n" + text + "\n" + dataClose
}

// cut is s's first n bytes, never splitting a character.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
