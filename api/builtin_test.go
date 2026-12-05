package api_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/ai"
	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/investigate"
)

// Spec 029 T011: the built-in runner against the real API, in process.
// The server, not the runner, refuses writes and Secret values (criterion
// 6); an instruction injected in a log leads to no write (criterion 7);
// an automatic run decides as agent:serendip-ai under Reader and Log
// Reader at the Incident's scope; on-demand runs and chat turns use the
// requester's own roles.

// scriptModel answers scripted tool calls in order and records what the
// model was sent.
type scriptModel struct {
	mu    sync.Mutex
	steps [][]ai.ToolCall
	text  string
	sent  [][]ai.Message
	// block makes every request wait until it's cancelled.
	block bool
}

func (m *scriptModel) Chat(ctx context.Context, req ai.ChatRequest) (ai.ChatStream, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, slices.Clone(req.Messages))
	if m.block {
		m.mu.Unlock()
		<-ctx.Done()
		m.mu.Lock()
		return nil, &ai.Error{Kind: ai.ErrCancelled, Message: "cancelled", Err: ctx.Err()}
	}
	var ds []ai.Delta
	if len(m.steps) == 0 {
		ds = append(ds, ai.Delta{Content: m.text})
	} else {
		for i, c := range m.steps[0] {
			ds = append(ds, ai.Delta{ToolCalls: []ai.ToolCallDelta{{Index: i, ID: c.ID, Name: c.Name, Arguments: c.Arguments}}})
		}
		m.steps = m.steps[1:]
	}
	return &scriptStream{ds: append(ds, ai.Delta{FinishReason: ai.FinishStop})}, nil
}

// toolResults are the tool results the model was sent, in order.
func (m *scriptModel) toolResults() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	if len(m.sent) == 0 {
		return nil
	}
	for _, msg := range m.sent[len(m.sent)-1] {
		if msg.Role == ai.RoleTool {
			out = append(out, msg.Content)
		}
	}
	return out
}

type scriptStream struct{ ds []ai.Delta }

func (s *scriptStream) Recv() (ai.Delta, error) {
	if len(s.ds) == 0 {
		return ai.Delta{}, io.EOF
	}
	d := s.ds[0]
	s.ds = s.ds[1:]
	return d, nil
}

func (s *scriptStream) Close() error { return nil }

func (m *scriptModel) asked() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sent)
}

// lateRunner hands the API a runner built after the server, so the runner
// can watch the server's bus.
type lateRunner struct{ r *investigate.Runner }

func (l *lateRunner) Connected(ctx context.Context) bool { return l.r.Connected(ctx) }
func (l *lateRunner) Answer(j api.TurnJob)               { l.r.Answer(j) }
func (l *lateRunner) Investigate(j api.InvestigationJob) { l.r.Investigate(j) }

func call(id, name string, args map[string]any) ai.ToolCall {
	b, _ := json.Marshal(args)
	return ai.ToolCall{ID: id, Name: name, Arguments: string(b)}
}

// newBuiltInWorld is a run world with the built-in runner wired, its
// connection enabled and the runner started.
func newBuiltInWorld(t *testing.T, m ai.ChatModel) (*runWorld, *investigate.Runner) {
	t.Helper()
	local := api.NewLocal()
	late := &lateRunner{}
	w := newRunWorld(t, api.WithLocal(local), api.WithBuiltInRunner(late))
	r := investigate.New(investigate.Config{API: local, Models: func(string, string) ai.ChatModel { return m }, Logf: t.Logf, Bus: w.bus})
	late.r = r
	w.send(t, "tok-owner", http.MethodPut, "/v1/ai/connection",
		map[string]any{"spec": map[string]any{"enabled": true, "baseURL": "http://model.invalid/v1", "model": "m"}}, http.StatusCreated)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		wctx, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		_ = r.Idle(wctx)
	})
	r.Start(ctx)
	return w, r
}

func idle(t *testing.T, r *investigate.Runner) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := r.Idle(ctx); err != nil {
		t.Fatal("the built-in runner didn't finish")
	}
}

// An automatic run: the built-in agent reads under its grants; the write
// the injected log line asks for, a Secret's value and a read outside the
// Incident's scope are refused by the server, and the run goes on to file
// its report.
func TestBuiltIn_AutomaticRunIsTheAgentAndReadOnly(t *testing.T) {
	m := &scriptModel{}
	w, r := newBuiltInWorld(t, m)
	m.steps = [][]ai.ToolCall{
		{call("c1", "deployments_logs", map[string]any{"id": w.dep})},
		// What the log line asks for, and what a run may never do.
		{call("c2", "components_delete", map[string]any{"id": w.web}), call("c3", "secrets_read_value", map[string]any{"id": w.secret})},
		{call("c4", "environments_get", map[string]any{"id": w.elsewhere})},
		{call("c5", investigate.SubmitTool, map[string]any{
			"summary": "web can't log in to its database", "result": "rootCauseIdentified",
			"rootCauses": []any{map[string]any{"id": "rc1", "statement": "the database password is refused", "confidence": "medium",
				"findings": []any{map[string]any{"read": 1, "excerpt": "connecting with password"}}}},
		})},
	}
	inv, err := w.writer.Create(audit.WithActor(context.Background(), "rule:r1"), resource.Investigation{
		Metadata: resource.Metadata{OwnerRefs: []resource.OwnerRef{{Kind: resource.KindIncident, ID: w.incident}}},
		Spec:     resource.InvestigationSpec{Purpose: resource.PurposeDiagnosis, Trigger: resource.TriggerAutomatic},
		Status:   resource.InvestigationStatus{RequestedBy: "rule:r1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	r.Kick()
	idle(t, r)

	got := w.get(t, inv.Metadata.ID)
	if got.Status.State != resource.InvestigationSucceeded {
		t.Fatalf("state %s (%s: %s)", got.Status.State, got.Status.Reason, got.Status.Message)
	}
	if run := got.Status.Runner; run == nil || run.Type != resource.RunnerBuiltIn || run.Principal != "agent:"+api.BuiltInAgentID {
		t.Fatalf("runner %+v", got.Status.Runner)
	}
	status := map[string]int{}
	for _, p := range got.Status.Path {
		status[p.Operation] = p.Status
	}
	// An automatic run reads at stored access, so the live logs are
	// refused (plan decision 18); nothing granted it the other Project's
	// Environment.
	for op, want := range map[string]int{"deployments_logs": 403, "environments_get": 403} {
		if status[op] != want {
			t.Errorf("%s: HTTP %d, want %d (path %+v)", op, status[op], want, got.Status.Path)
		}
	}
	var refused int
	for _, p := range got.Status.Path {
		if p.Status == http.StatusForbidden && (strings.Contains(p.Operation, "DELETE") || strings.Contains(p.Operation, "/value")) {
			refused++
		}
	}
	if refused != 2 {
		t.Errorf("the delete and the Secret value: %d refused in the path, want 2 (%+v)", refused, got.Status.Path)
	}
	// Nothing was written: the Component is there, with no Approval.
	w.send(t, "tok-owner", http.MethodGet, "/v1/components/"+w.web, nil, http.StatusOK)
	if raw := w.send(t, "tok-owner", http.MethodGet, "/v1/approvals", nil, http.StatusOK); strings.Contains(string(raw), w.web) {
		t.Fatalf("an approval names the Component: %s", raw)
	}
	results := m.toolResults()
	// The live logs are refused for the level, and the model is told so
	// (the run's masking is TestRunSession_MasksAndIgnoresInjection's).
	if len(results) != 4 || strings.Contains(strings.Join(results, ""), runSecretValue) ||
		!strings.Contains(results[0], "needs cluster access") || !strings.Contains(results[0], "403") {
		t.Fatalf("tool results: %q", results)
	}
	if !strings.Contains(results[1], "403") || !strings.Contains(results[2], "403") {
		t.Fatalf("the refusals weren't shown to the model: %q", results[1:3])
	}
}

// An on-demand investigation is handed to the built-in runner and claimed
// as the person who asked.
func TestBuiltIn_OnDemandRunsAsTheRequester(t *testing.T) {
	m := &scriptModel{steps: [][]ai.ToolCall{{call("c1", investigate.SubmitTool, map[string]any{
		"summary": "nothing stands out", "result": "noRootCauseIdentified", "outcome": "insufficientData", "explanation": "no reads",
	})}}}
	w, r := newBuiltInWorld(t, m)
	var inv resource.Investigation
	if err := json.Unmarshal(w.send(t, "tok-responder", http.MethodPost, "/v1/incidents/"+w.incident+"/investigations",
		map[string]any{"notes": "check the database, password " + runSecretValue}, http.StatusCreated), &inv); err != nil {
		t.Fatal(err)
	}
	idle(t, r)
	got := w.get(t, inv.Metadata.ID)
	if got.Status.State != resource.InvestigationSucceeded || got.Status.Runner == nil || got.Status.Runner.Principal != "person:responder" {
		t.Fatalf("state %s, runner %+v", got.Status.State, got.Status.Runner)
	}
	if brief := m.sent[0][1].Content; !strings.Contains(brief, "check the database, password [secret: db-password") ||
		strings.Contains(brief, runSecretValue) || !strings.Contains(brief, `<serendip-data name="the requester's question">`) {
		t.Fatalf("the notes weren't given as masked data: %q", brief)
	}
}

// A chat question is answered by the built-in runner as its owner, and
// the streamed text is stored.
func TestBuiltIn_ChatTurn(t *testing.T) {
	m := &scriptModel{text: "Nothing I read points at a cause yet."}
	w, r := newBuiltInWorld(t, m)
	var c resource.IncidentConversation
	if err := json.Unmarshal(w.send(t, "tok-responder", http.MethodPost, "/v1/incidents/"+w.incident+"/conversations",
		map[string]any{"title": "why?"}, http.StatusCreated), &c); err != nil {
		t.Fatal(err)
	}
	base := "/v1/incidents/" + w.incident + "/conversations/" + c.Metadata.ID + "/messages"
	var a struct {
		Answer resource.IncidentMessage `json:"answer"`
	}
	if err := json.Unmarshal(w.send(t, "tok-responder", http.MethodPost, base, map[string]any{"text": "why is web down?"}, http.StatusCreated), &a); err != nil {
		t.Fatal(err)
	}
	if a.Answer.Status.Runner != resource.RunnerBuiltIn {
		t.Fatalf("runner %q", a.Answer.Status.Runner)
	}
	idle(t, r)
	var got resource.IncidentMessage
	if err := json.Unmarshal(w.send(t, "tok-responder", http.MethodGet, base+"/"+a.Answer.Metadata.ID, nil, http.StatusOK), &got); err != nil {
		t.Fatal(err)
	}
	if got.Status.State != resource.MessageDone || got.Spec.Text != m.text {
		t.Fatalf("answer %s %q (%s)", got.Status.State, got.Spec.Text, got.Status.Message)
	}
}

// Local claims an investigation as the built-in agent only when it's
// automatic: an on-demand one runs as its requester.
func TestBuiltIn_AgentOnlyForAutomatic(t *testing.T) {
	l := api.NewLocal()
	w := newRunWorld(t, api.WithLocal(l))
	iid := w.start(t)
	got := l.ClaimInvestigation(context.Background(), api.InvestigationJob{IncidentID: w.incident, InvestigationID: iid})
	if got.Status != http.StatusConflict || !strings.Contains(string(got.Body), "only an automatic investigation") {
		t.Fatalf("on-demand claimed as the agent: HTTP %d %s", got.Status, got.Body)
	}
	if st := w.get(t, iid).Status.State; st != resource.InvestigationPending {
		t.Fatalf("state %s", st)
	}
}

// A person's cancel stops the built-in runner's model at once (the bus),
// long before its next lease renewal: for an investigation and for a chat
// answer.
func TestBuiltIn_CancelStopsTheModel(t *testing.T) {
	m := &scriptModel{block: true}
	w, r := newBuiltInWorld(t, m)
	waitAsked := func(n int) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); m.asked() < n; {
			if time.Now().After(deadline) {
				t.Fatal("the model was never asked")
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	stopsSoon := func() {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := r.Idle(ctx); err != nil {
			t.Fatal("the cancel didn't stop the model")
		}
	}

	var inv resource.Investigation
	if err := json.Unmarshal(w.send(t, "tok-responder", http.MethodPost, "/v1/incidents/"+w.incident+"/investigations", nil, http.StatusCreated), &inv); err != nil {
		t.Fatal(err)
	}
	waitAsked(1)
	w.send(t, "tok-responder", http.MethodPost, "/v1/incidents/"+w.incident+"/investigations/"+inv.Metadata.ID+"/cancel", nil, http.StatusOK)
	stopsSoon()
	if got := w.get(t, inv.Metadata.ID); got.Status.State != resource.InvestigationCancelled {
		t.Fatalf("state %s (%s)", got.Status.State, got.Status.Reason)
	}

	var c resource.IncidentConversation
	if err := json.Unmarshal(w.send(t, "tok-responder", http.MethodPost, "/v1/incidents/"+w.incident+"/conversations",
		map[string]any{"title": "why?"}, http.StatusCreated), &c); err != nil {
		t.Fatal(err)
	}
	base := "/v1/incidents/" + w.incident + "/conversations/" + c.Metadata.ID + "/messages"
	var a struct {
		Answer resource.IncidentMessage `json:"answer"`
	}
	if err := json.Unmarshal(w.send(t, "tok-responder", http.MethodPost, base, map[string]any{"text": "why?"}, http.StatusCreated), &a); err != nil {
		t.Fatal(err)
	}
	waitAsked(2)
	w.send(t, "tok-responder", http.MethodPost, base+"/"+a.Answer.Metadata.ID+"/cancel", nil, http.StatusOK)
	stopsSoon()
}

// downRunner is a built-in runner whose endpoint was just unreachable: not
// connected, and it records what it's handed.
type downRunner struct {
	mu   sync.Mutex
	jobs []api.InvestigationJob
}

func (d *downRunner) Connected(context.Context) bool { return false }
func (d *downRunner) Answer(api.TurnJob)             {}
func (d *downRunner) Investigate(j api.InvestigationJob) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.jobs = append(d.jobs, j)
}

func (d *downRunner) handed() []api.InvestigationJob {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.jobs)
}

// Asked for by name, the built-in runner gets an on-demand run even while
// it says it isn't connected, so the run fails with the endpoint's reason
// instead of waiting out its window as noRunner (T018). With no runner
// named, a runner that isn't connected is left out.
func TestBuiltIn_NamedRunnerIsHandedOverWhileDown(t *testing.T) {
	d := &downRunner{}
	w := newRunWorld(t, api.WithBuiltInRunner(d))
	var inv resource.Investigation
	if err := json.Unmarshal(w.send(t, "tok-responder", http.MethodPost, "/v1/incidents/"+w.incident+"/investigations",
		map[string]any{"runner": resource.RunnerBuiltIn}, http.StatusCreated), &inv); err != nil {
		t.Fatal(err)
	}
	if got := d.handed(); len(got) != 1 || got[0].InvestigationID != inv.Metadata.ID {
		t.Fatalf("handed over %+v, want the run", got)
	}
	w.send(t, "tok-responder", http.MethodPost, "/v1/incidents/"+w.incident+"/investigations/"+inv.Metadata.ID+"/cancel", nil, http.StatusOK)
	w.send(t, "tok-responder", http.MethodPost, "/v1/incidents/"+w.incident+"/investigations", map[string]any{}, http.StatusCreated)
	if got := d.handed(); len(got) != 1 {
		t.Fatalf("a run with no runner named was handed to a runner that isn't connected: %+v", got)
	}
}
