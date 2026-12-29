package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// The built-in runner's door into the API (specs/029-ai-diagnosis plan
// decisions 8 and 12). The runner lives in serendipd's process, so it
// calls /v1 in process: it claims through the authorizing mux, then makes
// every later call with the run token through the same middleware as any
// client, so the same gate, masking and read log apply.
//
// Who claims:
//   - an on-demand investigation or a chat turn: the person who asked, as
//     they were when they asked (their roles, groups included), handed to
//     the runner as an opaque Requester. The claim route checks their
//     investigations/run as for any runner.
//   - an automatic investigation: the built-in agent, agent:serendip-ai,
//     which has no stored assignment. Local builds it in process only,
//     for an automatic investigation, with a run restriction whose grants
//     are Reader and Log Reader at the Incident's owning scope (Azure: the
//     agent's managed identity with Monitoring Reader).

// BuiltInAgentID is the built-in agent's principal ID; its actor is
// agent:serendip-ai.
const BuiltInAgentID = "serendip-ai"

// builtInGrantRoles are the built-in agent's grants at the Incident's
// owning scope.
var builtInGrantRoles = []string{policy.ReaderRoleID, policy.LogReaderRoleID}

// BuiltInRunner is the built-in runner, as the API hands it work.
type BuiltInRunner interface {
	// Connected says whether it can take work now.
	Connected(ctx context.Context) bool
	// Answer hands it a pending chat answer. It must return at once (the
	// question's request is waiting on it).
	Answer(job TurnJob)
	// Investigate hands it a pending on-demand investigation, as Answer
	// does. Automatic ones it finds itself (Local.Pending).
	Investigate(job InvestigationJob)
}

// WithBuiltInRunner lets the built-in runner answer chat turns and take
// on-demand investigations. Without it, only watchers and the plugin do.
func WithBuiltInRunner(r BuiltInRunner) ServerOption {
	return func(o *serverOptions) { o.builtIn = r }
}

// WithLocal fills l with the server's handlers, so the built-in runner can
// call the API in process.
func WithLocal(l *Local) ServerOption {
	return func(o *serverOptions) { o.local = l }
}

// Requester is who asked for a job, as the API resolved them when they
// asked. It's opaque: only the API makes one, and a zero Requester is the
// built-in agent's (automatic investigations only).
type Requester struct {
	p                       policy.Principal
	actor, subject, sponsor string
}

// requesterFrom is the caller on ctx, as a Requester.
func requesterFrom(ctx context.Context) Requester {
	p, _ := callerFrom(ctx)
	return Requester{p: p, actor: audit.ActorFrom(ctx), subject: audit.SubjectFrom(ctx), sponsor: audit.SponsorFrom(ctx)}
}

// IsZero reports whether no one asked (an automatic job).
func (q Requester) IsZero() bool { return q.p.ID == "" }

// Actor is the requester's audit actor.
func (q Requester) Actor() string { return q.actor }

// context puts the requester on ctx as the caller, in the groups they're in
// now rather than when they asked.
func (q Requester) context(ctx context.Context, members *identity.Memberships) context.Context {
	ctx = withCaller(ctx, regrouped(ctx, members, q.p))
	ctx = audit.WithSubject(audit.WithActor(ctx, q.actor), q.subject)
	return audit.WithSponsor(ctx, q.sponsor)
}

// InvestigationJob is a pending investigation for the built-in runner.
type InvestigationJob struct {
	IncidentID      string
	InvestigationID string
	Purpose         resource.InvestigationPurpose
	Trigger         resource.InvestigationTrigger
	// Notes is the requester's question: data for the runner.
	Notes string
	// As is who asked; zero for an automatic one.
	As Requester
}

// LocalResponse is an in-process call's answer.
type LocalResponse struct {
	Status int
	Header http.Header
	Body   []byte
}

// OK is a 2xx answer.
func (r LocalResponse) OK() bool { return r.Status >= 200 && r.Status <= 299 }

// LocalConnection is the built-in runner's connection, with its key.
type LocalConnection struct {
	Spec   resource.AIConnectionSpec
	APIKey string
}

// ErrNoConnection: the connection isn't set, or isn't enabled.
var ErrNoConnection = errors.New("api: the AI connection isn't enabled")

// Local is the built-in runner's in-process door to /v1. NewServer fills
// it (WithLocal); until then every call answers 503.
type Local struct {
	members   *identity.Memberships
	mu        sync.RWMutex
	v1        http.Handler
	inner     http.Handler
	invs      store.Store[resource.InvestigationSpec, resource.InvestigationStatus]
	incidents store.Store[resource.IncidentSpec, resource.IncidentStatus]
	msgs      store.Store[resource.IncidentMessageSpec, resource.IncidentMessageStatus]
	ai        *aiHandler
	now       func() time.Time
}

// NewLocal returns an unfilled Local.
func NewLocal() *Local { return &Local{} }

// fill sets the stores; NewServer sets v1 and inner after registering
// the routes, before it returns.
func (l *Local) fill(invs store.Store[resource.InvestigationSpec, resource.InvestigationStatus],
	incidents store.Store[resource.IncidentSpec, resource.IncidentStatus],
	msgs store.Store[resource.IncidentMessageSpec, resource.IncidentMessageStatus], ai *aiHandler) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.invs, l.incidents, l.msgs, l.ai, l.now = invs, incidents, msgs, ai, time.Now
}

// InvestigationEnded says whether a claimed investigation is no longer
// running (cancelled, finished, or put back by the reaper), so the
// runner stops its model at once rather than at its next call. It only
// reads.
func (l *Local) InvestigationEnded(ctx context.Context, iid string) (bool, error) {
	if !l.filled() {
		return false, nil
	}
	inv, err := l.invs.Get(ctx, iid)
	if errors.Is(err, store.ErrNotFound) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return inv.Status.State != resource.InvestigationRunning, nil
}

// TurnEnded says whether a claimed chat answer has finished (cancelled,
// or failed by its timer). It only reads.
func (l *Local) TurnEnded(ctx context.Context, mid string) (bool, error) {
	if !l.filled() {
		return false, nil
	}
	m, err := l.msgs.Get(ctx, mid)
	if errors.Is(err, store.ErrNotFound) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return m.Status.State.Finished(), nil
}

func (l *Local) filled() bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.v1 != nil && l.ai != nil
}

var notFilled = LocalResponse{Status: http.StatusServiceUnavailable, Header: http.Header{}, Body: []byte(`{"title":"not ready","detail":"the API isn't serving yet"}`)}

// Connection is the connection and its API key, read through the Secrets
// capability. ErrNoConnection when it isn't enabled with an endpoint and
// a model.
func (l *Local) Connection(ctx context.Context) (LocalConnection, error) {
	if !l.filled() {
		return LocalConnection{}, ErrNoConnection
	}
	c, ok, err := l.ai.connection(ctx)
	if err != nil {
		return LocalConnection{}, err
	}
	if !ok || !c.Spec.Enabled || c.Spec.BaseURL == "" || c.Spec.Model == "" {
		return LocalConnection{}, ErrNoConnection
	}
	key, err := l.ai.apiKey(ctx, c.Spec)
	if err != nil {
		return LocalConnection{}, fmt.Errorf("api: the AI connection's key: %w", err)
	}
	return LocalConnection{Spec: c.Spec, APIKey: key}, nil
}

// Enabled says whether the connection is enabled with an endpoint and a
// model, without reading its key.
func (l *Local) Enabled(ctx context.Context) bool {
	if !l.filled() {
		return false
	}
	c, ok, err := l.ai.connection(ctx)
	return err == nil && ok && c.Spec.Enabled && c.Spec.BaseURL != "" && c.Spec.Model != ""
}

// Pending are the automatic investigations waiting for a runner, within
// their window, oldest first.
func (l *Local) Pending(ctx context.Context) ([]InvestigationJob, error) {
	if !l.filled() {
		return nil, nil
	}
	list, err := l.invs.List(ctx, store.ListOptions{})
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(list, func(a, b resource.Investigation) int { return a.Status.RequestedAt.Compare(b.Status.RequestedAt) })
	now := l.now().UTC()
	var out []InvestigationJob
	for _, inv := range list {
		if inv.Spec.Trigger != resource.TriggerAutomatic || inv.Status.State != resource.InvestigationPending ||
			len(inv.Metadata.OwnerRefs) != 1 || !now.Before(resource.InvestigationWindowEnds(inv)) {
			continue
		}
		out = append(out, InvestigationJob{IncidentID: inv.Metadata.OwnerRefs[0].ID, InvestigationID: inv.Metadata.ID,
			Purpose: inv.Spec.Purpose, Trigger: inv.Spec.Trigger, Notes: inv.Spec.Notes})
	}
	return out, nil
}

// claimBody is the built-in runner's claim.
var claimBody = []byte(`{"runnerType":"` + resource.RunnerBuiltIn + `","name":"built-in"}`)

// ClaimInvestigation claims job's investigation for the built-in runner:
// as its requester, or, for an automatic one, as the built-in agent.
func (l *Local) ClaimInvestigation(ctx context.Context, job InvestigationJob) LocalResponse {
	if !l.filled() {
		return notFilled
	}
	path := "/v1/incidents/" + job.IncidentID + "/investigations/" + job.InvestigationID + "/claim"
	if !job.As.IsZero() {
		return l.serve(job.As.context(ctx, l.members), path)
	}
	ctx, err := l.agent(ctx, job)
	if err != nil {
		return problem(http.StatusConflict, "not automatic", err.Error())
	}
	return l.serve(ctx, path)
}

// agent is the built-in agent on ctx, restricted to job's run with its
// grants. Only an automatic investigation's own Incident is used.
func (l *Local) agent(ctx context.Context, job InvestigationJob) (context.Context, error) {
	inv, err := l.invs.Get(ctx, job.InvestigationID)
	if err != nil {
		return nil, err
	}
	if inv.Spec.Trigger != resource.TriggerAutomatic || len(inv.Metadata.OwnerRefs) != 1 || inv.Metadata.OwnerRefs[0].ID != job.IncidentID {
		return nil, errors.New("only an automatic investigation runs as the built-in agent; an on-demand one runs as its requester")
	}
	inc, err := l.incidents.Get(ctx, job.IncidentID)
	if err != nil {
		return nil, err
	}
	at := resource.RootScope
	if len(inc.Metadata.OwnerRefs) > 0 {
		at = resource.Scope{Kind: inc.Metadata.OwnerRefs[0].Kind, ID: inc.Metadata.OwnerRefs[0].ID}
	}
	grants := make([]policy.Grant, 0, len(builtInGrantRoles))
	for _, role := range builtInGrantRoles {
		grants = append(grants, policy.Grant{RoleDefinitionID: role, Scope: at})
	}
	p := policy.Principal{Type: resource.PrincipalAgent, ID: BuiltInAgentID,
		Run: &policy.Run{Investigation: inv.Metadata.ID, Grants: grants}}
	ctx = withCaller(ctx, p)
	return audit.WithSubject(audit.WithActor(ctx, identity.AgentActorPrefix+BuiltInAgentID), BuiltInAgentID), nil
}

// ClaimTurn claims job's chat answer for the built-in runner, as the
// conversation's owner.
func (l *Local) ClaimTurn(ctx context.Context, job TurnJob) LocalResponse {
	if !l.filled() {
		return notFilled
	}
	if job.As.IsZero() {
		return problem(http.StatusConflict, "no requester", "a chat answer is claimed as the person who asked")
	}
	return l.serve(job.As.context(ctx, l.members), "/v1/incidents/"+job.IncidentID+"/conversations/"+job.ConversationID+"/messages/"+job.MessageID+"/claim")
}

func (l *Local) serve(ctx context.Context, path string) LocalResponse {
	l.mu.RLock()
	inner := l.inner
	l.mu.RUnlock()
	got := serveAs(ctx, inner, http.MethodPost, path, claimBody)
	return LocalResponse{Status: got.status, Header: got.header, Body: got.body.Bytes()}
}

// Call sends one request with a run token, through the same middleware
// as any client's.
func (l *Local) Call(ctx context.Context, runToken, method, path string, body []byte) LocalResponse {
	if !l.filled() {
		return notFilled
	}
	l.mu.RLock()
	v1 := l.v1
	l.mu.RUnlock()
	rec := &bufferedResponse{header: http.Header{}, status: http.StatusOK}
	req, err := http.NewRequestWithContext(ctx, method, path, bytes.NewReader(body))
	if err != nil {
		return problem(http.StatusBadRequest, "bad request", "the request couldn't be made")
	}
	req.Header.Set("Authorization", "Bearer "+runToken)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	v1.ServeHTTP(rec, req)
	return LocalResponse{Status: rec.status, Header: rec.header, Body: rec.body.Bytes()}
}

func problem(status int, title, detail string) LocalResponse {
	b, _ := json.Marshal(map[string]string{"title": title, "detail": detail})
	return LocalResponse{Status: status, Header: http.Header{}, Body: b}
}
