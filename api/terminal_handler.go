package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/terminal"
)

const (
	// maxTerminalInput is the most one input request may type.
	maxTerminalInput = 64 << 10
	// maxInputWaiting is how many input requests of one session may wait for
	// an earlier one, and inputWait how long each does.
	maxInputWaiting = 16
	inputWait       = 10 * time.Second
	// outputWrite is how long the reader may take for one piece of output
	// before it counts as gone.
	outputWrite = 30 * time.Second
)

// terminalRule is every terminal route's: the permission at the Deployment.
// An agent, an assistant or an API key never has it (core/policy).
var terminalRule = rule{action: policy.Action{Name: policy.ActionDeploymentTerminal}, target: targetResource, kind: resource.KindDeployment}

// WithTerminals lets people open terminals in running apps through m (spec
// 035). Without it the routes answer 503.
func WithTerminals(m *terminal.Manager) ServerOption {
	return func(o *serverOptions) { o.terminals = m }
}

// terminalHandler serves terminals over ordinary requests (spec 035 plan
// decision 14): a stream of output, and small ordered requests for the rest.
// Each passes the same sign-in, CSRF and permission checks as any other.
// What's typed and shown is never logged, nor put in an error.
type terminalHandler struct {
	m            *terminal.Manager // nil without an application platform
	members      *identity.Memberships
	recordDenied dbForAudit
	console      *Console // asks for the password again

	mu   sync.Mutex
	open map[string]*openTerminal // by session ID
}

// openTerminal is what the requests of one session share.
type openTerminal struct {
	*terminal.Session
	signIn atomic.Pointer[signIn]
	input  inputOrder

	sizeMu   sync.Mutex
	size     terminal.Size // the newest asked for
	sizeSeq  int64
	resize   func(terminal.Size) error // the session's
	resizing bool                      // one request passes sizes on, for the others too
}

// setSize passes the newest size on. While the shell takes none, only the
// first request waits.
func (t *openTerminal) setSize(seq int64, size terminal.Size) error {
	t.sizeMu.Lock()
	defer t.sizeMu.Unlock()
	if seq <= t.sizeSeq {
		return nil
	}
	t.size, t.sizeSeq = size, seq
	if t.resizing {
		return nil
	}
	t.resizing = true
	defer func() { t.resizing = false }()
	for sent := int64(0); sent != t.sizeSeq; {
		sent, size = t.sizeSeq, t.size
		t.sizeMu.Unlock()
		err := t.resize(size)
		t.sizeMu.Lock()
		if err != nil {
			return err
		}
	}
	return nil
}

func newTerminalHandler(m *terminal.Manager, members *identity.Memberships, recordDenied dbForAudit, console *Console) *terminalHandler {
	return &terminalHandler{m: m, members: members, recordDenied: recordDenied, console: console, open: map[string]*openTerminal{}}
}

func (h *terminalHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/deployments/{id}/terminals", h.instances)
	mux.HandleFunc("POST /v1/deployments/{id}/terminals", h.start)
	mux.HandleFunc("GET /v1/deployments/{id}/terminals/{sid}/output", h.output)
	mux.HandleFunc("POST /v1/deployments/{id}/terminals/{sid}/input", h.typed)
	mux.HandleFunc("POST /v1/deployments/{id}/terminals/{sid}/size", h.resize)
	mux.HandleFunc("POST /v1/deployments/{id}/terminals/{sid}/close", h.close)
}

func (h *terminalHandler) ready(w http.ResponseWriter, r *http.Request) bool {
	if h.m == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "service unavailable", "no application platform is configured", audit.RequestIDFrom(r.Context()))
	}
	return h.m != nil
}

// callerBy asks the sign-in current holds at the time, and their groups.
func (h *terminalHandler) callerBy(current *atomic.Pointer[signIn]) terminal.Caller {
	return func(ctx context.Context) (policy.Principal, bool, error) {
		s := current.Load()
		if s == nil {
			return policy.Principal{}, false, nil
		}
		p, ok, err := s.still(ctx)
		if !ok || err != nil {
			return policy.Principal{}, false, err
		}
		if p.Kind == identity.KindAgent { // the route's rule refused it already
			return policy.Principal{Type: resource.PrincipalAgent, ID: identity.AgentID(p)}, true, nil
		}
		caller, _ := personPrincipal(ctx, h.members, p)
		return caller, true, nil
	}
}

// instances answers {"instances": [{"name", "containers"}]}: where a terminal
// can be opened now, or the same refusal as opening one.
func (h *terminalHandler) instances(w http.ResponseWriter, r *http.Request) {
	if !h.ready(w, r) {
		return
	}
	var by atomic.Pointer[signIn]
	by.Store(signInFrom(r.Context()))
	list, err := h.m.Instances(r.Context(), r.PathValue("id"), h.callerBy(&by))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"instances": nonNil(list)})
}

// start opens a session and answers 201 with its ID and place. Its output must
// be read within 30 seconds. The person entered their password within the last
// 5 minutes, whatever they signed in with (spec 040 plan decision 9): a
// terminal reads every Secret the app has.
func (h *terminalHandler) start(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Instance  string `json:"instance"`
		Container string `json:"container"`
		terminal.Size
	}
	if !h.ready(w, r) || !decodeStrict(w, r, &body) {
		return
	}
	if h.console.refuseUnproved(w, r, "opening a terminal takes entering your password again", h.recordDenied, resource.KindDeployment, r.PathValue("id")) {
		return
	}
	if body.Size == (terminal.Size{}) {
		body.Size = terminal.Size{Cols: 80, Rows: 24}
	}
	t := &openTerminal{}
	t.signIn.Store(signInFrom(r.Context()))
	s, err := h.m.Open(r.Context(), terminal.Request{Deployment: r.PathValue("id"), Instance: body.Instance, Container: body.Container,
		Size: body.Size, Caller: h.callerBy(&t.signIn)})
	if err != nil {
		if refused := (*terminal.Refused)(nil); errors.As(err, &refused) && refused.Reason != terminal.InstanceGone {
			if err := h.recordDenied(r.Context(), resource.KindDeployment, r.PathValue("id"),
				fmt.Sprintf("deny: %s: %s", policy.ActionDeploymentTerminal, refused.Reason.Text())); err != nil {
				log.Printf("api: audit a refused terminal (request %s): %v", audit.RequestIDFrom(r.Context()), err)
			}
		}
		h.fail(w, r, err)
		return
	}
	t.Session, t.resize = s, s.Resize
	h.mu.Lock()
	h.open[s.ID()] = t
	h.mu.Unlock()
	go func() {
		<-s.Gone()
		h.mu.Lock()
		delete(h.open, s.ID())
		h.mu.Unlock()
	}()
	writeJSON(w, http.StatusCreated, map[string]string{"id": s.ID(), "instance": s.Place().Instance, "container": s.Place().Container})
}

// session is the caller's session the path names, or it answers 404: for
// another person's too, and for one of another Deployment.
func (h *terminalHandler) session(w http.ResponseWriter, r *http.Request) (*openTerminal, bool) {
	if !h.ready(w, r) {
		return nil, false
	}
	caller, _ := callerFrom(r.Context())
	s, err := h.m.Session(r.PathValue("sid"), caller.ID)
	h.mu.Lock()
	t := h.open[r.PathValue("sid")]
	h.mu.Unlock()
	if err != nil || t == nil || s.Deployment() != r.PathValue("id") {
		h.fail(w, r, terminal.ErrNotFound)
		return nil, false
	}
	// A token is renewed by whoever holds it, so the newest one counts. A
	// console session stays the one it was opened with.
	if now, was := signInFrom(r.Context()), t.signIn.Load(); now != nil && now.bearer && was != nil && was.bearer {
		t.signIn.Store(now)
	}
	return t, true
}

// output streams NDJSON until the session ends: {"output": base64} as the
// shell writes, then {"end": reason, "message": in words}. Without that last
// line, the connection broke. The session ends when its reader goes away.
func (h *terminalHandler) output(w http.ResponseWriter, r *http.Request) {
	t, ok := h.session(w, r)
	if !ok {
		return
	}
	rc := http.NewResponseController(w)
	enc := json.NewEncoder(w)
	started := false
	send := func(line any) error {
		// Per write, and none between them: over HTTP/2 a deadline that
		// passes ends the stream even when nothing is being written.
		if err := rc.SetWriteDeadline(time.Now().Add(outputWrite)); err != nil {
			return err
		}
		if !started {
			started = true
			w.Header().Set("Content-Type", "application/x-ndjson")
			w.WriteHeader(http.StatusOK)
		}
		if line != nil {
			if err := enc.Encode(line); err != nil {
				return err
			}
		}
		if err := rc.Flush(); err != nil {
			return err
		}
		return rc.SetWriteDeadline(time.Time{})
	}
	reason, err := t.Stream(r.Context(), func(p []byte) error {
		if p == nil {
			return send(nil) // the headers, so the client knows it's attached
		}
		return send(map[string][]byte{"output": p})
	})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	_ = send(map[string]string{"end": string(reason), "message": reason.Text()})
}

// typed sends {"seq": n, "data": base64} to the shell. seq counts from 1, so
// requests that overtake each other are typed in order, and one sent again
// after a lost answer is typed once. 204 means it was typed. With "answer" the
// screen sent it by itself, to a program that asked: it doesn't count as
// typing, so it doesn't keep the session open.
func (h *terminalHandler) typed(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Seq    int64  `json:"seq"`
		Data   []byte `json:"data"`
		Answer bool   `json:"answer"`
	}
	t, ok := h.session(w, r)
	if !ok || !decodeStrict(w, r, &body) {
		return
	}
	if body.Seq < 1 || len(body.Data) == 0 || len(body.Data) > maxTerminalInput {
		WriteProblem(w, http.StatusBadRequest, "validation failed",
			fmt.Sprintf("seq counts from 1, and data is 1 to %d bytes in base64", maxTerminalInput), audit.RequestIDFrom(r.Context()))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), inputWait)
	defer cancel()
	send := t.Type
	if body.Answer {
		send = t.Answer
	}
	if err := t.input.do(ctx, body.Seq, func() error { return send(body.Data) }); err != nil {
		h.fail(w, r, err)
		return
	}
	if s := signInFrom(r.Context()); s != nil && s.active != nil && !body.Answer {
		s.active()
	}
	w.WriteHeader(http.StatusNoContent)
}

// keepsItself says whether path is one an open terminal asks by itself, so
// that it doesn't count as its person doing something. What's typed does:
// typed says so.
func keepsItself(path string) bool {
	p := strings.Split(path, "/")
	return len(p) == 7 && p[1] == "v1" && p[2] == "deployments" && p[4] == "terminals" && (p[6] == "output" || p[6] == "input" || p[6] == "size")
}

// resize takes {"seq": n, "cols", "rows"}: the newest by seq wins, whatever
// order they come in. It isn't typing, so it doesn't keep the session open.
func (h *terminalHandler) resize(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Seq int64 `json:"seq"`
		terminal.Size
	}
	t, ok := h.session(w, r)
	if !ok || !decodeStrict(w, r, &body) {
		return
	}
	err := terminal.ErrSize
	if body.Size.Valid() {
		err = t.setSize(body.Seq, body.Size)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *terminalHandler) close(w http.ResponseWriter, r *http.Request) {
	t, ok := h.session(w, r)
	if !ok {
		return
	}
	t.Close()
	w.WriteHeader(http.StatusNoContent)
}

// fail answers an error of core/terminal's.
func (h *terminalHandler) fail(w http.ResponseWriter, r *http.Request, err error) {
	reqID := audit.RequestIDFrom(r.Context())
	var refused *terminal.Refused
	var ended *terminal.ErrEnded
	switch {
	case errors.As(err, &refused):
		status, title := http.StatusForbidden, "forbidden"
		switch refused.Reason {
		case terminal.SignedOut:
			status, title = http.StatusUnauthorized, "unauthorized"
		case terminal.InstanceGone:
			status, title = http.StatusConflict, "nothing is running"
		}
		WriteProblem(w, status, title, refused.Reason.Text(), reqID)
	case errors.As(err, &ended):
		WriteProblem(w, http.StatusGone, "the terminal ended", ended.Reason.Text(), reqID)
	case errors.Is(err, terminal.ErrNotFound):
		WriteProblem(w, http.StatusNotFound, "not found", "no such terminal is open", reqID)
	case errors.Is(err, terminal.ErrTooManyYours), errors.Is(err, terminal.ErrTooMany), errors.Is(err, errInputWaiting):
		WriteProblem(w, http.StatusTooManyRequests, "too many requests", err.Error(), reqID)
	case errors.Is(err, terminal.ErrAttached), errors.Is(err, errInputMissing):
		WriteProblem(w, http.StatusConflict, "conflict", err.Error(), reqID)
	case errors.Is(err, terminal.ErrStopping):
		WriteProblem(w, http.StatusServiceUnavailable, "service unavailable", err.Error(), reqID)
	case errors.Is(err, resource.ErrValidation):
		WriteProblem(w, http.StatusBadRequest, "validation failed", err.Error(), reqID)
	case errors.Is(err, reconcile.ErrProviderNotReady):
		WriteProblem(w, http.StatusServiceUnavailable, "service unavailable", "the application platform or sign-in is still being set up; retry shortly", reqID)
	default:
		log.Printf("api: %s %s failed (request %s): %v", r.Method, r.URL.Path, reqID, err)
		WriteProblem(w, http.StatusBadGateway, "bad gateway", "the terminal couldn't be opened; retry later, quoting the request ID", reqID)
	}
}

var (
	errInputWaiting = errors.New("too much input is waiting for an earlier piece")
	errInputMissing = errors.New("an earlier piece of input didn't arrive, or the shell takes no more now")
)

// inputOrder lets numbered pieces of input through one at a time, in order.
// The zero value starts at 1.
type inputOrder struct {
	mu      sync.Mutex
	done    int64 // the last one typed
	busy    bool
	waiting int
	moved   chan struct{} // closed when done or busy changes; nil when nobody waits
}

// do runs send once it's seq's turn, or not at all when seq was sent before.
// One that fails may be sent again.
func (o *inputOrder) do(ctx context.Context, seq int64, send func() error) error {
	o.mu.Lock()
	for seq > o.done && (o.busy || seq != o.done+1) {
		if o.waiting >= maxInputWaiting {
			o.mu.Unlock()
			return errInputWaiting
		}
		if o.moved == nil {
			o.moved = make(chan struct{})
		}
		moved := o.moved
		o.waiting++
		o.mu.Unlock()
		var err error
		select {
		case <-moved:
		case <-ctx.Done():
			err = errInputMissing
		}
		o.mu.Lock()
		o.waiting--
		if err != nil {
			o.mu.Unlock()
			return err
		}
	}
	if seq <= o.done {
		o.mu.Unlock()
		return nil
	}
	o.busy = true
	o.mu.Unlock()

	err := send()

	o.mu.Lock()
	defer o.mu.Unlock()
	o.busy = false
	if err == nil {
		o.done = seq
	}
	if o.moved != nil {
		close(o.moved)
		o.moved = nil
	}
	return err
}
