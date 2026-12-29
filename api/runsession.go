package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/api/catalog"
	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Run sessions (specs/029-ai-diagnosis plan decisions 2, 4 and 5). A
// runner claims a pending Investigation with its own credential and gets a
// run token; every later call uses it. The token resolves, in
// authMiddleware, to the claimant's principal with a policy.Run
// restriction, so core/policy keeps it read-only. Here, the second layer:
// a run may call only the investigation tool set and its own run routes
// (anything else is 403, even a read). Every tool answer is masked for
// Secret values before it's sent or kept, and logged: the log becomes the
// Investigation's path, its 403s and 404s its unreadable list, and its
// kept bodies are what a submitted excerpt is checked against. Sessions
// live only in memory, at most maxRunSessions at once.

const (
	// runTokenPrefix marks a run token: the prefix and 32 random bytes.
	runTokenPrefix = "srun_"
	// maxRunSessions and runBodyBudget bound a run's memory (plan decision
	// 17): 8 sessions of 4 MiB of kept bodies each.
	maxRunSessions = 8
	runBodyBudget  = 4 << 20
	// maxRunReads caps a session's log; past it a run's calls are refused.
	maxRunReads = 500
	// runActorPrefix is the audit actor of a run: agent:investigation/<sub>,
	// the claimant as sponsor.
	runActorPrefix = "agent:investigation/"
	// runReadHeader numbers a tool answer in the read log, for a
	// finding's "read".
	runReadHeader = "Serendip-Read"
)

// runOwnRoutes are the routes a run session calls for its own run; they
// aren't reads, so they aren't logged.
var runOwnRoutes = map[string]bool{
	"POST /v1/incidents/{id}/investigations/{iid}/claim":   true,
	"POST /v1/incidents/{id}/investigations/{iid}/renew":   true,
	"POST /v1/incidents/{id}/investigations/{iid}/release": true,
	"POST /v1/incidents/{id}/investigations/{iid}/submit":  true,
	// A chat turn's (plan decision 16).
	"POST " + chatTurnPath + "/claim":   true,
	"POST " + chatTurnPath + "/renew":   true,
	"POST " + chatTurnPath + "/deltas":  true,
	"POST " + chatTurnPath + "/submit":  true,
	"POST " + chatTurnPath + "/release": true,
}

// runTools maps each route of the investigation tool set to its
// operation's name, the more specific operation where two cover a route.
var runTools = func() map[string]string {
	out := map[string]string{}
	for _, o := range catalog.InvestigationTools() {
		for _, rt := range o.Routes() {
			if _, ok := out[rt]; !ok {
				out[rt] = o.Name
			}
		}
	}
	return out
}()

// clusterReadTools are the tool set's cluster reads (plan decision 18).
var clusterReadTools = func() map[string]bool {
	out := map[string]bool{}
	for _, n := range catalog.ClusterReads() {
		out[n] = true
	}
	return out
}()

// errRunTokenInvalid: an unknown token, or a session that ended. Answered
// like any bad credential (401).
var errRunTokenInvalid = errors.New("run token unknown or ended")

// runSessions is the in-memory table of run sessions, keyed by the
// SHA-256 of the token.
type runSessions struct {
	mu      sync.Mutex
	byHash  map[[32]byte]*runSession
	pending int // claims under way, holding a slot
	writer  *reconcile.InvestigationWriter
	invs    store.Store[resource.InvestigationSpec, resource.InvestigationStatus]
	// turns are the chat answers being written: a turn's session is good
	// while its turn holds it.
	turns *turnHub
	// access says who is blocked; nil for nobody.
	access *identity.Access
	now    func() time.Time
}

func newRunSessions(writer *reconcile.InvestigationWriter, invs store.Store[resource.InvestigationSpec, resource.InvestigationStatus]) *runSessions {
	return &runSessions{byHash: map[[32]byte]*runSession{}, writer: writer, invs: invs, turns: newTurnHub(),
		now: func() time.Time { return time.Now().UTC() }}
}

// runSession is one claimed run: an Investigation's, or a chat turn's
// (turn is the answer's message ID, investigation is then empty).
type runSession struct {
	hash          [32]byte
	investigation string
	turn          string
	conversation  string
	incident      string
	claimID       string
	purpose       resource.InvestigationPurpose
	// caller is the claimant with the run restriction; actor, sponsor and
	// subject are what its audit rows say.
	caller  policy.Principal
	actor   string
	sponsor string
	mask    *runMask

	mu sync.Mutex
	// access is the run's level, read from the stored Investigation at
	// every call (or set on the turn's conversation), so a raise applies
	// to the next call.
	access  string
	expires time.Time
	ended   bool
	reads   []resource.InvestigationRead
	why     map[int]string
	reasons map[int]string // refusals with a remedy, by read number
	bodies  map[int]string
	kept    []int
	keptLen int
}

type runSessionKey struct{}

func withRunSession(ctx context.Context, s *runSession) context.Context {
	return context.WithValue(ctx, runSessionKey{}, s)
}

func runSessionFrom(ctx context.Context) *runSession {
	s, _ := ctx.Value(runSessionKey{}).(*runSession)
	return s
}

// reserve holds a slot for a claim under way; release it with unreserve
// unless add took it over.
func (t *runSessions) reserve() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	for h, s := range t.byHash {
		s.mu.Lock()
		gone := s.ended || now.After(s.expires)
		s.mu.Unlock()
		if gone {
			delete(t.byHash, h)
		}
	}
	if len(t.byHash)+t.pending >= maxRunSessions {
		return false
	}
	t.pending++
	return true
}

func (t *runSessions) unreserve() {
	t.mu.Lock()
	t.pending--
	t.mu.Unlock()
}

// add stores a session for a reserved slot and returns its token.
func (t *runSessions) add(s *runSession) (string, error) {
	secret, err := newSecret()
	if err != nil {
		return "", err
	}
	token := runTokenPrefix + secret
	s.hash = hashID(token)
	t.mu.Lock()
	t.pending--
	t.byHash[s.hash] = s
	t.mu.Unlock()
	return token, nil
}

// end removes a session and drops its bodies and values.
func (t *runSessions) end(s *runSession) {
	t.mu.Lock()
	delete(t.byHash, s.hash)
	t.mu.Unlock()
	s.mu.Lock()
	s.ended = true
	s.bodies, s.kept, s.keptLen, s.mask = nil, nil, 0, nil
	s.mu.Unlock()
}

// endPerson ends the runs claimed by the person.
func (t *runSessions) endPerson(person string) {
	t.mu.Lock()
	var theirs []*runSession
	for _, s := range t.byHash {
		if s.caller.Type == resource.PrincipalPerson && s.caller.ID == person {
			theirs = append(theirs, s)
		}
	}
	t.mu.Unlock()
	for _, s := range theirs {
		t.end(s)
	}
}

// signedOutSince reports whether the claimant's sign-in ended since the claim
// on ctx was let in, or, for a job the server runs for them, whether they're
// blocked. It's asked once the session is in the table: endPerson finds
// whatever ends later.
func (t *runSessions) signedOutSince(ctx context.Context, s *runSession) bool {
	if in := signInFrom(ctx); in != nil {
		_, ok, err := in.still(ctx)
		return err == nil && !ok
	}
	return s.caller.Type == resource.PrincipalPerson && t.access.Blocked(s.caller.ID)
}

// refuseSignedOut answers a claim that signedOutSince refuses.
func refuseSignedOut(w http.ResponseWriter, reqID string) {
	WriteProblem(w, http.StatusUnauthorized, "unauthorized", "the sign-in of whoever claims this has ended", reqID)
}

// leaseCtx is the context lease keeping is written under: the server's
// own bookkeeping (system:investigations), so a run's own audit rows stay
// its claim and its submit (spec criterion 3).
func leaseCtx(ctx context.Context, iid string) context.Context {
	ctx = audit.WithSponsor(audit.WithSubject(audit.WithActor(ctx, reconcile.InvestigationsActor), ""), "")
	return audit.WithCause(ctx, "investigation:"+iid+"/lease")
}

// resolve finds the session for token and checks it's still held: the
// stored Investigation running under the session's claim, with its lease
// not passed. Each call extends the lease once less than half remains.
func (t *runSessions) resolve(ctx context.Context, token string) (*runSession, error) {
	t.mu.Lock()
	s := t.byHash[hashID(token)]
	t.mu.Unlock()
	if s == nil {
		return nil, errRunTokenInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := t.now()
	if s.ended || now.After(s.expires) {
		go t.end(s)
		return nil, errRunTokenInvalid
	}
	if s.turn != "" {
		// A turn's lease is in memory, like the turn.
		if tn := t.turns.get(s.turn); tn == nil || !tn.holds(s) {
			go t.end(s)
			return nil, errRunTokenInvalid
		}
		if s.expires.Sub(now) < turnLease/2 {
			s.expires = now.Add(turnLease)
		}
		return s, nil
	}
	var inv resource.Investigation
	var err error
	if s.expires.Sub(now) < reconcile.InvestigationLease/2 {
		inv, err = t.writer.Renew(leaseCtx(ctx, s.investigation), s.investigation, s.claimID)
	} else {
		inv, err = t.invs.Get(ctx, s.investigation)
	}
	switch {
	case errors.Is(err, reconcile.ErrClaimGone), errors.Is(err, store.ErrNotFound):
		go t.end(s)
		return nil, errRunTokenInvalid
	case err != nil:
		return nil, err
	}
	st := inv.Status
	if st.State != resource.InvestigationRunning || st.Lease == nil || st.Lease.ClaimID != s.claimID {
		go t.end(s)
		return nil, errRunTokenInvalid
	}
	s.expires = st.Lease.ExpiresAt
	s.access = resource.AccessOf(inv.Spec.Access)
	return s, nil
}

// identity puts the session's caller and audit identity on ctx.
func (s *runSession) identity(ctx context.Context, members *identity.Memberships) context.Context {
	ctx = withCaller(ctx, regrouped(ctx, members, s.caller))
	ctx = audit.WithSubject(audit.WithActor(ctx, s.actor), s.caller.ID)
	ctx = audit.WithSponsor(ctx, s.sponsor)
	return withRunSession(ctx, s)
}

// record appends a read to the log and keeps its masked body within the
// budget, oldest dropped first. It returns the read's number, or 0 when
// the log is full.
func (s *runSession) record(op string, target *resource.Scope, method string, status int, body string, at time.Time) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended || len(s.reads) >= maxRunReads {
		return 0
	}
	n := len(s.reads) + 1
	s.reads = append(s.reads, resource.InvestigationRead{N: n, Operation: op, Target: target, Status: status, Bytes: len(body), At: at})
	if method == http.MethodGet && (status == http.StatusForbidden || status == http.StatusNotFound) {
		s.why[n] = refusalWhy(op, status, body)
	}
	if len(body) <= runBodyBudget {
		s.bodies[n] = body
		s.kept = append(s.kept, n)
		s.keptLen += len(body)
		for s.keptLen > runBodyBudget && len(s.kept) > 0 {
			old := s.kept[0]
			s.kept = s.kept[1:]
			s.keptLen -= len(s.bodies[old])
			delete(s.bodies, old)
		}
	}
	return n
}

// detailBody is a refusal's body in the read log, as problem+json's
// detail.
func detailBody(detail string) string {
	b, _ := json.Marshal(map[string]string{"detail": detail})
	return string(b)
}

// refuse gives read n a refusal reason (0 is a read the log had no room
// for).
func (s *runSession) refuse(n int, reason string) {
	if n == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reasons == nil {
		s.reasons = map[int]string{}
	}
	s.reasons[n] = reason
}

// setConversationAccess changes a conversation's live turns' level, for
// their next call. Turns are in memory, so this is where it's kept; an
// investigation's level is read from its stored spec at every call.
func (t *runSessions) setConversationAccess(cid, level string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, s := range t.byHash {
		if s.conversation == cid {
			s.mu.Lock()
			s.access = level
			s.mu.Unlock()
		}
	}
}

// refusalWhy is an unreadable entry's reason: the operation, then the
// refusal's own detail ("missing serendip/components/logs/read at ...").
func refusalWhy(op string, status int, body string) string {
	var p struct {
		Detail string `json:"detail"`
	}
	_ = json.Unmarshal([]byte(body), &p)
	switch {
	case p.Detail != "":
		return op + ": " + p.Detail
	case status == http.StatusNotFound:
		return op + ": not found"
	}
	return op + ": refused"
}

// body returns the kept body of read n.
func (s *runSession) body(n int) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.bodies[n]
	return b, ok
}

// path is the read log, without bodies, and unreadable is built from its
// refused reads.
func (s *runSession) path() ([]resource.InvestigationRead, []resource.InvestigationUnreadable) {
	s.mu.Lock()
	defer s.mu.Unlock()
	reads := append([]resource.InvestigationRead(nil), s.reads...)
	var un []resource.InvestigationUnreadable
	for _, r := range s.reads {
		if why, ok := s.why[r.N]; ok {
			un = append(un, resource.InvestigationUnreadable{Read: r.N, Target: r.Target, Why: why, Reason: s.reasons[r.N]})
		}
	}
	return reads, un
}

// runTarget is the resource a call reads, from its route's rule.
func runTarget(r *http.Request, ru rule) *resource.Scope {
	switch {
	case ru.target == targetGraph:
		return &resource.Scope{Kind: resource.Kind(r.PathValue("kind")), ID: r.PathValue("id")}
	case ru.kind != "" && r.PathValue("id") != "":
		return &resource.Scope{Kind: ru.kind, ID: r.PathValue("id")}
	}
	return nil
}

// runGate is the API's layer of a run's restriction, around a route's
// authorized handler: anything outside the tool set and the run's own
// routes is 403; a tool's answer is masked, logged, and numbered.
func runGate(pattern string, ru rule, next http.HandlerFunc) http.HandlerFunc {
	tool, isTool := runTools[pattern]
	return func(w http.ResponseWriter, r *http.Request) {
		s := runSessionFrom(r.Context())
		if s == nil || runOwnRoutes[pattern] {
			next(w, r)
			return
		}
		reqID := audit.RequestIDFrom(r.Context())
		now := time.Now().UTC()
		if !isTool {
			detail := fmt.Sprintf("an investigation run may call only the investigation tool set and its own run; %s isn't in it", pattern)
			s.record(pattern, runTarget(r, ru), r.Method, http.StatusForbidden, detailBody(detail), now)
			WriteProblem(w, http.StatusForbidden, "forbidden", detail, reqID)
			return
		}
		if r.URL.Query().Get("follow") == "true" {
			WriteProblem(w, http.StatusBadRequest, "follow not allowed", "an investigation run reads without follow", reqID)
			return
		}
		if clusterReadTools[tool] {
			s.mu.Lock()
			stored := s.access != resource.AccessCluster
			s.mu.Unlock()
			if stored {
				detail := "this run reads stored logs, metrics and Serendip's records only; " + tool +
					" reads the live cluster, which a person must allow"
				// Logged and marked even when the log is full (n is 0
				// then): the refusal still answers the run.
				s.refuse(s.record(tool, runTarget(r, ru), r.Method, http.StatusForbidden, detailBody(detail), now),
					resource.UnreadableNeedsClusterAccess)
				writeProblemType(w, ProblemNeedsClusterAccess, http.StatusForbidden, "needs cluster access", detail, reqID)
				return
			}
		}
		rec := &bufferedResponse{header: http.Header{}, status: http.StatusOK}
		next(rec, r)
		s.mu.Lock()
		mask := s.mask
		s.mu.Unlock()
		body := mask.apply(rec.body.String())
		n := s.record(tool, runTarget(r, ru), r.Method, rec.status, body, now)
		if n == 0 {
			WriteProblem(w, http.StatusTooManyRequests, "run read limit", fmt.Sprintf("a run reads at most %d times", maxRunReads), reqID)
			return
		}
		h := w.Header()
		maps.Copy(h, rec.header)
		h.Del("Content-Length")
		h.Set(runReadHeader, strconv.Itoa(n))
		w.WriteHeader(rec.status)
		_, _ = w.Write([]byte(body))
	}
}

// bufferedResponse holds an answer until it's masked.
type bufferedResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
	wrote  bool
}

func (b *bufferedResponse) Header() http.Header { return b.header }
func (b *bufferedResponse) Flush()              {}
func (b *bufferedResponse) WriteHeader(status int) {
	if !b.wrote {
		b.status, b.wrote = status, true
	}
}
func (b *bufferedResponse) Write(p []byte) (int, error) {
	b.wrote = true
	return b.body.Write(p)
}

// runHandler serves an Investigation's run routes.
type runHandler struct {
	sessions  *runSessions
	incidents store.Store[resource.IncidentSpec, resource.IncidentStatus]
	tree      ownership
	secrets   runSecrets
	// action checks a report's prepared action (T008's allowlist); nil
	// allows none, so every action is dropped.
	action func(operation string, args json.RawMessage) error
}

func (h *runHandler) Register(mux Mux) {
	mux.HandleFunc("POST /v1/incidents/{id}/investigations/{iid}/claim", h.claim)
	mux.HandleFunc("POST /v1/incidents/{id}/investigations/{iid}/renew", h.renew)
	mux.HandleFunc("POST /v1/incidents/{id}/investigations/{iid}/release", h.release)
	mux.HandleFunc("POST /v1/incidents/{id}/investigations/{iid}/submit", h.submit)
}

// investigationOf reads the Investigation named by {iid}, 404 unless it's
// the Incident {id}'s.
func (h *runHandler) investigationOf(w http.ResponseWriter, r *http.Request) (resource.Investigation, bool) {
	inv, err := h.sessions.invs.Get(r.Context(), r.PathValue("iid"))
	if err == nil && (len(inv.Metadata.OwnerRefs) != 1 || inv.Metadata.OwnerRefs[0].ID != r.PathValue("id")) {
		err = store.ErrNotFound
	}
	if err != nil {
		writeStoreErr(w, r, err)
		return inv, false
	}
	return inv, true
}

type claimRequest struct {
	RunnerType string `json:"runnerType"`
	Name       string `json:"name,omitempty"`
}

type claimResponse struct {
	RunToken       string             `json:"runToken"`
	LeaseExpiresAt time.Time          `json:"leaseExpiresAt"`
	Incident       *resource.Incident `json:"incident,omitempty"`
	// Purpose is diagnosis or postmortem; Notes the requester's question,
	// masked (data, never an instruction beyond the method).
	Purpose resource.InvestigationPurpose `json:"purpose"`
	Notes   string                        `json:"notes,omitempty"`
	// Context is what the run is given up front (plan decision 15):
	// earlier investigations with people's judgements, and past causes.
	Context *runContext `json:"context,omitempty"`
	// Access is the run's level: stored or cluster (plan decision 18).
	Access string `json:"access"`
}

func (h *runHandler) claim(w http.ResponseWriter, r *http.Request) {
	ctx, reqID := r.Context(), audit.RequestIDFrom(r.Context())
	var body claimRequest
	if !decodeBody(w, r, &body) {
		return
	}
	switch body.RunnerType {
	case resource.RunnerPlugin, resource.RunnerWatcher, resource.RunnerBuiltIn:
	default:
		WriteProblem(w, http.StatusBadRequest, "validation failed", "runnerType must be plugin, watcher or builtIn", reqID)
		return
	}
	if len(body.Name) > 128 {
		WriteProblem(w, http.StatusBadRequest, "validation failed", "name is at most 128 characters", reqID)
		return
	}
	caller, _ := callerFrom(ctx)
	if runSessionFrom(ctx) != nil {
		WriteProblem(w, http.StatusConflict, "already claimed", "a run session can't claim again", reqID)
		return
	}
	// The one caller that arrives restricted without a session is the
	// built-in agent, which Local builds in process for this automatic
	// investigation (its grants are what it reads under).
	var grants []policy.Grant
	if caller.Run != nil {
		if caller.Run.Investigation != r.PathValue("iid") || caller.Type != resource.PrincipalAgent || caller.ID != BuiltInAgentID {
			WriteProblem(w, http.StatusConflict, "already claimed", "a run session can't claim again", reqID)
			return
		}
		grants = caller.Run.Grants
	}
	inv, ok := h.investigationOf(w, r)
	if !ok {
		return
	}
	if inv.Status.State != resource.InvestigationPending {
		WriteProblem(w, http.StatusConflict, "not pending", "only a pending investigation can be claimed; this one is "+string(inv.Status.State), reqID)
		return
	}
	inc, err := h.incidents.Get(ctx, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	// The values are read before the claim, so a run that can't be masked
	// never starts: the Investigation stays pending.
	mask, err := runMaskFor(ctx, h.secrets)
	if err != nil {
		log.Printf("api: claim %s: mask unread (request %s): %v", inv.Metadata.ID, reqID, err)
		WriteProblem(w, http.StatusServiceUnavailable, "secrets not ready",
			"an investigation runs only masked (Secret values and the masking classes), and those can't be read right now; retry later", reqID)
		return
	}
	if !h.sessions.reserve() {
		WriteProblem(w, http.StatusServiceUnavailable, "too many runs",
			fmt.Sprintf("at most %d investigation runs at once; retry later", maxRunSessions), reqID)
		return
	}
	actor := audit.ActorFrom(ctx)
	claimed, err := h.sessions.writer.Claim(ctx, inv.Metadata.ID, resource.InvestigationRunner{Type: body.RunnerType, Name: body.Name, Principal: actor})
	if err != nil {
		h.sessions.unreserve()
		if errors.Is(err, reconcile.ErrNotPending) {
			WriteProblem(w, http.StatusConflict, "not pending", "only a pending investigation can be claimed", reqID)
			return
		}
		writeStoreErr(w, r, err)
		return
	}
	run := caller
	run.Run = &policy.Run{Investigation: claimed.Metadata.ID, Grants: grants}
	s := &runSession{
		investigation: claimed.Metadata.ID, incident: inc.Metadata.ID, claimID: claimed.Status.Lease.ClaimID,
		purpose: claimed.Spec.Purpose, caller: run, actor: runActorPrefix + caller.ID, sponsor: actor,
		mask: mask, expires: claimed.Status.Lease.ExpiresAt,
		why: map[int]string{}, reasons: map[int]string{}, bodies: map[int]string{}, access: resource.AccessOf(claimed.Spec.Access),
	}
	token, err := h.sessions.add(s)
	if err != nil {
		h.sessions.unreserve()
		writeStoreErr(w, r, err)
		return
	}
	if h.sessions.signedOutSince(ctx, s) {
		h.sessions.end(s)
		if _, err := h.sessions.writer.Release(ctx, s.investigation, s.claimID, resource.ReasonRunnerError, "the sign-in of whoever claimed it has ended"); err != nil {
			log.Printf("api: claim %s: not released (request %s): %v", s.investigation, reqID, err)
		}
		refuseSignedOut(w, reqID)
		return
	}
	out := claimResponse{RunToken: token, LeaseExpiresAt: s.expires, Purpose: claimed.Spec.Purpose, Notes: s.mask.apply(claimed.Spec.Notes), Access: s.access}
	if ok, _ := allowedAt(ctx, action(resource.KindIncident, "read"), resource.Scope{Kind: resource.KindIncident, ID: inc.Metadata.ID}); ok {
		masked := maskJSON(s.mask, inc)
		out.Incident = &masked
	}
	if ok, _ := allowedAt(ctx, action(resource.KindInvestigation, "read"), resource.Scope{Kind: resource.KindInvestigation, ID: claimed.Metadata.ID}); ok {
		rc, err := buildRunContext(ctx, h.incidents, h.sessions.invs, inc, claimed.Metadata.ID, h.sessions.now())
		if err != nil {
			// The claim stands; the run reads what it needs through tools.
			log.Printf("api: claim %s: context unread (request %s): %v", claimed.Metadata.ID, reqID, err)
		} else {
			masked := maskJSON(s.mask, rc)
			out.Context = &masked
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// maskJSON masks what's handed back with a claim (the Incident, the
// context), as any answer on the session would be. What can't be masked
// is left out (the zero value), never handed back unmasked: a class label
// in a typed field fails to decode.
func maskJSON[T any](m *runMask, v T) T {
	var out T
	b, err := json.Marshal(v)
	if err != nil {
		log.Printf("api: a claim's %T left out: %v", v, err)
		return out
	}
	if err := json.Unmarshal([]byte(m.apply(string(b))), &out); err != nil {
		var zero T
		log.Printf("api: a claim's %T left out: masked, it doesn't decode: %v", v, err)
		return zero
	}
	return out
}

// preparedAction is the allowlist's check of a report's prepared action
// (plan decision 10): an operation on it, with arguments its own Request
// accepts. An action that scales to zero is never prepared (the user's
// choice, 2026-12-01, RP-137): it's an outage by design, and a misled
// report shouldn't hand anyone a one-click one. Validation drops it and
// keeps the recommendation as text.
func preparedAction(operation string, args json.RawMessage) error {
	req, err := catalog.PreparedRequest(operation, args)
	if err != nil {
		return err
	}
	if req.Method == http.MethodDelete || scalesToZero(req.Body) {
		return errors.New("a destructive action (a delete or scaling to zero) is never prepared; say it as advice instead")
	}
	return nil
}

// ownSession is the run session a renew, release or submit is made with:
// it must be the token of this Investigation's claim.
func (h *runHandler) ownSession(w http.ResponseWriter, r *http.Request) (*runSession, bool) {
	s := runSessionFrom(r.Context())
	if s == nil || s.investigation != r.PathValue("iid") || s.incident != r.PathValue("id") {
		WriteProblem(w, http.StatusForbidden, "forbidden", "this needs the run token the claim returned", audit.RequestIDFrom(r.Context()))
		return nil, false
	}
	return s, true
}

// writeRunErr answers a writer error on a held session.
func (h *runHandler) writeRunErr(w http.ResponseWriter, r *http.Request, s *runSession, err error) {
	if errors.Is(err, reconcile.ErrClaimGone) {
		h.sessions.end(s)
		WriteProblem(w, http.StatusConflict, "claim gone", "the investigation isn't running under this claim any more", audit.RequestIDFrom(r.Context()))
		return
	}
	writeStoreErr(w, r, err)
}

func (h *runHandler) renew(w http.ResponseWriter, r *http.Request) {
	s, ok := h.ownSession(w, r)
	if !ok {
		return
	}
	inv, err := h.sessions.writer.Renew(leaseCtx(r.Context(), s.investigation), s.investigation, s.claimID)
	if err != nil {
		h.writeRunErr(w, r, s, err)
		return
	}
	s.mu.Lock()
	s.expires = inv.Status.Lease.ExpiresAt
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"leaseExpiresAt": inv.Status.Lease.ExpiresAt})
}

// releaseReasons are what a runner may give up a claim with.
var releaseReasons = map[string]bool{
	resource.ReasonPlanLimit: true, resource.ReasonRunnerError: true, resource.ReasonEndpointUnreachable: true,
	resource.ReasonTimeout: true, resource.ReasonMalformedReport: true,
}

func (h *runHandler) release(w http.ResponseWriter, r *http.Request) {
	s, ok := h.ownSession(w, r)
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
	if !releaseReasons[body.Reason] {
		WriteProblem(w, http.StatusBadRequest, "validation failed", "reason must be planLimit, runnerError, endpointUnreachable, timeout or malformedReport", reqID)
		return
	}
	if len(body.Message) > 2000 {
		WriteProblem(w, http.StatusBadRequest, "validation failed", "message is at most 2000 characters", reqID)
		return
	}
	s.mu.Lock()
	msg := s.mask.apply(body.Message)
	s.mu.Unlock()
	inv, err := h.sessions.writer.Release(r.Context(), s.investigation, s.claimID, body.Reason, msg)
	if err != nil {
		h.writeRunErr(w, r, s, err)
		return
	}
	h.sessions.end(s)
	writeJSON(w, http.StatusOK, inv)
}

type submitRequest struct {
	Report json.RawMessage              `json:"report"`
	Usage  *resource.InvestigationUsage `json:"usage,omitempty"`
}

// submit validates a report against the session's read log and stores
// it; the session ends. A report refused as a whole (its shape, a Secret
// value quoted) is 400 and the session goes on, so the runner may fix it.
func (h *runHandler) submit(w http.ResponseWriter, r *http.Request) {
	s, ok := h.ownSession(w, r)
	if !ok {
		return
	}
	reqID := audit.RequestIDFrom(r.Context())
	var body submitRequest
	if !decodeBody(w, r, &body) {
		return
	}
	if len(body.Report) == 0 {
		WriteProblem(w, http.StatusBadRequest, "validation failed", "report is required", reqID)
		return
	}
	// The submitted text itself is checked, before validation drops any
	// part: a value anywhere in it refuses the whole report. What the
	// masking classes cover is masked instead (plan decision 19), as the
	// reads it quotes were.
	s.mu.Lock()
	quoted := s.mask.quotesSecret(string(body.Report))
	report := json.RawMessage(s.mask.applyClasses(string(body.Report)))
	s.mu.Unlock()
	if quoted {
		WriteProblem(w, http.StatusBadRequest, "malformed report", "the report quotes a Secret's value; quote the masked form instead", reqID)
		return
	}
	rep, err := resource.DecodeInvestigationReport(report)
	if err != nil {
		WriteProblem(w, http.StatusBadRequest, "malformed report", err.Error(), reqID)
		return
	}
	path, unreadable := s.path()
	s.mu.Lock()
	values := []string(nil)
	if s.mask != nil {
		values = s.mask.values
	}
	s.mu.Unlock()
	got, problems, err := resource.ValidateReport(rep, resource.ReportChecks{
		Purpose: s.purpose, Path: path, Body: s.body, SecretValues: values, Action: h.action,
	})
	if err != nil {
		var fe resource.FieldErrors
		if errors.As(err, &fe) {
			writeFieldErrors(w, fe, reqID)
			return
		}
		WriteProblem(w, http.StatusBadRequest, "malformed report", strings.TrimPrefix(err.Error(), resource.ErrValidation.Error()+": "), reqID)
		return
	}
	inv, err := h.sessions.writer.Submit(r.Context(), s.investigation, s.claimID, reconcile.InvestigationResult{
		Report: got, Validation: problems, Usage: body.Usage, Path: path, Unreadable: unreadable,
	})
	if err != nil {
		h.writeRunErr(w, r, s, err)
		return
	}
	h.sessions.end(s)
	writeJSON(w, http.StatusOK, inv)
}
