package investigate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/api/catalog"
	"github.com/serendip-infra/serendip-infra/core/ai"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// errGone: the run session ended under the job (cancelled, reaped, or
// serendipd stopping); there's nothing to release.
var errGone = errors.New("investigate: the run session ended")

// investigationClaim is the claim's answer.
type investigationClaim struct {
	RunToken string                        `json:"runToken"`
	Purpose  resource.InvestigationPurpose `json:"purpose"`
	Notes    string                        `json:"notes"`
	// Access is the run's access level: stored, or cluster once a
	// person allowed the live cluster reads (amendment 1).
	Access   string          `json:"access"`
	Incident json.RawMessage `json:"incident"`
	Context  json.RawMessage `json:"context"`
}

// investigate runs one investigation (or postmortem draft) to its report.
func (r *Runner) investigate(base context.Context, conn api.LocalConnection, model ai.ChatModel, j api.InvestigationJob) {
	got := r.cfg.API.ClaimInvestigation(base, j)
	if !got.OK() {
		// Another runner may have it, or masking isn't possible now: it
		// stays with the window and the other runners.
		r.cfg.Logf("investigate: investigation %s not claimed (HTTP %d)", j.InvestigationID, got.Status)
		return
	}
	var c investigationClaim
	if err := json.Unmarshal(got.Body, &c); err != nil || c.RunToken == "" {
		r.cfg.Logf("investigate: investigation %s: the claim's answer is unreadable", j.InvestigationID)
		return
	}
	s := newSession(r.cfg.API, c.RunToken, "/v1/incidents/"+j.IncidentID+"/investigations/"+j.InvestigationID+"/")
	ctx, cancel := context.WithTimeout(base, conn.Spec.Timeout())
	defer cancel()
	go s.keepAlive(ctx, r.cfg.RenewEvery, cancel)
	defer r.watch(ctx, cancel, resource.KindInvestigation, j.InvestigationID, r.cfg.API.InvestigationEnded)()

	purpose := cmpPurpose(c.Purpose, j.Purpose)
	msgs := []ai.Message{
		{Role: ai.RoleSystem, Content: Method},
		{Role: ai.RoleUser, Content: investigationBrief(purpose, c)},
	}
	reason, msg, err := r.report(ctx, conn, model, s, msgs)
	if err == nil {
		return
	}
	if errors.Is(err, errGone) || base.Err() != nil {
		r.cfg.Logf("investigate: investigation %s ended before its report", j.InvestigationID)
		return
	}
	if reason == resource.ReasonEndpointUnreachable {
		r.markDown()
	}
	r.cfg.Logf("investigate: investigation %s failed: %s", j.InvestigationID, reason)
	// The release uses base: ctx may be past its deadline.
	s.release(base, reason, msg)
}

func cmpPurpose(a, b resource.InvestigationPurpose) resource.InvestigationPurpose {
	if a != "" {
		return a
	}
	if b != "" {
		return b
	}
	return resource.PurposeDiagnosis
}

// investigationBrief is the first user turn: the job and what the claim
// gave up front, each fenced as data.
func investigationBrief(purpose resource.InvestigationPurpose, c investigationClaim) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Investigate this Incident. Purpose: %s.", purpose)
	if purpose == resource.PurposePostmortem {
		b.WriteString(" The Incident is resolved: the report must include the postmortem draft.")
	}
	b.WriteString(" Read what you need with the tools, then call submit_report once.")
	if resource.AccessOf(c.Access) == resource.AccessCluster {
		b.WriteString(" This run has cluster access: a person allowed the live cluster reads," +
			" so read the affected Deployments' runtime, events and live logs where they help." +
			" Don't ask for cluster access again.")
	} else {
		b.WriteString(" This run has stored access: a live cluster read is refused until a person allows it.")
	}
	b.WriteString("\n\n")
	if len(c.Incident) > 0 {
		b.WriteString(dataBlock("incident", c.Incident) + "\n\n")
	}
	if len(c.Context) > 0 && string(c.Context) != "null" {
		b.WriteString(dataBlock("context: earlier investigations and past causes", c.Context) + "\n\n")
	}
	if c.Notes != "" {
		b.WriteString(dataBlock("the requester's question", c.Notes) + "\n\n")
	}
	return b.String()
}

// report runs the tool loop until a report is filed. It returns nil when
// the server took the report, else the reason and message to release
// with (or errGone).
func (r *Runner) report(ctx context.Context, conn api.LocalConnection, model ai.ChatModel, s *session, msgs []ai.Message) (string, string, error) {
	var usage resource.InvestigationUsage
	calls, forced, corrected := 0, false, false
	w := newWindow(conn.Spec.Context())
	req := ai.ChatRequest{Model: conn.Spec.Model, Messages: msgs, Tools: tools(true), ToolChoice: ai.ToolChoiceAuto}
	for {
		resp, err := complete(ctx, model, req, nil)
		if err != nil {
			reason, msg := failure(ctx, err)
			if reason == "" {
				return "", "", errGone
			}
			return reason, msg, err
		}
		usage.PromptTokens += resp.Usage.PromptTokens
		usage.CompletionTokens += resp.Usage.CompletionTokens
		msgs = append(msgs, resp.Message)
		w.seen(resp.Usage, msgs, req.Tools)
		if i := slices.IndexFunc(resp.Message.ToolCalls, func(tc ai.ToolCall) bool { return tc.Name == SubmitTool }); i >= 0 {
			reason, msg, serr := s.submit(ctx, resp.Message.ToolCalls[i].Arguments, usage)
			if reason != resource.ReasonMalformedReport || corrected {
				return reason, msg, serr
			}
			// One correction turn, then malformedReport: the refusal goes
			// back to the model, which may only submit, so a right
			// diagnosis isn't lost to a missing field. Never a retry loop
			// (criterion 10).
			corrected, forced = true, true
			for j, tc := range resp.Message.ToolCalls {
				out := "Not called: only the report is taken now."
				if j == i {
					out = msg + ". Fix it and call submit_report again with the whole report."
				}
				msgs = append(msgs, ai.Message{Role: ai.RoleTool, ToolCallID: tc.ID, Content: out})
			}
			req = ai.ChatRequest{Model: conn.Spec.Model, Messages: msgs,
				Tools: []ai.Tool{correctionTool(resp.Message.ToolCalls[i].Arguments)}, ToolChoice: ai.ToolChoiceRequired}
			continue
		}
		if forced {
			// One structured-output request, no retry loop (T001).
			return resource.ReasonMalformedReport, "the model didn't call submit_report when asked to", errors.New("no report")
		}
		if len(resp.Message.ToolCalls) == 0 {
			forced = true
		}
		for k, tc := range resp.Message.ToolCalls {
			var out string
			room := w.room(len(resp.Message.ToolCalls) - k)
			switch {
			case calls >= MaxToolCalls:
				out = fmt.Sprintf("Not called: the run's %d tool calls are used up. Submit the report now.", MaxToolCalls)
			case room == 0:
				out = "Not called: the context window is nearly full. Submit the report now."
				forced = true
			default:
				calls++
				var status int
				out, status = s.call(ctx, tc, room)
				if status == http.StatusUnauthorized {
					return "", "", errGone
				}
			}
			w.add(out)
			msgs = append(msgs, ai.Message{Role: ai.RoleTool, ToolCallID: tc.ID, Content: out})
		}
		if calls >= MaxToolCalls {
			forced = true
		}
		req.Messages = msgs
		if forced {
			// Only submit_report, required: llama-server ignores a named
			// tool_choice (RP-134).
			msgs = append(msgs, ai.Message{Role: ai.RoleUser, Content: "Submit your report now: call submit_report with the report as its arguments."})
			req = ai.ChatRequest{Model: conn.Spec.Model, Messages: msgs, Tools: []ai.Tool{submitTool()}, ToolChoice: ai.ToolChoiceRequired}
		}
	}
}

// submit files the report. A report the server refuses, or arguments
// that aren't a JSON object, are malformedReport; report gives the model
// one correction turn, never more (criterion 10).
func (s *session) submit(ctx context.Context, args string, usage resource.InvestigationUsage) (string, string, error) {
	var report map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(args)), &report); err != nil || report == nil {
		return resource.ReasonMalformedReport, "submit_report's arguments aren't a JSON object", errors.New("malformed report")
	}
	body := map[string]any{"report": report}
	if usage.PromptTokens > 0 || usage.CompletionTokens > 0 {
		body["usage"] = usage
	}
	got := s.own(ctx, "submit", body)
	switch {
	case got.OK():
		return "", "", nil
	case got.Status == http.StatusBadRequest:
		return resource.ReasonMalformedReport, "the report was refused: " + problemText(got), errors.New("malformed report")
	case gone(got):
		return "", "", errGone
	default:
		return resource.ReasonRunnerError, fmt.Sprintf("the report couldn't be filed (HTTP %d)", got.Status), errors.New("submit failed")
	}
}

// problemText is a refusal's detail, for a release message.
func problemText(r api.LocalResponse) string {
	var p struct {
		Title  string `json:"title"`
		Detail string `json:"detail"`
		Errors []struct {
			Field  string `json:"field"`
			Detail string `json:"detail"`
		} `json:"errors"`
	}
	if json.Unmarshal(r.Body, &p) != nil {
		return "HTTP " + strconv.Itoa(r.Status)
	}
	parts := []string{p.Detail}
	for _, e := range p.Errors {
		parts = append(parts, e.Field+": "+e.Detail)
	}
	return cut(strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), "; "), 1500)
}

// complete sends one request and collects the answer.
func complete(ctx context.Context, model ai.ChatModel, req ai.ChatRequest, onDelta func(ai.Delta)) (ai.Response, error) {
	stream, err := model.Chat(ctx, req)
	if err != nil {
		return ai.Response{}, err
	}
	return ai.Collect(stream, onDelta)
}

// failure maps a model's error to a release reason and message; an empty
// reason means the session ended under it (nothing to release).
func failure(ctx context.Context, err error) (string, string) {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return resource.ReasonTimeout, "the run passed its deadline"
	}
	if ctx.Err() != nil {
		return "", ""
	}
	reason := ai.ReasonOf(err)
	switch reason {
	case resource.ReasonCancelled:
		return "", ""
	case resource.ReasonEndpointUnreachable:
		return reason, "the model's endpoint couldn't be reached"
	case resource.ReasonTimeout:
		return reason, "the model's endpoint timed out"
	}
	msg := "the model's endpoint failed"
	if e, ok := errors.AsType[*ai.Error](err); ok && e.Message != "" {
		msg += ": " + cut(e.Message, 500)
	}
	return resource.ReasonRunnerError, msg
}

// turnClaim is a chat turn's claim answer.
type turnClaim struct {
	RunToken string                     `json:"runToken"`
	Incident json.RawMessage            `json:"incident"`
	Messages []resource.IncidentMessage `json:"messages"`
}

// citation is how an answer cites a read.
var citation = regexp.MustCompile(`\[read (\d+)\]`)

// answer writes one chat answer, streaming its text as it comes.
func (r *Runner) answer(base context.Context, conn api.LocalConnection, model ai.ChatModel, t api.TurnJob) {
	got := r.cfg.API.ClaimTurn(base, t)
	if !got.OK() {
		r.cfg.Logf("investigate: chat answer %s not claimed (HTTP %d)", t.MessageID, got.Status)
		return
	}
	var c turnClaim
	if err := json.Unmarshal(got.Body, &c); err != nil || c.RunToken == "" {
		r.cfg.Logf("investigate: chat answer %s: the claim's answer is unreadable", t.MessageID)
		return
	}
	s := newSession(r.cfg.API, c.RunToken, "/v1/incidents/"+t.IncidentID+"/conversations/"+t.ConversationID+"/messages/"+t.MessageID+"/")
	ctx, cancel := context.WithTimeout(base, conn.Spec.Timeout())
	defer cancel()
	go s.keepAlive(ctx, r.cfg.RenewEvery, cancel)
	defer r.watch(ctx, cancel, resource.KindIncidentMessage, t.MessageID, r.cfg.API.TurnEnded)()

	text, actions, err := r.converse(ctx, cancel, conn, model, s, chatMessages(c))
	if err == nil {
		cites := []int{}
		for _, m := range citation.FindAllStringSubmatch(text, -1) {
			if n, _ := strconv.Atoi(m[1]); s.read(n) && !slices.Contains(cites, n) {
				cites = append(cites, n)
			}
		}
		body := map[string]any{"citations": cites}
		if len(actions) > 0 {
			body["actions"] = actions
		}
		if got := s.own(base, "submit", body); !got.OK() && !gone(got) {
			r.cfg.Logf("investigate: chat answer %s not submitted (HTTP %d)", t.MessageID, got.Status)
		}
		return
	}
	reason, msg := failure(ctx, err)
	if errors.Is(err, errGone) || reason == "" || base.Err() != nil {
		return
	}
	if reason == resource.ReasonEndpointUnreachable {
		r.markDown()
	}
	r.cfg.Logf("investigate: chat answer %s failed: %s", t.MessageID, reason)
	s.release(base, reason, msg)
}

// chatMessages are the conversation so far for the model: the method,
// the Incident as data, then the turns, the question last.
func chatMessages(c turnClaim) []ai.Message {
	brief := "You answer a person's questions about this Incident in chat. Read what you need with the tools, then answer in plain text, citing reads as [read N]. When a change would help and is one the method allows to prepare, attach it with " + catalog.AnswerActionToolName + " so the person can apply it, and say so in the answer."
	if len(c.Incident) > 0 {
		brief += "\n\n" + dataBlock("incident", c.Incident)
	}
	msgs := []ai.Message{{Role: ai.RoleSystem, Content: Method}, {Role: ai.RoleUser, Content: brief},
		{Role: ai.RoleAssistant, Content: "Understood. What would you like to know?"}}
	for _, m := range c.Messages {
		switch {
		case m.Spec.Role == resource.RoleUser:
			msgs = append(msgs, ai.Message{Role: ai.RoleUser, Content: m.Spec.Text})
		case m.Spec.Text != "":
			msgs = append(msgs, ai.Message{Role: ai.RoleAssistant, Content: m.Spec.Text})
		}
	}
	return msgs
}

// streamer relays an answer's text to the turn in pieces.
type streamer struct {
	ctx    context.Context
	cancel context.CancelFunc
	s      *session
	buf    strings.Builder
	sent   int
	full   bool
	gone   bool
	text   strings.Builder
}

// flushAt is how much text is held before it's sent.
const flushAt = 200

func (st *streamer) add(text string) {
	if text == "" || st.full || st.gone {
		return
	}
	if n := resource.MaxAnswerLen - st.sent - utf8.RuneCountInString(st.buf.String()); utf8.RuneCountInString(text) > n {
		text = string([]rune(text)[:max(n, 0)])
		st.full = true
	}
	st.buf.WriteString(text)
	st.text.WriteString(text)
	if st.buf.Len() >= flushAt || strings.Contains(text, "\n") || st.full {
		st.flush()
	}
}

func (st *streamer) flush() {
	if st.buf.Len() == 0 || st.gone {
		return
	}
	text := st.buf.String()
	st.buf.Reset()
	got := st.s.own(st.ctx, "deltas", map[string]string{"text": text})
	switch {
	case got.OK():
		st.sent += utf8.RuneCountInString(text)
	case got.Status == http.StatusBadRequest:
		// Over the answer's length: what was sent stands.
		st.full = true
	default:
		// Cancelled, or the session ended: stop the model too.
		st.gone = true
		st.cancel()
	}
}

// converse runs the tool loop for a chat answer and returns its text.
func (r *Runner) converse(ctx context.Context, cancel context.CancelFunc, conn api.LocalConnection, model ai.ChatModel, s *session, msgs []ai.Message) (string, []resource.PreparedAction, error) {
	st := &streamer{ctx: ctx, cancel: cancel, s: s}
	calls := 0
	var actions []resource.PreparedAction
	w := newWindow(conn.Spec.Context())
	req := ai.ChatRequest{Model: conn.Spec.Model, Messages: msgs, Tools: append(tools(false), answerActionTool()), ToolChoice: ai.ToolChoiceAuto}
	for {
		resp, err := complete(ctx, model, req, func(d ai.Delta) { st.add(d.Content) })
		st.flush()
		if st.gone {
			return "", nil, errGone
		}
		if err != nil {
			return "", nil, err
		}
		msgs = append(msgs, resp.Message)
		w.seen(resp.Usage, msgs, req.Tools)
		if len(resp.Message.ToolCalls) == 0 || req.ToolChoice == ai.ToolChoiceNone {
			return st.text.String(), actions, nil
		}
		if st.text.Len() > 0 && !strings.HasSuffix(st.text.String(), "\n") {
			st.add("\n\n")
			st.flush()
		}
		full := false
		for k, tc := range resp.Message.ToolCalls {
			var out string
			room := w.room(len(resp.Message.ToolCalls) - k)
			switch {
			case tc.Name == catalog.AnswerActionToolName:
				// Kept for the submit, where the server checks it.
				var a resource.PreparedAction
				switch {
				case json.Unmarshal([]byte(tc.Arguments), &a) != nil || a.Operation == "":
					out = "Not attached: the arguments must be {\"operation\": ..., \"args\": {...}}."
				case len(actions) >= resource.MaxMessageActions:
					out = fmt.Sprintf("Not attached: an answer carries at most %d actions.", resource.MaxMessageActions)
				default:
					actions = append(actions, a)
					out = fmt.Sprintf("Attached to your answer as action %d; the server checks it when the answer is done, and a person applies it under their own roles. Mention it in your answer.", len(actions))
				}
			case calls >= MaxToolCalls:
				out = "Not called: the tool calls are used up. Answer now."
			case room == 0:
				out = "Not called: the context window is nearly full. Answer now."
				full = true
			default:
				calls++
				var status int
				out, status = s.call(ctx, tc, room)
				if status == http.StatusUnauthorized {
					return "", nil, errGone
				}
			}
			w.add(out)
			msgs = append(msgs, ai.Message{Role: ai.RoleTool, ToolCallID: tc.ID, Content: out})
		}
		req.Messages = msgs
		if calls >= MaxToolCalls || full {
			req = ai.ChatRequest{Model: conn.Spec.Model, Messages: append(msgs, ai.Message{Role: ai.RoleUser, Content: "Answer now from what you've read."}),
				ToolChoice: ai.ToolChoiceNone}
		}
	}
}
