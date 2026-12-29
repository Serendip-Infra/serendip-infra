package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// The Incident chat card (specs/029-ai-diagnosis plan decision 16). A
// conversation belongs to the person who started it: every route checks
// investigations/read or /write, then that the caller is its owner, and
// anyone else, an Owner at "/" included, gets 404. A question stores a
// pending answer, which a runner claims as a run session scoped to that
// answer (policy.Run.Turn): the same reads, masking and refusal of writes
// as an investigation. Its deltas stream through the turn hub; the text
// streamed is what's stored when it finishes.

const (
	chatConversationsPath = "/v1/incidents/{id}/conversations"
	chatConversationPath  = chatConversationsPath + "/{cid}"
	chatMessagesPath      = chatConversationPath + "/messages"
	chatTurnPath          = chatMessagesPath + "/{mid}"

	// chatWatcherSeen is how recently the owner's watcher must have
	// polled to be handed a turn (plan decision 16).
	chatWatcherSeen = 60 * time.Second
	// maxChatStream bounds one stream; a reader reopens it and gets the
	// text so far.
	maxChatStream = 15 * time.Minute
	// maxDeltaLen bounds one delta's body text.
	maxDeltaLen = 8000
)

// noRunnerText is a noRunner answer's message, which the card shows.
const noRunnerText = "No runner is connected to answer: enable the built-in runner (PUT /v1/ai/connection), " +
	"or run `serendip investigate --watch` on your machine, then ask again."

// TurnJob is a pending answer handed to the built-in runner.
type TurnJob struct {
	IncidentID     string
	ConversationID string
	MessageID      string
	// Owner is the conversation's owner (an actor).
	Owner string
	// As is the owner as they asked, whose roles the built-in runner
	// reads with.
	As Requester
}

// privateKinds are only ever shown to their owner, so the graph routes
// never list them.
var privateKinds = map[resource.Kind]bool{
	resource.KindIncidentConversation: true,
	resource.KindIncidentMessage:      true,
}

type chatHandler struct {
	incidents store.Store[resource.IncidentSpec, resource.IncidentStatus]
	convs     store.Store[resource.IncidentConversationSpec, resource.IncidentConversationStatus]
	msgs      store.Store[resource.IncidentMessageSpec, resource.IncidentMessageStatus]
	// atomic and msgsTx store a question and its answer together.
	atomic   store.Atomic
	msgsTx   store.TxCreator[resource.IncidentMessageSpec, resource.IncidentMessageStatus]
	sessions *runSessions
	secrets  runSecrets
	watchers *watchers
	builtIn  BuiltInRunner
	// action checks an answer's prepared action, as a report's.
	action func(operation string, args json.RawMessage) error
	inner  http.Handler
	now    func() time.Time

	// asking serialises a question's checks and writes, so a conversation
	// has one answer under way at a time.
	asking sync.Mutex
}

func (h *chatHandler) Register(mux Mux) {
	mux.HandleFunc("GET "+chatConversationsPath, h.listConversations)
	mux.HandleFunc("POST "+chatConversationsPath, h.createConversation)
	mux.HandleFunc("GET "+chatConversationPath, h.getConversation)
	mux.HandleFunc("POST "+chatConversationPath+"/access", h.access)
	mux.HandleFunc("GET "+chatMessagesPath, h.listMessages)
	mux.HandleFunc("POST "+chatMessagesPath, h.ask)
	mux.HandleFunc("GET "+chatTurnPath, h.getMessage)
	mux.HandleFunc("GET "+chatTurnPath+"/stream", h.stream)
	mux.HandleFunc("POST "+chatTurnPath+"/cancel", h.cancel)
	mux.HandleFunc("POST "+chatTurnPath+"/actions/{n}/apply", h.apply)
	mux.HandleFunc("POST "+chatTurnPath+"/claim", h.claim)
	mux.HandleFunc("POST "+chatTurnPath+"/renew", h.renew)
	mux.HandleFunc("POST "+chatTurnPath+"/deltas", h.deltas)
	mux.HandleFunc("POST "+chatTurnPath+"/submit", h.submit)
	mux.HandleFunc("POST "+chatTurnPath+"/release", h.release)
}

func (h *chatHandler) hub() *turnHub { return h.sessions.turns }

// notFound is every answer about a conversation that isn't the caller's.
func notFound(w http.ResponseWriter, r *http.Request) {
	WriteProblem(w, http.StatusNotFound, "not found", "no such conversation or message", audit.RequestIDFrom(r.Context()))
}

// ownConversation reads {cid}: 404 unless it's the Incident {id}'s and
// the caller's own.
func (h *chatHandler) ownConversation(w http.ResponseWriter, r *http.Request) (resource.IncidentConversation, bool) {
	c, err := h.convs.Get(r.Context(), r.PathValue("cid"))
	switch {
	case errors.Is(err, store.ErrNotFound):
		notFound(w, r)
		return c, false
	case err != nil:
		writeStoreErr(w, r, err)
		return c, false
	case len(c.Metadata.OwnerRefs) != 1 || c.Metadata.OwnerRefs[0].ID != r.PathValue("id") || c.Status.Owner != ownerOf(r.Context()):
		notFound(w, r)
		return c, false
	}
	return c, true
}

// ownerOf is who a conversation started on ctx belongs to: the person
// behind a run session, else the caller.
func ownerOf(ctx context.Context) string {
	if s := runSessionFrom(ctx); s != nil {
		return s.sponsor
	}
	return audit.ActorFrom(ctx)
}

// ownMessage reads {mid} in the caller's own conversation {cid}.
func (h *chatHandler) ownMessage(w http.ResponseWriter, r *http.Request) (resource.IncidentConversation, resource.IncidentMessage, bool) {
	c, ok := h.ownConversation(w, r)
	if !ok {
		return c, resource.IncidentMessage{}, false
	}
	m, err := h.msgs.Get(r.Context(), r.PathValue("mid"))
	switch {
	case errors.Is(err, store.ErrNotFound):
		notFound(w, r)
		return c, m, false
	case err != nil:
		writeStoreErr(w, r, err)
		return c, m, false
	case len(m.Metadata.OwnerRefs) != 1 || m.Metadata.OwnerRefs[0].ID != c.Metadata.ID:
		notFound(w, r)
		return c, m, false
	}
	return c, m, true
}

func (h *chatHandler) listConversations(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if _, err := h.incidents.Get(ctx, r.PathValue("id")); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	list, err := h.mine(ctx, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	slices.SortStableFunc(list, func(a, b resource.IncidentConversation) int {
		return b.Metadata.CreatedAt.Compare(a.Metadata.CreatedAt)
	})
	writeJSON(w, http.StatusOK, list)
}

// mine are the caller's conversations on Incident id.
func (h *chatHandler) mine(ctx context.Context, incident string) ([]resource.IncidentConversation, error) {
	all, err := h.convs.List(ctx, store.ListOptions{OwnerID: incident})
	if err != nil {
		return nil, err
	}
	owner := ownerOf(ctx)
	return slices.DeleteFunc(all, func(c resource.IncidentConversation) bool { return c.Status.Owner != owner }), nil
}

func (h *chatHandler) createConversation(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title string `json:"title"`
	}
	if r.ContentLength != 0 && !decodeBody(w, r, &body) {
		return
	}
	ctx, reqID := r.Context(), audit.RequestIDFrom(r.Context())
	inc, err := h.incidents.Get(ctx, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	title := strings.TrimSpace(body.Title)
	if title == "" {
		title = "About " + resource.IncidentName(inc.Status.Number)
	}
	cid := id.New()
	meta := resource.Metadata{ID: cid, Name: cid, OwnerRefs: []resource.OwnerRef{{Kind: resource.KindIncident, ID: inc.Metadata.ID}}}
	spec := resource.IncidentConversationSpec{Title: title}
	if err := resource.ValidateIncidentConversation(meta, spec); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	h.asking.Lock()
	defer h.asking.Unlock()
	mine, err := h.mine(ctx, inc.Metadata.ID)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	if err := resource.CheckNewConversation(len(mine)); err != nil {
		var fe resource.FieldErrors
		errors.As(err, &fe)
		writeFieldErrors(w, fe, reqID)
		return
	}
	got, err := h.convs.Create(ctx, resource.IncidentConversation{Metadata: meta, Spec: spec,
		Status: resource.IncidentConversationStatus{Owner: audit.ActorFrom(ctx)}})
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, got)
}

// accessRequest raises what a run may read (plan decision 18).
type accessRequest struct {
	Level string `json:"level"`
}

// checkLevel answers 400 unless the request raises to cluster: a level is
// only ever raised.
func checkLevel(w http.ResponseWriter, r *http.Request, req accessRequest) bool {
	if req.Level != resource.AccessCluster {
		writeFieldErrors(w, resource.FieldErrors{{Field: "level", Detail: "cluster: a level is only raised; a new investigation or conversation starts at stored"}},
			audit.RequestIDFrom(r.Context()))
		return false
	}
	return true
}

// access raises the caller's own conversation to cluster reads (plan
// decision 18): the owner only (ownConversation), a person only (the
// route's action is person-only in core/policy). The next turn, and any
// turn under way from its next call, reads at the new level.
func (h *chatHandler) access(w http.ResponseWriter, r *http.Request) {
	var req accessRequest
	if !decodeBody(w, r, &req) || !checkLevel(w, r, req) {
		return
	}
	c, ok := h.ownConversation(w, r)
	if !ok {
		return
	}
	// The update is version-checked; on a conflict, read and raise again.
	for attempt := 0; c.Spec.Access != req.Level; attempt++ {
		c.Spec.Access = req.Level
		got, err := h.convs.Update(r.Context(), c)
		if errors.Is(err, store.ErrConflict) && attempt < 2 {
			if c, err = h.convs.Get(r.Context(), c.Metadata.ID); err == nil {
				continue
			}
		}
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		c = got
	}
	h.sessions.setConversationAccess(c.Metadata.ID, req.Level)
	writeJSON(w, http.StatusOK, c)
}

func (h *chatHandler) getConversation(w http.ResponseWriter, r *http.Request) {
	c, ok := h.ownConversation(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, c)
}

// messages are conversation cid's messages, oldest first (a question
// before its answer), each settled.
func (h *chatHandler) messages(ctx context.Context, cid string) ([]resource.IncidentMessage, error) {
	list, err := h.msgs.List(ctx, store.ListOptions{OwnerID: cid})
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(list, func(a, b resource.IncidentMessage) int {
		if c := a.Metadata.CreatedAt.Compare(b.Metadata.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(b.Spec.Role, a.Spec.Role) // user before assistant
	})
	for i := range list {
		list[i] = h.settle(ctx, list[i])
	}
	return list, nil
}

func (h *chatHandler) listMessages(w http.ResponseWriter, r *http.Request) {
	c, ok := h.ownConversation(w, r)
	if !ok {
		return
	}
	list, err := h.messages(r.Context(), c.Metadata.ID)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	out := make([]messageView, len(list))
	for i, m := range list {
		out[i] = viewMessage(m)
	}
	writeJSON(w, http.StatusOK, out)
}

// messageView is a message as its owner reads it: with each prepared
// action, the request apply would send or why it won't, built as a
// recommendation's is (preparedView), so a client never rebuilds it.
type messageView struct {
	resource.IncidentMessage
	Requests []*preparedRequestView `json:"requests,omitempty"`
}

func viewMessage(m resource.IncidentMessage) messageView {
	v := messageView{IncidentMessage: m}
	for i := range m.Spec.Actions {
		v.Requests = append(v.Requests, preparedView(&m.Spec.Actions[i]))
	}
	return v
}

func (h *chatHandler) getMessage(w http.ResponseWriter, r *http.Request) {
	_, m, ok := h.ownMessage(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, viewMessage(h.settle(r.Context(), m)))
}

// settle fails an unfinished answer no turn is writing: the server
// restarted under it, since a turn is in memory only (RP-138). It's the
// one write a read route makes here, idempotent, and audited as the
// investigations system actor, not the reader.
func (h *chatHandler) settle(ctx context.Context, m resource.IncidentMessage) resource.IncidentMessage {
	if m.Spec.Role != resource.RoleAssistant || m.Status.State.Finished() || h.hub().get(m.Metadata.ID) != nil {
		return m
	}
	got, err := h.update(systemCtx(ctx, m.Metadata.ID), m.Metadata.ID, func(x *resource.IncidentMessage) bool {
		if x.Status.State.Finished() {
			return false
		}
		h.finishStatus(x, resource.MessageFailed, resource.ReasonRunnerError, "serendipd restarted while this was being answered; ask again")
		return true
	})
	if err != nil {
		log.Printf("api: chat answer %s left unsettled: %v", m.Metadata.ID, err)
		return m
	}
	return got
}

// systemCtx is the server's own bookkeeping on an answer (a timeout, a
// restart), audited as the investigations system actor.
func systemCtx(ctx context.Context, mid string) context.Context {
	ctx = audit.WithSponsor(audit.WithSubject(audit.WithActor(context.WithoutCancel(ctx), reconcile.InvestigationsActor), ""), "")
	return audit.WithCause(ctx, "chat:"+mid)
}

func (h *chatHandler) finishStatus(m *resource.IncidentMessage, state resource.MessageState, reason, msg string) {
	now := h.now().UTC()
	m.Status.State, m.Status.Reason, m.Status.Message, m.Status.FinishedAt = state, reason, msg, &now
}

// update changes message mid with f, retrying a conflict; f returns false
// to leave it as it is.
func (h *chatHandler) update(ctx context.Context, mid string, f func(*resource.IncidentMessage) bool) (resource.IncidentMessage, error) {
	for range 3 {
		m, err := h.msgs.Get(ctx, mid)
		if err != nil {
			return m, err
		}
		if !f(&m) {
			return m, nil
		}
		got, err := h.msgs.Update(ctx, m)
		if !errors.Is(err, store.ErrConflict) {
			return got, err
		}
	}
	return resource.IncidentMessage{}, store.ErrConflict
}

// askResponse is a question's answer: the question, and its answer as it
// starts (pending, or failed at once with noRunner).
type askResponse struct {
	Question resource.IncidentMessage `json:"question"`
	Answer   resource.IncidentMessage `json:"answer"`
}

// ask stores a question and its pending answer, and picks the runner: the
// built-in runner when it's connected, else the owner's watcher when seen
// in the last 60 s. With neither the answer fails at once as noRunner.
func (h *chatHandler) ask(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text string `json:"text"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	ctx, reqID := r.Context(), audit.RequestIDFrom(r.Context())
	c, ok := h.ownConversation(w, r)
	if !ok {
		return
	}
	cref := []resource.OwnerRef{{Kind: resource.KindIncidentConversation, ID: c.Metadata.ID}}
	qid := id.New()
	q := resource.IncidentMessage{Metadata: resource.Metadata{ID: qid, Name: qid, OwnerRefs: cref},
		Spec: resource.IncidentMessageSpec{Role: resource.RoleUser, Text: body.Text}, Status: resource.IncidentMessageStatus{State: resource.MessageDone}}
	if err := resource.ValidateIncidentMessage(q.Metadata, q.Spec); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	h.asking.Lock()
	defer h.asking.Unlock()
	list, err := h.messages(ctx, c.Metadata.ID)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	if err := resource.CheckNewTurn(len(list)); err != nil {
		var fe resource.FieldErrors
		errors.As(err, &fe)
		writeFieldErrors(w, fe, reqID)
		return
	}
	if k := slices.IndexFunc(list, func(m resource.IncidentMessage) bool {
		return m.Spec.Role == resource.RoleAssistant && !m.Status.State.Finished()
	}); k >= 0 {
		WriteProblem(w, http.StatusConflict, "answer under way", "message "+list[k].Metadata.ID+" is still being answered; wait for it or cancel it", reqID)
		return
	}
	owner := c.Status.Owner
	runner := ""
	switch {
	case h.builtIn != nil && h.builtIn.Connected(ctx):
		runner = resource.RunnerBuiltIn
	case h.watchers != nil && h.watchers.seenSince(owner, h.now().Add(-chatWatcherSeen)):
		runner = resource.RunnerWatcher
	}
	incident := r.PathValue("id")
	aid := id.New()
	a := resource.IncidentMessage{Metadata: resource.Metadata{ID: aid, Name: aid, OwnerRefs: cref},
		Spec: resource.IncidentMessageSpec{Role: resource.RoleAssistant}, Status: resource.IncidentMessageStatus{State: resource.MessagePending, Runner: runner}}
	var t *turn
	if runner == "" {
		h.finishStatus(&a, resource.MessageFailed, resource.ReasonNoRunner, noRunnerText)
	} else {
		t = newTurn(incident, c.Metadata.ID, a.Metadata.ID, owner, runner, h.now())
		if !h.hub().add(t) {
			WriteProblem(w, http.StatusServiceUnavailable, "too many answers", fmt.Sprintf("at most %d chat answers at once; retry later", maxTurns), reqID)
			return
		}
	}
	var question resource.IncidentMessage
	err = h.atomic.Atomically(ctx, func(tx store.Tx) error {
		var err error
		if question, err = h.msgsTx.CreateIn(ctx, tx, q); err != nil {
			return err
		}
		a, err = h.msgsTx.CreateIn(ctx, tx, a)
		return err
	})
	if err != nil {
		if t != nil {
			h.hub().remove(t)
		}
		writeStoreErr(w, r, err)
		return
	}
	if t != nil {
		// Unclaimed past the window, the answer fails as noRunner.
		t.arm(turnClaimWindow, func() { h.expire(t) })
		if runner == resource.RunnerBuiltIn {
			h.builtIn.Answer(TurnJob{IncidentID: incident, ConversationID: c.Metadata.ID, MessageID: a.Metadata.ID, Owner: owner, As: requesterFrom(ctx)})
		}
	}
	writeJSON(w, http.StatusCreated, askResponse{Question: question, Answer: a})
}

// expire is a turn's timer: unclaimed in its window, it's noRunner; a
// claimed one whose runner stopped calling times out. A session with
// lease left re-arms it.
func (h *chatHandler) expire(t *turn) {
	claimed, finished, s := t.state()
	if finished {
		return
	}
	ctx := systemCtx(context.Background(), t.message)
	if !claimed {
		h.finish(ctx, t, resource.MessageFailed, resource.ReasonNoRunner, "no runner took the question within 60 seconds", nil)
		return
	}
	if s != nil {
		s.mu.Lock()
		left := s.expires.Sub(h.now())
		s.mu.Unlock()
		if left > 0 {
			t.arm(left+time.Second, func() { h.expire(t) })
			return
		}
	}
	h.finish(ctx, t, resource.MessageFailed, resource.ReasonTimeout, "the runner stopped answering", nil)
}

// finish ends turn t: no more text is taken, the run session ends, the
// text readers were sent is stored with state, and every stream ends. It
// returns errTurnFinished when t had already finished.
func (h *chatHandler) finish(ctx context.Context, t *turn, state resource.MessageState, reason, msg string, f func(*resource.IncidentMessage)) (resource.IncidentMessage, error) {
	text, s, ok := t.stop()
	if !ok {
		return resource.IncidentMessage{}, errTurnFinished
	}
	if s != nil {
		h.sessions.end(s)
	}
	got, err := h.update(ctx, t.message, func(m *resource.IncidentMessage) bool {
		m.Spec.Text = text
		h.finishStatus(m, state, reason, msg)
		if f != nil {
			f(m)
		}
		return true
	})
	if err != nil {
		log.Printf("api: chat answer %s: final state %s not stored: %v", t.message, state, err)
		got.Metadata.ID, got.Spec.Role, got.Spec.Text = t.message, resource.RoleAssistant, text
		h.finishStatus(&got, state, reason, msg)
	}
	t.end(got)
	h.hub().remove(t)
	return got, err
}

// streamLine is one ndjson line of an answer's stream: a delta, then the
// stored answer once it's done.
type streamLine struct {
	Delta   string       `json:"delta,omitempty"`
	Done    bool         `json:"done,omitempty"`
	Message *messageView `json:"message,omitempty"`
	End     string       `json:"end,omitempty"`
}

// stream answers an answer as ndjson, like following logs: the text so
// far, each delta as it comes, then {done, message}. A finished answer is
// just its done line.
func (h *chatHandler) stream(w http.ResponseWriter, r *http.Request) {
	_, m, ok := h.ownMessage(w, r)
	if !ok {
		return
	}
	reqID := audit.RequestIDFrom(r.Context())
	if m.Spec.Role != resource.RoleAssistant {
		WriteProblem(w, http.StatusBadRequest, "not an answer", "only an answer streams; a question is stored whole", reqID)
		return
	}
	rc := http.NewResponseController(w)
	if err := rc.SetWriteDeadline(time.Now().Add(maxChatStream + 30*time.Second)); err != nil {
		log.Printf("api: %s %s: can't stream here (request %s): %v", r.Method, r.URL.Path, reqID, err)
		WriteProblem(w, http.StatusInternalServerError, "internal error", "this connection can't stream; read the message instead", reqID)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	enc := json.NewEncoder(w)
	t := h.hub().get(m.Metadata.ID)
	if t == nil {
		v := viewMessage(h.settle(r.Context(), m))
		_ = enc.Encode(streamLine{Done: true, Message: &v})
		_ = rc.Flush()
		return
	}
	_ = rc.Flush()
	ctx, stop := whileSignedIn(r.Context())
	defer stop()
	deadline := time.NewTimer(maxChatStream)
	defer deadline.Stop()
	off := 0
	for {
		delta, done, final, changed := t.since(off)
		if delta != "" {
			off += len(delta)
			_ = enc.Encode(streamLine{Delta: delta})
		}
		if done {
			v := viewMessage(final)
			_ = enc.Encode(streamLine{Done: true, Message: &v})
			_ = rc.Flush()
			return
		}
		_ = rc.Flush()
		select {
		case <-changed:
		case <-deadline.C:
			_ = enc.Encode(streamLine{End: "maxDuration"})
			_ = rc.Flush()
			return
		case <-ctx.Done():
			return
		}
	}
}

// cancel ends an answer under way: its stream, its run session (the
// runner's next call is 401), and the runner's request.
func (h *chatHandler) cancel(w http.ResponseWriter, r *http.Request) {
	_, m, ok := h.ownMessage(w, r)
	if !ok {
		return
	}
	reqID := audit.RequestIDFrom(r.Context())
	t := h.hub().get(m.Metadata.ID)
	if t == nil {
		m = h.settle(r.Context(), m)
		WriteProblem(w, http.StatusConflict, "finished", "only an answer under way can be cancelled; this one is "+string(m.Status.State), reqID)
		return
	}
	got, err := h.finish(r.Context(), t, resource.MessageCancelled, resource.ReasonCancelled, "cancelled by "+audit.ActorFrom(r.Context()), nil)
	switch {
	case errors.Is(err, errTurnFinished):
		WriteProblem(w, http.StatusConflict, "finished", "the answer finished first", reqID)
		return
	case err != nil:
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

// apply sends an answer's prepared action, as a recommendation's (plan
// decision 10): as the caller, through the ordinary route. {n} counts
// from 1.
func (h *chatHandler) apply(w http.ResponseWriter, r *http.Request) {
	c, m, ok := h.ownMessage(w, r)
	if !ok {
		return
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 1 || n > len(m.Spec.Actions) || m.Status.State != resource.MessageDone {
		WriteProblem(w, http.StatusNotFound, "not found", "the answer has no action "+r.PathValue("n"), audit.RequestIDFrom(r.Context()))
		return
	}
	ctx := audit.WithCause(r.Context(), "conversation:"+c.Metadata.ID+"/message:"+m.Metadata.ID+"/action:"+strconv.Itoa(n))
	res, ok := sendPrepared(ctx, w, h.inner, m.Spec.Actions[n-1])
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// turnClaimResponse is a turn's claim: the run token, and what the runner
// is given up front, masked: the Incident when the claimant may read it,
// and the conversation so far, ending with the question.
type turnClaimResponse struct {
	RunToken       string                     `json:"runToken"`
	LeaseExpiresAt time.Time                  `json:"leaseExpiresAt"`
	Incident       *resource.Incident         `json:"incident,omitempty"`
	Messages       []resource.IncidentMessage `json:"messages"`
	// Access is the turn's level: stored or cluster (plan decision 18).
	Access string `json:"access"`
}

// claim takes a pending answer as a run session scoped to it. Only the
// owner's own runner may: anyone else gets 404, as for every route here.
func (h *chatHandler) claim(w http.ResponseWriter, r *http.Request) {
	ctx, reqID := r.Context(), audit.RequestIDFrom(r.Context())
	var body claimRequest
	if !decodeBody(w, r, &body) {
		return
	}
	if body.RunnerType != resource.RunnerWatcher && body.RunnerType != resource.RunnerBuiltIn {
		WriteProblem(w, http.StatusBadRequest, "validation failed", "runnerType must be watcher or builtIn", reqID)
		return
	}
	caller, _ := callerFrom(ctx)
	if caller.Run != nil {
		// Only a run session carries Run here: a turn is never the
		// built-in agent's.
		WriteProblem(w, http.StatusConflict, "already claimed", "a run session can't claim again", reqID)
		return
	}
	c, m, ok := h.ownMessage(w, r)
	if !ok {
		return
	}
	t := h.hub().get(m.Metadata.ID)
	if t == nil || m.Spec.Role != resource.RoleAssistant {
		WriteProblem(w, http.StatusConflict, "not pending", "only a pending answer can be claimed", reqID)
		return
	}
	inc, err := h.incidents.Get(ctx, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	mask, err := runMaskFor(ctx, h.secrets)
	if err != nil {
		log.Printf("api: claim of chat answer %s: mask unread (request %s): %v", m.Metadata.ID, reqID, err)
		WriteProblem(w, http.StatusServiceUnavailable, "secrets not ready",
			"a chat turn runs only masked (Secret values and the masking classes), and those can't be read right now; retry later", reqID)
		return
	}
	if !h.sessions.reserve() {
		WriteProblem(w, http.StatusServiceUnavailable, "too many runs",
			fmt.Sprintf("at most %d runs at once; retry later", maxRunSessions), reqID)
		return
	}
	if body.RunnerType != t.runner {
		h.sessions.unreserve()
		WriteProblem(w, http.StatusConflict, "another runner", "this answer was handed to the "+t.runner+" runner", reqID)
		return
	}
	if !t.claim() {
		h.sessions.unreserve()
		WriteProblem(w, http.StatusConflict, "not pending", "only a pending answer can be claimed", reqID)
		return
	}
	actor := audit.ActorFrom(ctx)
	run := caller
	run.Run = &policy.Run{Turn: m.Metadata.ID}
	s := &runSession{
		turn: m.Metadata.ID, conversation: c.Metadata.ID, incident: inc.Metadata.ID,
		caller: run, actor: runActorPrefix + caller.ID, sponsor: actor,
		mask: mask, expires: h.now().Add(turnLease),
		why: map[int]string{}, reasons: map[int]string{}, bodies: map[int]string{}, access: resource.AccessOf(c.Spec.Access),
	}
	token, err := h.sessions.add(s)
	if err != nil {
		h.sessions.unreserve()
		h.finish(systemCtx(ctx, m.Metadata.ID), t, resource.MessageFailed, resource.ReasonRunnerError, "the claim couldn't be made", nil) //nolint:errcheck // answered below
		writeStoreErr(w, r, err)
		return
	}
	if h.sessions.signedOutSince(ctx, s) {
		h.sessions.end(s)
		h.finish(systemCtx(ctx, m.Metadata.ID), t, resource.MessageFailed, resource.ReasonRunnerError, "the sign-in of whoever asked has ended", nil) //nolint:errcheck // answered below
		refuseSignedOut(w, reqID)
		return
	}
	// A raise between the read above and the add isn't in the session
	// yet: read the level again, now that a raise would reach it.
	if now, err := h.convs.Get(ctx, c.Metadata.ID); err == nil && resource.AccessOf(now.Spec.Access) == resource.AccessCluster {
		s.mu.Lock()
		s.access = resource.AccessCluster
		s.mu.Unlock()
	}
	if !t.hold(s, s.mask) {
		h.sessions.end(s)
		WriteProblem(w, http.StatusConflict, "not pending", "the answer finished while it was claimed", reqID)
		return
	}
	t.arm(turnLease, func() { h.expire(t) })
	if _, err := h.update(ctx, m.Metadata.ID, func(x *resource.IncidentMessage) bool {
		x.Status.State = resource.MessageStreaming
		return true
	}); err != nil {
		log.Printf("api: chat answer %s claimed but not marked streaming: %v", m.Metadata.ID, err)
	}
	list, err := h.messages(ctx, c.Metadata.ID)
	if err != nil {
		// The token isn't handed out, so the turn can't go on.
		h.finish(systemCtx(ctx, m.Metadata.ID), t, resource.MessageFailed, resource.ReasonRunnerError, "the claim couldn't be completed", nil) //nolint:errcheck // answered below
		writeStoreErr(w, r, err)
		return
	}
	list = slices.DeleteFunc(list, func(x resource.IncidentMessage) bool { return x.Metadata.ID == m.Metadata.ID })
	out := turnClaimResponse{RunToken: token, LeaseExpiresAt: s.expires, Messages: maskJSON(s.mask, list), Access: s.access}
	if ok, _ := allowedAt(ctx, action(resource.KindIncident, "read"), resource.Scope{Kind: resource.KindIncident, ID: inc.Metadata.ID}); ok {
		masked := maskJSON(s.mask, inc)
		out.Incident = &masked
	}
	writeJSON(w, http.StatusOK, out)
}

// ownTurn is the turn a renew, delta, submit or release is made for: it
// must be the run token of this answer's claim.
func (h *chatHandler) ownTurn(w http.ResponseWriter, r *http.Request) (*runSession, *turn, bool) {
	s := runSessionFrom(r.Context())
	if s == nil || s.turn != r.PathValue("mid") || s.conversation != r.PathValue("cid") || s.incident != r.PathValue("id") {
		WriteProblem(w, http.StatusForbidden, "forbidden", "this needs the run token the claim returned", audit.RequestIDFrom(r.Context()))
		return nil, nil, false
	}
	t := h.hub().get(s.turn)
	if t == nil || !t.holds(s) {
		WriteProblem(w, http.StatusConflict, "claim gone", "the answer isn't being written under this claim any more", audit.RequestIDFrom(r.Context()))
		return nil, nil, false
	}
	return s, t, true
}

// renew extends the turn's lease; any call on the session does as well.
func (h *chatHandler) renew(w http.ResponseWriter, r *http.Request) {
	s, _, ok := h.ownTurn(w, r)
	if !ok {
		return
	}
	s.mu.Lock()
	s.expires = h.now().Add(turnLease)
	exp := s.expires
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"leaseExpiresAt": exp})
}

// deltas takes the next piece of the answer's text.
func (h *chatHandler) deltas(w http.ResponseWriter, r *http.Request) {
	_, t, ok := h.ownTurn(w, r)
	if !ok {
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if !h.appendText(w, r, t, body.Text) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// appendText adds text to t, answering a refusal itself.
func (h *chatHandler) appendText(w http.ResponseWriter, r *http.Request, t *turn, text string) bool {
	reqID := audit.RequestIDFrom(r.Context())
	if utf8.RuneCountInString(text) > maxDeltaLen {
		WriteProblem(w, http.StatusBadRequest, "validation failed", fmt.Sprintf("a delta is at most %d characters", maxDeltaLen), reqID)
		return false
	}
	if strings.ContainsFunc(text, func(c rune) bool { return c < 0x20 && c != '\n' && c != '\t' && c != '\r' }) {
		WriteProblem(w, http.StatusBadRequest, "validation failed", "control characters aren't allowed", reqID)
		return false
	}
	switch err := t.append(text); {
	case errors.Is(err, errAnswerTooLong):
		WriteProblem(w, http.StatusBadRequest, "answer too long", fmt.Sprintf("an answer is at most %d characters", resource.MaxAnswerLen), reqID)
		return false
	case errors.Is(err, errTurnFinished):
		WriteProblem(w, http.StatusConflict, "claim gone", "the answer is finished", reqID)
		return false
	}
	return true
}

// turnSubmit finishes an answer: any last text, the read numbers it
// cites, and its prepared actions.
type turnSubmit struct {
	Text      string                    `json:"text,omitempty"`
	Citations []int                     `json:"citations,omitempty"`
	Actions   []resource.PreparedAction `json:"actions,omitempty"`
}

// submit stores the answer as streamed. A citation must name a read of
// the session; an action off the allowlist (or a destructive one) is
// dropped, as in a report, and the answer says so.
func (h *chatHandler) submit(w http.ResponseWriter, r *http.Request) {
	s, t, ok := h.ownTurn(w, r)
	if !ok {
		return
	}
	var body turnSubmit
	if !decodeBody(w, r, &body) {
		return
	}
	reqID := audit.RequestIDFrom(r.Context())
	path, _ := s.path()
	var errs resource.FieldErrors
	if len(body.Citations) > resource.MaxMessageCitations {
		errs = append(errs, resource.FieldError{Field: "citations", Detail: fmt.Sprintf("at most %d", resource.MaxMessageCitations)})
	}
	for i, n := range body.Citations {
		if n < 1 || n > len(path) {
			errs = append(errs, resource.FieldError{Field: fmt.Sprintf("citations[%d]", i), Detail: fmt.Sprintf("read %d isn't in this turn's %d reads", n, len(path))})
		}
	}
	if len(body.Actions) > resource.MaxMessageActions {
		errs = append(errs, resource.FieldError{Field: "actions", Detail: fmt.Sprintf("at most %d", resource.MaxMessageActions)})
	}
	if errs != nil {
		writeFieldErrors(w, errs, reqID)
		return
	}
	if body.Text != "" && !h.appendText(w, r, t, body.Text) {
		return
	}
	if !t.hasText() {
		WriteProblem(w, http.StatusBadRequest, "validation failed", "an answer needs text", reqID)
		return
	}
	var actions []resource.PreparedAction
	var dropped []string
	s.mu.Lock()
	mask := s.mask
	s.mu.Unlock()
	for i, a := range body.Actions {
		err := errors.New("no action is allowed")
		switch {
		case mask.quotesSecret(string(a.Args)):
			err = errors.New("its arguments quote a Secret's value")
		case h.action != nil:
			err = h.action(a.Operation, a.Args)
		}
		if err != nil {
			dropped = append(dropped, fmt.Sprintf("action %d (%s): %v", i+1, a.Operation, err))
			continue
		}
		actions = append(actions, a)
	}
	citations := slices.Compact(slices.Sorted(slices.Values(body.Citations)))
	msg := ""
	if len(dropped) > 0 {
		msg = "dropped " + strings.Join(dropped, "; ")
	}
	got, err := h.finish(r.Context(), t, resource.MessageDone, "", msg, func(m *resource.IncidentMessage) {
		m.Spec.Citations, m.Spec.Actions, m.Status.Path = citations, actions, path
	})
	switch {
	case errors.Is(err, errTurnFinished):
		WriteProblem(w, http.StatusConflict, "claim gone", "the answer finished first", reqID)
		return
	case err != nil:
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

// release gives the turn up: the answer fails with the runner's reason.
func (h *chatHandler) release(w http.ResponseWriter, r *http.Request) {
	s, t, ok := h.ownTurn(w, r)
	if !ok {
		return
	}
	var body struct {
		Reason  string `json:"reason"`
		Message string `json:"message,omitempty"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	reqID := audit.RequestIDFrom(r.Context())
	if !releaseReasons[body.Reason] || body.Reason == resource.ReasonMalformedReport {
		WriteProblem(w, http.StatusBadRequest, "validation failed", "reason must be planLimit, runnerError, endpointUnreachable or timeout", reqID)
		return
	}
	if len(body.Message) > 2000 {
		WriteProblem(w, http.StatusBadRequest, "validation failed", "message is at most 2000 characters", reqID)
		return
	}
	s.mu.Lock()
	msg := s.mask.apply(body.Message)
	s.mu.Unlock()
	got, err := h.finish(r.Context(), t, resource.MessageFailed, body.Reason, msg, nil)
	switch {
	case errors.Is(err, errTurnFinished):
		WriteProblem(w, http.StatusConflict, "claim gone", "the answer finished first", reqID)
		return
	case err != nil:
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}
