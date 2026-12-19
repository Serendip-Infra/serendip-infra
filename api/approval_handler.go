package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// ApprovalHandler serves /v1/approvals (spec 019): requesting a destructive
// action, reading requests, and deciding them. The authorizing mux has
// already decided the caller may ask for, read or decide the action (and,
// for a decision, that the caller may decide at all, policy.MayDecide);
// this handler records it. Executing an approved request is the approval
// reconciler's job, never this handler's (constitution 3).
type ApprovalHandler struct {
	approvals store.Store[resource.ApprovalSpec, resource.ApprovalStatus]
	// query reads approvals through their indexes (sqlite.ListApprovals):
	// approvals only grow, so nothing here lists them all.
	query func(ctx context.Context, q sqlite.ApprovalQuery) ([]resource.Approval, error)
	tree  approvalTree
	// head returns any kind's resource name and version, or
	// store.ErrNotFound.
	head func(ctx context.Context, kind resource.Kind, id string) (string, int64, error)
	now  func() time.Time
	// nodes checks and previews the node verbs and plan applies (spec
	// 031); nil refuses them.
	nodes *approvalNodes
	// mu serialises requests, so two identical requests can't both create
	// a pending approval (one serendipd per store).
	mu sync.Mutex
}

// approvalTree is what a request reads from the resource graph.
type approvalTree interface {
	Descendants(ctx context.Context, ref graph.ResourceRef) ([]graph.ResourceRef, error)
	Ancestors(ctx context.Context, ref graph.ResourceRef) ([]graph.ResourceRef, error)
}

func (h *ApprovalHandler) Register(mux Mux) {
	mux.HandleFunc("POST /v1/approvals", h.request)
	mux.HandleFunc("GET /v1/approvals", h.list)
	mux.HandleFunc("GET /v1/approvals/{id}", h.get)
	mux.HandleFunc("POST /v1/approvals/{id}/approve", h.approve)
	mux.HandleFunc("POST /v1/approvals/{id}/reject", h.reject)
}

// approvalView is an approval as the API shows it: the removed resources'
// last specs and held principals are clean-up input, never returned
// (plan.md decision 9; spec 036), and an app's volume in a node preview is
// named only to a caller who may read it.
func approvalView(ctx context.Context, a resource.Approval) resource.Approval {
	radius := make([]resource.ApprovalRef, len(a.Status.BlastRadius))
	for i, r := range a.Status.BlastRadius {
		r.LastSpec, r.PrincipalID = nil, ""
		radius[i] = r
	}
	a.Status.BlastRadius = radius
	if p := a.Status.Preview; p != nil && p.Restore != nil {
		shown := *p
		shown.Restore = visibleRestore(ctx, *p.Restore)
		a.Status.Preview = &shown
	}
	if p := a.Status.Preview; p != nil && len(p.AppVolumes) > 0 {
		shown := *p
		shown.AppVolumes = visibleVolumes(ctx, p.AppVolumes)
		a.Status.Preview = &shown
	}
	return a
}

// visibleVolumes are vs as the caller may see them: of a volume they may
// not read, only the cluster's name for it, which Preview.Volumes has
// too; and a Component or Environment they may not read by ID alone.
func visibleVolumes(ctx context.Context, vs []resource.ApprovalVolume) []resource.ApprovalVolume {
	may := func(kind resource.Kind, id string) bool {
		ok, err := allowedAt(ctx, action(kind, "read"), resource.Scope{Kind: kind, ID: id})
		return err == nil && ok // one that's gone is hidden, not guessed
	}
	out := make([]resource.ApprovalVolume, len(vs))
	for i, v := range vs {
		if !may(resource.KindVolume, v.ID) {
			out[i] = resource.ApprovalVolume{Volume: v.Volume}
			continue
		}
		if !may(resource.KindComponent, v.Component.ID) {
			v.Component.Name = ""
		}
		if !may(resource.KindEnvironment, v.Environment.ID) {
			v.Environment.Name = ""
		}
		out[i] = v
	}
	return out
}

// request records a request for a destructive action. With every check
// allowed, policy approves it at once and the reconciler executes it; with
// any NeedsApproval, it waits for a person. Deny never gets here.
func (h *ApprovalHandler) request(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	reqID := audit.RequestIDFrom(ctx)
	caller, ok := callerFrom(ctx)
	if !ok {
		WriteProblem(w, http.StatusUnauthorized, "unauthorized", "missing or invalid bearer token", reqID)
		return
	}
	var spec resource.ApprovalSpec
	if !decodeBody(w, r, &spec) {
		return
	}
	if err := resource.ValidateApprovalSpec(spec); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	needsPerson := needsApprovalFrom(ctx)
	if needsPerson && spec.Reason == "" {
		writeStoreErr(w, r, fmt.Errorf("%w: reason: required, since this request waits for a person to approve it", resource.ErrValidation))
		return
	}
	target := spec.Action.Target
	name, version, err := h.head(ctx, target.Kind, target.ID)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	var preview *resource.ApprovalPreview
	if spec.Action.Verb != resource.ApprovalVerbDelete {
		if h.nodes == nil {
			conflict(w, r, fmt.Sprintf("%q can't be requested on this server", spec.Action.Verb))
			return
		}
		if preview, err = h.nodes.preview(ctx, spec.Action); err != nil {
			if rf, ok := errors.AsType[*deployRefusal](err); ok {
				WriteProblem(w, rf.status, rf.title, rf.detail, audit.RequestIDFrom(ctx))
				return
			}
			writeStoreErr(w, r, err)
			return
		}
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	// The target's approvals, by the target index: a handful, however many
	// approvals exist.
	sameTarget, err := h.query(ctx, sqlite.ApprovalQuery{TargetID: target.ID, Unsettled: true})
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	for _, a := range sameTarget {
		open := a.Status.Phase == resource.ApprovalPending || a.Status.Phase == resource.ApprovalApproved
		if open && a.Spec.Action.Equal(spec.Action) {
			// The same action again gets the one already open, whoever asks:
			// one open approval per action. A person who could approve an
			// agent's pending request is answered with it, and can approve
			// it rather than racing it with a second request.
			writeJSON(w, http.StatusOK, approvalView(ctx, a))
			return
		}
	}

	ref := graph.ResourceRef{Kind: target.Kind, ID: target.ID}
	radius := []resource.ApprovalRef{{Kind: target.Kind, ID: target.ID, Name: name}}
	if spec.Action.Cascade {
		below, err := h.tree.Descendants(ctx, ref)
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		for _, d := range below {
			n, _, err := h.head(ctx, d.Kind, d.ID)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				writeStoreErr(w, r, err)
				return
			}
			radius = append(radius, resource.ApprovalRef{Kind: d.Kind, ID: d.ID, Name: n})
		}
	}
	owners, err := h.tree.Ancestors(ctx, ref)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	chain := make([]resource.Scope, 0, len(owners))
	for _, o := range owners {
		chain = append(chain, resource.Scope{Kind: o.Kind, ID: o.ID})
	}

	now := h.now().UTC()
	evidence := ""
	if d := audit.PolicyDecisionFrom(ctx); d != nil {
		evidence = *d
	}
	a := resource.Approval{
		Metadata: resource.Metadata{ID: id.New(), Name: fmt.Sprintf("%s %s/%s", spec.Action.Verb, target.Kind, name)},
		Spec:     spec,
		Status: resource.ApprovalStatus{
			RequestedBy:     requesterOf(ctx, caller),
			RequestedAt:     now,
			RequestDecision: evidence,
			TargetName:      name,
			TargetVersion:   version,
			OwnerChain:      chain,
			BlastRadius:     radius,
			Preview:         preview,
		},
	}
	if needsPerson {
		a.Status.Phase = resource.ApprovalPending
		a.Status.ExpiresAt = now.Add(resource.ApprovalTTL)
		setApprovalCondition(&a, resource.ApprovalConditionDecided, resource.ConditionFalse, "AwaitingDecision",
			"waiting for a person allowed to "+string(spec.Action.Verb)+" it to approve or reject", now)
	} else {
		a.Status.Phase = resource.ApprovalApproved
		a.Status.Decision = &resource.ApprovalDecision{ByPolicy: true, At: now, Evidence: evidence}
		setApprovalCondition(&a, resource.ApprovalConditionDecided, resource.ConditionTrue, "ApprovedByPolicy", "the requester's roles allow it", now)
	}
	created, err := h.approvals.Create(ctx, a)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, approvalView(ctx, created))
}

func (h *ApprovalHandler) get(w http.ResponseWriter, r *http.Request) {
	a, err := h.approvals.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, approvalView(r.Context(), a))
}

// Paging for GET /v1/approvals.
const (
	defaultApprovalPage = 100
	maxApprovalPage     = 500
	// nextPageHeader names the cursor for the next page (?after=). It's
	// set when the page was full: there may be more.
	nextPageHeader = "Serendip-Next-After"
)

// list returns one page of the approvals the caller may read, newest
// first, filtered by ?phase=, ?targetKind= and ?targetId=, and ?requester=
// (an actor), and paged by ?limit= and ?after=. A page is cut before the
// read check, so it can hold fewer than limit; a full page names the next
// cursor in Serendip-Next-After.
func (h *ApprovalHandler) list(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	params := r.URL.Query()
	limit := defaultApprovalPage
	if v := params.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxApprovalPage {
			writeStoreErr(w, r, fmt.Errorf("%w: limit: 1 to %d", resource.ErrValidation, maxApprovalPage))
			return
		}
		limit = n
	}
	page, err := h.query(ctx, sqlite.ApprovalQuery{
		Phase:      resource.ApprovalPhase(params.Get("phase")),
		TargetKind: resource.Kind(params.Get("targetKind")),
		TargetID:   params.Get("targetId"),
		Requester:  params.Get("requester"),
		Limit:      limit,
		After:      params.Get("after"),
	})
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	readable, err := filterReadableApprovals(ctx, page)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	if len(page) == limit {
		w.Header().Set(nextPageHeader, page[len(page)-1].Metadata.ID)
	}
	out := make([]resource.Approval, len(readable))
	for i, a := range readable {
		out[i] = approvalView(ctx, a)
	}
	writeJSON(w, http.StatusOK, out)
}

// decisionBody is what approve and reject accept.
type decisionBody struct {
	Comment string `json:"comment,omitempty"`
}

func (h *ApprovalHandler) approve(w http.ResponseWriter, r *http.Request) {
	h.decide(w, r, resource.ApprovalApproved)
}

func (h *ApprovalHandler) reject(w http.ResponseWriter, r *http.Request) {
	h.decide(w, r, resource.ApprovalRejected)
}

// decide records a person's or API key's decision on a pending approval.
// The authorizer has checked they may decide it at all (MayDecide) and are
// allowed the action themselves, now.
func (h *ApprovalHandler) decide(w http.ResponseWriter, r *http.Request, to resource.ApprovalPhase) {
	ctx := r.Context()
	reqID := audit.RequestIDFrom(ctx)
	caller, ok := callerFrom(ctx)
	if !ok {
		WriteProblem(w, http.StatusUnauthorized, "unauthorized", "missing or invalid bearer token", reqID)
		return
	}
	var body decisionBody
	if !decodeOptionalBody(w, r, &body) {
		return
	}
	if err := resource.ValidateApprovalComment(body.Comment); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	a, err := h.approvals.Get(ctx, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	now := h.now().UTC()
	switch {
	case a.Status.Phase != resource.ApprovalPending:
		conflict(w, r, fmt.Sprintf("the approval is %s; only a pending approval can be decided", a.Status.Phase))
		return
	case !a.Status.ExpiresAt.IsZero() && !now.Before(a.Status.ExpiresAt):
		conflict(w, r, "the approval expired at "+a.Status.ExpiresAt.Format(time.RFC3339)+"; request it again")
		return
	}
	if err := resource.ApprovalTransition(a.Status.Phase, to); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	evidence := ""
	if d := audit.PolicyDecisionFrom(ctx); d != nil {
		evidence = *d
	}
	by := requesterOf(ctx, caller)
	a.Status.Phase = to
	a.Status.ExpiresAt = time.Time{}
	// A rejection ends it; an approval goes on to the reconciler.
	a.Status.Settled = to == resource.ApprovalRejected
	a.Status.Decision = &resource.ApprovalDecision{By: &by, At: now, Comment: body.Comment, Evidence: evidence}
	reason := "ApprovedByPerson"
	if to == resource.ApprovalRejected {
		reason = "Rejected"
	}
	setApprovalCondition(&a, resource.ApprovalConditionDecided, resource.ConditionTrue, reason, "decided by "+by.Actor, now)
	updated, err := h.approvals.Update(ctx, a)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, approvalView(ctx, updated))
}

// setApprovalCondition replaces the condition of typ, or appends it.
func setApprovalCondition(a *resource.Approval, typ string, status resource.ConditionStatus, reason, message string, at time.Time) {
	c := resource.Condition{Type: typ, Status: status, Reason: reason, Message: message, LastTransitionTime: at}
	for i := range a.Status.Conditions {
		if a.Status.Conditions[i].Type == typ {
			a.Status.Conditions[i] = c
			return
		}
	}
	a.Status.Conditions = append(a.Status.Conditions, c)
}
