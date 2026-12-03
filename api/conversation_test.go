package api_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// Spec 029 T009: the chat card's conversations and streamed turns.

type chatWorld struct {
	*runWorld
	srv *httptest.Server
}

func newChatWorld(t *testing.T) *chatWorld {
	t.Helper()
	w := &chatWorld{runWorld: newRunWorld(t)}
	w.srv = httptest.NewServer(w.h)
	t.Cleanup(w.srv.Close)
	return w
}

func (w *chatWorld) convs() string { return "/v1/incidents/" + w.incident + "/conversations" }

// start opens a conversation as token.
func (w *chatWorld) startConv(t *testing.T, token string) string {
	t.Helper()
	var c resource.IncidentConversation
	if err := json.Unmarshal(w.send(t, token, http.MethodPost, w.convs(), map[string]any{"title": "why?"}, http.StatusCreated), &c); err != nil {
		t.Fatal(err)
	}
	if c.Status.Owner != "person:"+people[token].Name {
		t.Fatalf("owner = %q", c.Status.Owner)
	}
	return c.Metadata.ID
}

type asked struct {
	Question resource.IncidentMessage `json:"question"`
	Answer   resource.IncidentMessage `json:"answer"`
}

func (w *chatWorld) ask(t *testing.T, token, cid, text string) asked {
	t.Helper()
	var a asked
	if err := json.Unmarshal(w.send(t, token, http.MethodPost, w.convs()+"/"+cid+"/messages", map[string]any{"text": text}, http.StatusCreated), &a); err != nil {
		t.Fatal(err)
	}
	return a
}

func (w *chatWorld) turn(cid, mid, verb string) string {
	p := w.convs() + "/" + cid + "/messages/" + mid
	if verb != "" {
		p += "/" + verb
	}
	return p
}

// watch makes token's watcher seen, as a poll of the work route does.
func (w *chatWorld) watch(t *testing.T, token string) {
	t.Helper()
	w.send(t, token, http.MethodGet, "/v1/ai/work?name=laptop", nil, http.StatusOK)
}

// claimTurn claims answer mid as token's watcher and returns its run token.
func (w *chatWorld) claimTurn(t *testing.T, token, cid, mid string) string {
	t.Helper()
	var out struct {
		RunToken string                     `json:"runToken"`
		Messages []resource.IncidentMessage `json:"messages"`
	}
	raw := w.send(t, token, http.MethodPost, w.turn(cid, mid, "claim"), map[string]any{"runnerType": "watcher", "name": "laptop"}, http.StatusOK)
	if err := json.Unmarshal(raw, &out); err != nil || !strings.HasPrefix(out.RunToken, "srun_") || len(out.Messages) == 0 {
		t.Fatalf("claim: %s (%v)", raw, err)
	}
	return out.RunToken
}

// reader is one stream of an answer: its deltas and its done line.
type reader struct {
	deltas []string
	done   *resource.IncidentMessage
	end    chan struct{}
}

func (w *chatWorld) read(t *testing.T, token, cid, mid string) *reader {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel) // before the server closes, so a failed test can't hang it
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, w.srv.URL+w.turn(cid, mid, "stream"), nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/x-ndjson" {
		t.Fatalf("stream: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	rd := &reader{end: make(chan struct{})}
	go func() {
		defer close(rd.end)
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			var line struct {
				Delta   string                    `json:"delta"`
				Done    bool                      `json:"done"`
				Message *resource.IncidentMessage `json:"message"`
			}
			if json.Unmarshal(sc.Bytes(), &line) != nil {
				return
			}
			if line.Delta != "" {
				rd.deltas = append(rd.deltas, line.Delta)
			}
			if line.Done {
				rd.done = line.Message
				return
			}
		}
	}()
	return rd
}

func (rd *reader) wait(t *testing.T) {
	t.Helper()
	select {
	case <-rd.end:
	case <-time.After(10 * time.Second):
		t.Fatal("the stream didn't end")
	}
}

// Another person, an Owner at "/" included, gets 404 on everything about
// a conversation, and never sees it listed.
func TestChat_PrivateToItsOwner(t *testing.T) {
	w := newChatWorld(t)
	cid := w.startConv(t, "tok-responder")
	a := w.ask(t, "tok-responder", cid, "what changed before it began?")
	mid := a.Answer.Metadata.ID
	for _, tok := range []string{"tok-owner", "tok-logreader"} {
		for _, rq := range []struct{ method, path string }{
			{http.MethodGet, w.convs() + "/" + cid},
			{http.MethodGet, w.convs() + "/" + cid + "/messages"},
			{http.MethodPost, w.convs() + "/" + cid + "/messages"},
			{http.MethodGet, w.turn(cid, mid, "")},
			{http.MethodGet, w.turn(cid, mid, "stream")},
			{http.MethodPost, w.turn(cid, mid, "cancel")},
			{http.MethodPost, w.turn(cid, mid, "claim")},
			{http.MethodPost, w.turn(cid, mid, "actions/1/apply")},
		} {
			body := map[string]any{"text": "hi", "runnerType": "watcher"}
			if got := w.do(tok, rq.method, rq.path, body); got.Code != http.StatusNotFound {
				t.Errorf("%s %s %s: %d, want 404 (%s)", tok, rq.method, rq.path, got.Code, got.Body)
			}
		}
		if got := string(w.send(t, tok, http.MethodGet, w.convs(), nil, http.StatusOK)); strings.Contains(got, cid) {
			t.Errorf("%s lists another person's conversation: %s", tok, got)
		}
	}
	// The graph never lists one either.
	if got := string(w.send(t, "tok-owner", http.MethodGet, "/v1/graph/Incident/"+w.incident+"/children", nil, http.StatusOK)); strings.Contains(got, cid) {
		t.Errorf("the graph lists a conversation: %s", got)
	}
	// A Reader may read but not write: not even start one.
	w.send(t, "tok-reader", http.MethodPost, w.convs(), map[string]any{"title": "x"}, http.StatusForbidden)
}

// With no runner, the answer is failed: noRunner at once, with no hang.
func TestChat_NoRunnerFailsAtOnce(t *testing.T) {
	w := newChatWorld(t)
	cid := w.startConv(t, "tok-responder")
	a := w.ask(t, "tok-responder", cid, "why not the database?")
	if a.Question.Spec.Role != resource.RoleUser || a.Answer.Status.State != resource.MessageFailed ||
		a.Answer.Status.Reason != resource.ReasonNoRunner || !strings.Contains(a.Answer.Status.Message, "investigate --watch") {
		t.Fatalf("answer = %+v", a.Answer.Status)
	}
	rd := w.read(t, "tok-responder", cid, a.Answer.Metadata.ID)
	rd.wait(t)
	if rd.done == nil || rd.done.Status.Reason != resource.ReasonNoRunner {
		t.Fatalf("stream done = %+v", rd.done)
	}
	// The watcher of another person doesn't count.
	w.watch(t, "tok-logreader")
	if a := w.ask(t, "tok-responder", cid, "and now?"); a.Answer.Status.Reason != resource.ReasonNoRunner {
		t.Fatalf("another person's watcher answered: %+v", a.Answer.Status)
	}
}

// Deltas reach two readers in order, and the stored text equals what was
// streamed. A Secret's value, even split across deltas, is masked.
func TestChat_DeltasStreamMaskedToReaders(t *testing.T) {
	w := newChatWorld(t)
	cid := w.startConv(t, "tok-responder")
	w.watch(t, "tok-responder")
	a := w.ask(t, "tok-responder", cid, "what changed before it began?")
	mid := a.Answer.Metadata.ID
	if a.Answer.Status.State != resource.MessagePending || a.Answer.Status.Runner != resource.RunnerWatcher {
		t.Fatalf("answer = %+v", a.Answer.Status)
	}
	// The owner's watcher is handed it; nobody else's.
	var work struct {
		Messages []struct {
			ID string `json:"id"`
		} `json:"messages"`
	}
	_ = json.Unmarshal(w.send(t, "tok-responder", http.MethodGet, "/v1/ai/work", nil, http.StatusOK), &work)
	if len(work.Messages) != 1 || work.Messages[0].ID != mid {
		t.Fatalf("work = %+v", work)
	}
	_ = json.Unmarshal(w.send(t, "tok-logreader", http.MethodGet, "/v1/ai/work", nil, http.StatusOK), &work)
	if len(work.Messages) != 0 {
		t.Fatalf("another person's watcher got the turn: %+v", work)
	}
	// It was handed to the watcher, so the built-in runner can't take it.
	w.send(t, "tok-responder", http.MethodPost, w.turn(cid, mid, "claim"), map[string]any{"runnerType": "builtIn"}, http.StatusConflict)
	run := w.claimTurn(t, "tok-responder", cid, mid)
	w.send(t, "tok-responder", http.MethodPost, w.turn(cid, mid, "claim"), map[string]any{"runnerType": "watcher"}, http.StatusConflict)

	r1 := w.read(t, "tok-responder", cid, mid)
	// A read on the session is logged, so it can be cited.
	w.send(t, run, http.MethodGet, "/v1/incidents/"+w.incident, nil, http.StatusOK)
	// The session writes nothing.
	w.send(t, run, http.MethodPost, w.convs(), map[string]any{"title": "x"}, http.StatusForbidden)
	deltas := []string{"The deploy at 14:02 ", "changed the password to " + runSecretValue[:7], runSecretValue[7:] + ".", "\nThat's the cause."}
	r2 := (*reader)(nil)
	for i, d := range deltas {
		w.send(t, run, http.MethodPost, w.turn(cid, mid, "deltas"), map[string]any{"text": d}, http.StatusNoContent)
		if i == 1 {
			r2 = w.read(t, "tok-responder", cid, mid) // joins late
		}
	}
	var got resource.IncidentMessage
	_ = json.Unmarshal(w.send(t, run, http.MethodPost, w.turn(cid, mid, "submit"), map[string]any{
		"citations": []int{1, 1},
		"actions": []any{
			map[string]any{"operation": "components_delete", "args": map[string]any{"id": "x"}},
			map[string]any{"operation": "components_update", "args": map[string]any{"id": "x", "note": runSecretValue}},
		},
	}, http.StatusOK), &got)
	r1.wait(t)
	r2.wait(t)
	want := "The deploy at 14:02 changed the password to [secret: db-password].\nThat's the cause."
	if got.Spec.Text != want || got.Status.State != resource.MessageDone {
		t.Fatalf("stored = %q (%s), want %q", got.Spec.Text, got.Status.State, want)
	}
	for i, rd := range []*reader{r1, r2} {
		if s := strings.Join(rd.deltas, ""); s != want || rd.done == nil || rd.done.Spec.Text != want {
			t.Errorf("reader %d: streamed %q, done %+v", i+1, s, rd.done)
		}
		for _, d := range rd.deltas {
			if strings.Contains(d, runSecretValue[:7]) {
				t.Errorf("reader %d got part of the value: %q", i+1, d)
			}
		}
	}
	if len(got.Spec.Citations) != 1 || got.Spec.Citations[0] != 1 || len(got.Status.Path) != 2 {
		t.Errorf("citations %v, path %d reads", got.Spec.Citations, len(got.Status.Path))
	}
	if len(got.Spec.Actions) != 0 || !strings.Contains(got.Status.Message, "components_delete") ||
		!strings.Contains(got.Status.Message, "quote a Secret's value") || strings.Contains(string(mustMarshal(t, got)), runSecretValue) {
		t.Errorf("an off-list action was kept: %v, %q", got.Spec.Actions, got.Status.Message)
	}
	// The session ended with the answer.
	w.send(t, run, http.MethodPost, w.turn(cid, mid, "deltas"), map[string]any{"text": "more"}, http.StatusUnauthorized)
	// A finished answer's stream is its done line.
	rd := w.read(t, "tok-responder", cid, mid)
	rd.wait(t)
	if rd.done == nil || rd.done.Spec.Text != want || len(rd.deltas) != 0 {
		t.Errorf("finished stream: %v %+v", rd.deltas, rd.done)
	}
	w.send(t, "tok-responder", http.MethodPost, w.turn(cid, mid, "actions/1/apply"), nil, http.StatusNotFound)
}

// A cancel ends the stream and the session.
func TestChat_CancelEndsStreamAndSession(t *testing.T) {
	w := newChatWorld(t)
	cid := w.startConv(t, "tok-responder")
	w.watch(t, "tok-responder")
	mid := w.ask(t, "tok-responder", cid, "why?").Answer.Metadata.ID
	run := w.claimTurn(t, "tok-responder", cid, mid)
	rd := w.read(t, "tok-responder", cid, mid)
	w.send(t, run, http.MethodPost, w.turn(cid, mid, "deltas"), map[string]any{"text": "Looking"}, http.StatusNoContent)
	// A question can't be asked while an answer is under way.
	w.send(t, "tok-responder", http.MethodPost, w.convs()+"/"+cid+"/messages", map[string]any{"text": "again"}, http.StatusConflict)
	w.send(t, "tok-responder", http.MethodPost, w.turn(cid, mid, "cancel"), nil, http.StatusOK)
	rd.wait(t)
	if rd.done == nil || rd.done.Status.State != resource.MessageCancelled || rd.done.Spec.Text != "Looking" {
		t.Fatalf("done = %+v", rd.done)
	}
	w.send(t, run, http.MethodPost, w.turn(cid, mid, "deltas"), map[string]any{"text": "more"}, http.StatusUnauthorized)
	w.send(t, run, http.MethodGet, "/v1/incidents/"+w.incident, nil, http.StatusUnauthorized)
	w.send(t, "tok-responder", http.MethodPost, w.turn(cid, mid, "cancel"), nil, http.StatusConflict)
	// The conversation goes on.
	w.ask(t, "tok-responder", cid, "again")
}

// Message limits: a question's and an answer's length, 50 messages per
// conversation, 20 conversations per person per Incident.
func TestChat_Limits(t *testing.T) {
	w := newChatWorld(t)
	cid := w.startConv(t, "tok-responder")
	w.send(t, "tok-responder", http.MethodPost, w.convs()+"/"+cid+"/messages",
		map[string]any{"text": strings.Repeat("q", resource.MaxQuestionLen+1)}, http.StatusBadRequest)

	w.watch(t, "tok-responder")
	mid := w.ask(t, "tok-responder", cid, "long?").Answer.Metadata.ID
	run := w.claimTurn(t, "tok-responder", cid, mid)
	chunk := strings.Repeat("a", 8000)
	w.send(t, run, http.MethodPost, w.turn(cid, mid, "deltas"), map[string]any{"text": chunk + "a"}, http.StatusBadRequest)
	w.send(t, run, http.MethodPost, w.turn(cid, mid, "deltas"), map[string]any{"text": chunk}, http.StatusNoContent)
	w.send(t, run, http.MethodPost, w.turn(cid, mid, "deltas"), map[string]any{"text": chunk}, http.StatusNoContent)
	w.send(t, run, http.MethodPost, w.turn(cid, mid, "deltas"), map[string]any{"text": "a"}, http.StatusBadRequest)
	w.send(t, run, http.MethodPost, w.turn(cid, mid, "submit"), map[string]any{"citations": []int{9}}, http.StatusBadRequest)
	w.send(t, run, http.MethodPost, w.turn(cid, mid, "submit"), map[string]any{}, http.StatusOK)

	// 2 messages so far; 24 more turns, each released, make 50.
	for i := 0; i < 24; i++ {
		mid := w.ask(t, "tok-responder", cid, "again").Answer.Metadata.ID
		run := w.claimTurn(t, "tok-responder", cid, mid)
		w.send(t, run, http.MethodPost, w.turn(cid, mid, "release"), map[string]any{"reason": "runnerError"}, http.StatusOK)
	}
	w.send(t, "tok-responder", http.MethodPost, w.convs()+"/"+cid+"/messages", map[string]any{"text": "one more"}, http.StatusBadRequest)

	for i := 1; i < resource.MaxConversationsPerPerson; i++ {
		w.startConv(t, "tok-responder")
	}
	w.send(t, "tok-responder", http.MethodPost, w.convs(), map[string]any{"title": "21st"}, http.StatusBadRequest)
	// Another person's count is their own.
	w.startConv(t, "tok-logreader")
}

func mustMarshal(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// An answer's prepared actions are read with the request apply would
// send, built by the server as a recommendation's, so the console shows
// it without rebuilding it (spec 029 T016).
func TestChat_AnswerCarriesWhatApplySends(t *testing.T) {
	w := newChatWorld(t)
	cid := w.startConv(t, "tok-responder")
	w.watch(t, "tok-responder")
	mid := w.ask(t, "tok-responder", cid, "what would fix it?").Answer.Metadata.ID
	run := w.claimTurn(t, "tok-responder", cid, mid)
	rd := w.read(t, "tok-responder", cid, mid)
	w.send(t, run, http.MethodPost, w.turn(cid, mid, "deltas"), map[string]any{"text": "Roll back."}, http.StatusNoContent)
	w.send(t, run, http.MethodPost, w.turn(cid, mid, "submit"), map[string]any{
		"actions": []any{map[string]any{"operation": "deployments_promote", "args": map[string]any{"id": "x", "to": "y"}}},
	}, http.StatusOK)
	rd.wait(t)
	type view struct {
		Spec struct {
			Actions []resource.PreparedAction `json:"actions"`
		} `json:"spec"`
		Requests []struct{ Method, Path, Refused string } `json:"requests"`
	}
	check := func(what string, raw []byte) {
		t.Helper()
		var v view
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if len(v.Spec.Actions) != 1 || len(v.Requests) != 1 || v.Requests[0].Path != "/v1/deployments/x/promote" || v.Requests[0].Method == "" || v.Requests[0].Refused != "" {
			t.Errorf("%s: %s", what, raw)
		}
	}
	check("get", w.send(t, "tok-responder", http.MethodGet, w.turn(cid, mid, ""), nil, http.StatusOK))
	var list []json.RawMessage
	_ = json.Unmarshal(w.send(t, "tok-responder", http.MethodGet, w.convs()+"/"+cid+"/messages", nil, http.StatusOK), &list)
	if len(list) != 2 {
		t.Fatalf("messages: %d", len(list))
	}
	check("list", list[1])
	// The stream's done line carries it too.
	req, _ := http.NewRequest(http.MethodGet, w.srv.URL+w.turn(cid, mid, "stream"), nil)
	req.Header.Set("Authorization", "Bearer tok-responder")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var line struct {
		Message json.RawMessage `json:"message"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&line); err != nil {
		t.Fatal(err)
	}
	check("stream", line.Message)
}
