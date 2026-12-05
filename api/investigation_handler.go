package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/api/catalog"
	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Investigations for people (specs/029-ai-diagnosis plan decisions 1, 10,
// 13 and 15): starting one, reading them through the reader's view,
// cancelling, judging, applying a recommendation's prepared action as the
// caller, the postmortem draft, and past causes. Every state change goes
// through the Investigation writer (RP-135).

type investigationsHandler struct {
	incidents store.Store[resource.IncidentSpec, resource.IncidentStatus]
	invs      store.Store[resource.InvestigationSpec, resource.InvestigationStatus]
	writer    *reconcile.InvestigationWriter
	// inner is the authorizing mux, without the auth middleware: apply
	// serves the prepared operation through it as the caller.
	inner http.Handler
	// builtIn, when set and connected, is handed each new on-demand
	// investigation that doesn't ask for a watcher.
	builtIn BuiltInRunner
	now     func() time.Time
}

func (h *investigationsHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/incidents/{id}/investigations", h.list)
	mux.HandleFunc("POST /v1/incidents/{id}/investigations", h.start)
	mux.HandleFunc("GET /v1/incidents/{id}/investigations/{iid}", h.get)
	mux.HandleFunc("POST /v1/incidents/{id}/investigations/{iid}/cancel", h.cancel)
	mux.HandleFunc("POST /v1/incidents/{id}/investigations/{iid}/judge", h.judge)
	mux.HandleFunc("POST /v1/incidents/{id}/investigations/{iid}/access", h.access)
	mux.HandleFunc("POST /v1/incidents/{id}/investigations/{iid}/recommendations/{rid}/apply", h.apply)
	mux.HandleFunc("POST /v1/incidents/{id}/postmortem/draft", h.draft)
	mux.HandleFunc("GET /v1/incidents/{id}/history", h.history)
}

// investigationOf reads the Investigation named by {iid}, 404 unless it's
// the Incident {id}'s.
func investigationOf(w http.ResponseWriter, r *http.Request, invs store.Store[resource.InvestigationSpec, resource.InvestigationStatus]) (resource.Investigation, bool) {
	inv, err := invs.Get(r.Context(), r.PathValue("iid"))
	if err == nil && (len(inv.Metadata.OwnerRefs) != 1 || inv.Metadata.OwnerRefs[0].ID != r.PathValue("id")) {
		err = store.ErrNotFound
	}
	if err != nil {
		writeStoreErr(w, r, err)
		return inv, false
	}
	return inv, true
}

// list answers the Incident's investigations, newest first, each in the
// caller's view.
func (h *investigationsHandler) list(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	if _, err := h.incidents.Get(ctx, id); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	list, err := h.invs.List(ctx, store.ListOptions{OwnerID: id})
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	slices.SortStableFunc(list, func(a, b resource.Investigation) int { return b.Status.RequestedAt.Compare(a.Status.RequestedAt) })
	v := newReadView()
	out := make([]json.RawMessage, 0, len(list))
	for _, inv := range list {
		b, err := v.investigation(ctx, inv)
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		out = append(out, b)
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *investigationsHandler) get(w http.ResponseWriter, r *http.Request) {
	inv, ok := investigationOf(w, r, h.invs)
	if !ok {
		return
	}
	b, err := newReadView().investigation(r.Context(), inv)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, b)
}

// startRequest is a start's or a draft's body.
type startRequest struct {
	Notes         string `json:"notes,omitempty"`
	WindowMinutes int    `json:"windowMinutes,omitempty"`
	Runner        string `json:"runner,omitempty"`
	// Access cluster starts it with cluster reads: a person's act, so the
	// caller needs investigations/access/action too (plan decision 18).
	Access string `json:"access,omitempty"`
}

func (h *investigationsHandler) start(w http.ResponseWriter, r *http.Request) {
	h.create(w, r, resource.PurposeDiagnosis)
}

// draft asks for a postmortem draft (plan decision 13): an Investigation
// with purpose postmortem, on a resolved or closed Incident. Its report
// carries the draft; nothing is written to the Incident.
func (h *investigationsHandler) draft(w http.ResponseWriter, r *http.Request) {
	h.create(w, r, resource.PurposePostmortem)
}

func (h *investigationsHandler) create(w http.ResponseWriter, r *http.Request, purpose resource.InvestigationPurpose) {
	var body startRequest
	if r.ContentLength != 0 && !decodeBody(w, r, &body) {
		return
	}
	ctx := r.Context()
	inc, err := h.incidents.Get(ctx, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	if !postmortemReady(w, r, purpose, inc) {
		return
	}
	spec := resource.InvestigationSpec{Purpose: purpose, Trigger: resource.TriggerOnDemand,
		WindowMinutes: body.WindowMinutes, Notes: body.Notes, Runner: body.Runner, Access: body.Access}
	if body.Access == resource.AccessCluster && !h.mayRaise(w, r, inc) {
		return
	}
	h.startRun(w, r, inc, spec, nil)
}

// postmortemReady answers 409 for a postmortem draft of an Incident that
// isn't resolved or closed.
func postmortemReady(w http.ResponseWriter, r *http.Request, purpose resource.InvestigationPurpose, inc resource.Incident) bool {
	if purpose == resource.PurposePostmortem && inc.Spec.Status != resource.IncidentResolved && inc.Spec.Status != resource.IncidentClosed {
		WriteProblem(w, http.StatusConflict, "not resolved", "a postmortem is drafted for a resolved or closed Incident; this one is "+string(inc.Spec.Status),
			audit.RequestIDFrom(r.Context()))
		return false
	}
	return true
}

// mayRaise answers 403 unless the caller may raise a run's access at
// the Incident: a person with investigations/access/action.
func (h *investigationsHandler) mayRaise(w http.ResponseWriter, r *http.Request, inc resource.Incident) bool {
	at := resource.Scope{Kind: resource.KindIncident, ID: inc.Metadata.ID}
	ok, err := allowedAt(r.Context(), policy.Action{Name: policy.ActionInvestigationsAccess}, at)
	if err != nil {
		writeStoreErr(w, r, err)
		return false
	}
	if !ok {
		WriteProblem(w, http.StatusForbidden, "forbidden", "starting a run with cluster access needs "+policy.ActionInvestigationsAccess+
			" at "+at.String()+", and only a person holds it", audit.RequestIDFrom(r.Context()))
	}
	return ok
}

// startRun creates an on-demand investigation and hands it to the
// built-in runner when that's the one asked for. accessAt, when set, is
// when the asker raised its level (a continuing run).
func (h *investigationsHandler) startRun(w http.ResponseWriter, r *http.Request, inc resource.Incident, spec resource.InvestigationSpec, accessAt *time.Time) {
	ctx, reqID := r.Context(), audit.RequestIDFrom(r.Context())
	st := resource.InvestigationStatus{RequestedBy: audit.ActorFrom(ctx)}
	if accessAt != nil {
		st.AccessBy, st.AccessAt = st.RequestedBy, accessAt
	}
	created, err := h.writer.Create(ctx, resource.Investigation{
		Metadata: resource.Metadata{OwnerRefs: []resource.OwnerRef{{Kind: resource.KindIncident, ID: inc.Metadata.ID}}},
		Spec:     spec,
		Status:   st,
	})
	var active *reconcile.ActiveInvestigationError
	if errors.As(err, &active) {
		WriteProblem(w, http.StatusConflict, "investigation active",
			"Incident "+resource.IncidentName(inc.Status.Number)+" already has an active investigation, "+active.ID+"; cancel it or wait for it to finish", reqID)
		return
	}
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	// Any runner: the built-in one takes it only while connected. Asked for
	// by name, it's always handed over, even in the minute after its
	// endpoint was unreachable: an on-demand job carries its requester, so
	// nothing could pick it up later. With the connection enabled the
	// runner tries it, failing it with the endpoint's reason if still
	// down; with it disabled the runner drops it, and it ends as noRunner
	// (spec 029 T018).
	if h.builtIn != nil && (spec.Runner == resource.RunnerBuiltIn || (spec.Runner == "" && h.builtIn.Connected(ctx))) {
		h.builtIn.Investigate(InvestigationJob{IncidentID: inc.Metadata.ID, InvestigationID: created.Metadata.ID,
			Purpose: spec.Purpose, Trigger: resource.TriggerOnDemand, Notes: spec.Notes, As: requesterFrom(ctx)})
	}
	writeJSON(w, http.StatusCreated, created)
}

// access raises an investigation to cluster reads (plan decision 18). The
// route's action is person-only (core/policy), so no agent or run gets
// here. A pending or running one changes in place, and its run reads at
// the new level from its next call; a finished one is continued by a new
// run at cluster, with the same purpose, notes and runner (201).
func (h *investigationsHandler) access(w http.ResponseWriter, r *http.Request) {
	var req accessRequest
	if !decodeBody(w, r, &req) || !checkLevel(w, r, req) {
		return
	}
	inv, ok := investigationOf(w, r, h.invs)
	if !ok {
		return
	}
	ctx := r.Context()
	now := h.now().UTC()
	if !inv.Status.State.Active() {
		inc, err := h.incidents.Get(ctx, r.PathValue("id"))
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		if !postmortemReady(w, r, inv.Spec.Purpose, inc) {
			return
		}
		h.startRun(w, r, inc, resource.InvestigationSpec{Purpose: inv.Spec.Purpose, Trigger: resource.TriggerOnDemand,
			WindowMinutes: inv.Spec.WindowMinutes, Notes: inv.Spec.Notes, Runner: inv.Spec.Runner,
			Access: resource.AccessCluster, Continues: inv.Metadata.ID}, &now)
		return
	}
	actor := audit.ActorFrom(ctx)
	got, err := h.writer.Update(ctx, inv.Metadata.ID, func(i *resource.Investigation) (bool, error) {
		if !i.Status.State.Active() {
			return false, errFinished
		}
		if i.Spec.Access == resource.AccessCluster {
			return false, nil
		}
		i.Spec.Access = resource.AccessCluster
		i.Status.AccessBy, i.Status.AccessAt = actor, &now
		return true, nil
	})
	if errors.Is(err, errFinished) {
		WriteProblem(w, http.StatusConflict, "finished", "the investigation finished meanwhile; raise it again to continue it with a new run", audit.RequestIDFrom(ctx))
		return
	}
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

// errFinished: an investigation finished between its read and its raise.
var errFinished = errors.New("investigation finished")

// cancel ends an active investigation; its run session ends at its next
// call (resolve sees it isn't running).
func (h *investigationsHandler) cancel(w http.ResponseWriter, r *http.Request) {
	inv, ok := investigationOf(w, r, h.invs)
	if !ok {
		return
	}
	reqID := audit.RequestIDFrom(r.Context())
	if !inv.Status.State.Active() {
		WriteProblem(w, http.StatusConflict, "finished", "only a pending or running investigation can be cancelled; this one is "+string(inv.Status.State), reqID)
		return
	}
	got, err := h.writer.Cancel(r.Context(), inv.Metadata.ID, "cancelled by "+audit.ActorFrom(r.Context()))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

// judgeRequest is a judgement: verdicts by ID.
type judgeRequest struct {
	RootCauses      map[string]string `json:"rootCauses,omitempty"`
	Recommendations map[string]string `json:"recommendations,omitempty"`
}

// judge records people's verdicts on a report (plan decision 10). They're
// merged into earlier ones, with who and when, and handed to later runs'
// context.
func (h *investigationsHandler) judge(w http.ResponseWriter, r *http.Request) {
	var req judgeRequest
	if !decodeBody(w, r, &req) {
		return
	}
	reqID := audit.RequestIDFrom(r.Context())
	if len(req.RootCauses)+len(req.Recommendations) == 0 {
		badRequest(w, r, "rootCauses or recommendations: at least one verdict")
		return
	}
	inv, ok := investigationOf(w, r, h.invs)
	if !ok {
		return
	}
	if inv.Status.Report == nil {
		WriteProblem(w, http.StatusConflict, "no report", "only an investigation with a report can be judged", reqID)
		return
	}
	if errs := checkJudgements(*inv.Status.Report, req); errs != nil {
		writeFieldErrors(w, errs, reqID)
		return
	}
	actor := audit.ActorFrom(r.Context())
	got, err := h.writer.Update(r.Context(), inv.Metadata.ID, func(i *resource.Investigation) (bool, error) {
		j := judgementsOf(i)
		for k, v := range req.RootCauses {
			j.RootCauses[k] = v
		}
		for k, v := range req.Recommendations {
			j.Recommendations[k] = v
		}
		now := h.now().UTC()
		j.By, j.At = actor, &now
		return true, nil
	})
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

// judgementsOf is i's judgements, made ready to change.
func judgementsOf(i *resource.Investigation) *resource.InvestigationJudgements {
	if i.Status.Judgements == nil {
		i.Status.Judgements = &resource.InvestigationJudgements{}
	}
	j := i.Status.Judgements
	if j.RootCauses == nil {
		j.RootCauses = map[string]string{}
	}
	if j.Recommendations == nil {
		j.Recommendations = map[string]string{}
	}
	return j
}

// checkJudgements refuses a verdict on an ID the report doesn't have, or
// a verdict that isn't one.
func checkJudgements(rep resource.InvestigationReport, req judgeRequest) resource.FieldErrors {
	var errs resource.FieldErrors
	for k, v := range req.RootCauses {
		if !slices.ContainsFunc(rep.RootCauses, func(c resource.RootCause) bool { return c.ID == k }) {
			errs = append(errs, resource.FieldError{Field: "rootCauses." + k, Detail: "no root cause with this ID in the report"})
		} else if v != resource.JudgementAccepted && v != resource.JudgementRejected {
			errs = append(errs, resource.FieldError{Field: "rootCauses." + k, Detail: "accepted or rejected"})
		}
	}
	for k, v := range req.Recommendations {
		if !slices.ContainsFunc(rep.Recommendations, func(c resource.Recommendation) bool { return c.ID == k }) {
			errs = append(errs, resource.FieldError{Field: "recommendations." + k, Detail: "no recommendation with this ID in the report"})
		} else if v != resource.JudgementApplied && v != resource.JudgementDismissed && v != resource.JudgementSuggested {
			errs = append(errs, resource.FieldError{Field: "recommendations." + k, Detail: "applied, dismissed or suggested"})
		}
	}
	slices.SortFunc(errs, func(a, b resource.FieldError) int { return strings.Compare(a.Field, b.Field) })
	return errs
}

// applyResult is an apply's answer: what was sent, and the route's own
// answer.
type applyResult struct {
	Operation string          `json:"operation"`
	Method    string          `json:"method"`
	Path      string          `json:"path"`
	Status    int             `json:"status"`
	Response  json.RawMessage `json:"response,omitempty"`
}

// apply serves a recommendation's prepared action as the caller (plan
// decision 10): through the authorizing mux, so their roles, their policy
// decision and the ordinary route decide it, with the investigation as
// the audit row's cause (sendPrepared). On 2xx the recommendation is
// marked applied.
func (h *investigationsHandler) apply(w http.ResponseWriter, r *http.Request) {
	ctx, reqID := r.Context(), audit.RequestIDFrom(r.Context())
	inv, ok := investigationOf(w, r, h.invs)
	if !ok {
		return
	}
	rid := r.PathValue("rid")
	var rec *resource.Recommendation
	if inv.Status.Report != nil {
		if k := slices.IndexFunc(inv.Status.Report.Recommendations, func(x resource.Recommendation) bool { return x.ID == rid }); k >= 0 {
			rec = &inv.Status.Report.Recommendations[k]
		}
	}
	if rec == nil {
		WriteProblem(w, http.StatusNotFound, "not found", "the report has no recommendation "+rid, reqID)
		return
	}
	if rec.Action == nil {
		WriteProblem(w, http.StatusConflict, "nothing to apply", "recommendation "+rid+" has no prepared action; it's advice only", reqID)
		return
	}
	ctx = audit.WithCause(ctx, "investigation:"+inv.Metadata.ID+"/recommendation:"+rid)
	res, ok := sendPrepared(ctx, w, h.inner, *rec.Action)
	if !ok {
		return
	}
	h.markApplied(ctx, inv.Metadata.ID, rid)
	writeJSON(w, http.StatusOK, res)
}

// sendPrepared serves a prepared action as the caller on ctx, through the
// authorizing mux (plan decision 10), and returns the route's answer. A
// refusal, a failure, or an action that isn't on the allowlist is
// answered here, and ok is false.
//
// A destructive action (constitution 5: a delete, or scaling to zero) is
// never sent. Serendip's Approvals carry only deletes, and the allowlist
// holds none, so it's refused rather than filed as an Approval it can't
// carry out (RP-137).
func sendPrepared(ctx context.Context, w http.ResponseWriter, inner http.Handler, a resource.PreparedAction) (applyResult, bool) {
	reqID := audit.RequestIDFrom(ctx)
	req, err := catalog.PreparedRequest(a.Operation, a.Args)
	if err != nil {
		WriteProblem(w, http.StatusConflict, "not applicable", err.Error(), reqID)
		return applyResult{}, false
	}
	if destructive(req) {
		WriteProblem(w, http.StatusConflict, "destructive", destructiveRefusal, reqID)
		return applyResult{}, false
	}
	got := serveAs(ctx, inner, req.Method, req.Path, req.Body)
	if got.status < 200 || got.status > 299 {
		passThrough(w, got)
		return applyResult{}, false
	}
	return applyResult{Operation: a.Operation, Method: req.Method, Path: req.Path,
		Status: got.status, Response: rawJSON(got.body.Bytes())}, true
}

// serveAs sends one request through the authorizing mux as the caller on
// ctx.
func serveAs(ctx context.Context, inner http.Handler, method, path string, body []byte) *bufferedResponse {
	rec := &bufferedResponse{header: http.Header{}, status: http.StatusOK}
	req, err := http.NewRequestWithContext(ctx, method, path, bytes.NewReader(body))
	if err != nil {
		rec.status = http.StatusInternalServerError
		return rec
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	inner.ServeHTTP(rec, req)
	return rec
}

// passThrough answers with the route's own refusal or failure.
func passThrough(w http.ResponseWriter, got *bufferedResponse) {
	for k, v := range got.header {
		if k != "Content-Length" {
			w.Header()[k] = v
		}
	}
	w.WriteHeader(got.status)
	_, _ = w.Write(got.body.Bytes())
}

// markApplied records that the recommendation was applied, by whom. A
// failure here leaves the change made, so it's logged, not answered.
func (h *investigationsHandler) markApplied(ctx context.Context, iid, rid string) {
	actor := audit.ActorFrom(ctx)
	_, err := h.writer.Update(ctx, iid, func(i *resource.Investigation) (bool, error) {
		j := judgementsOf(i)
		now := h.now().UTC()
		j.Recommendations[rid], j.By, j.At = resource.JudgementApplied, actor, &now
		return true, nil
	})
	if err != nil {
		log.Printf("api: investigation %s: recommendation %s applied but not marked: %v", iid, rid, err)
	}
}

// rawJSON is b when it's JSON, else nothing.
func rawJSON(b []byte) json.RawMessage {
	if len(b) == 0 || !json.Valid(b) {
		return nil
	}
	return json.RawMessage(slices.Clone(b))
}

// scalesToZero says whether a request body sets a replica count to zero
// anywhere (a Deployment's overrides, a Component's config): destructive
// under constitution 5.
func scalesToZero(body []byte) bool {
	if len(body) == 0 {
		return false
	}
	var v any
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	if d.Decode(&v) != nil {
		return false
	}
	var walk func(v any) bool
	walk = func(v any) bool {
		switch x := v.(type) {
		case map[string]any:
			for k, e := range x {
				if n, ok := e.(json.Number); ok && strings.Contains(strings.ToLower(k), "replicas") && n.String() == "0" {
					return true
				}
				if walk(e) {
					return true
				}
			}
		case []any:
			return slices.ContainsFunc(x, walk)
		}
		return false
	}
	return walk(v)
}

// history answers past causes (plan decision 15, criterion 14): closed
// Incidents of the last 90 days sharing a rule or a Component, filtered to
// what the caller may read.
func (h *investigationsHandler) history(w http.ResponseWriter, r *http.Request) {
	inc, err := h.incidents.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	causes, err := pastCauses(r.Context(), h.incidents, h.invs, inc, h.now().UTC())
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	if causes == nil {
		causes = []resource.PastCause{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"incidentId": inc.Metadata.ID, "causes": causes})
}

// pastCauses picks the caller's readable candidates before PastCauses
// ranks them, so the cap counts only Incidents they may see, and reads
// investigations only for the Incidents kept.
func pastCauses(ctx context.Context, incidents store.Store[resource.IncidentSpec, resource.IncidentStatus],
	invs store.Store[resource.InvestigationSpec, resource.InvestigationStatus], inc resource.Incident, now time.Time) ([]resource.PastCause, error) {
	all, err := incidents.List(ctx, store.ListOptions{})
	if err != nil {
		return nil, err
	}
	var cands []resource.PastIncident
	for _, p := range all {
		if p.Spec.Status != resource.IncidentClosed || p.Status.ClosedAt == nil || now.Sub(*p.Status.ClosedAt) > resource.PastCausesWindow {
			continue
		}
		ok, err := allowedAt(ctx, action(resource.KindIncident, "read"), resource.Scope{Kind: resource.KindIncident, ID: p.Metadata.ID})
		if err != nil {
			return nil, err
		}
		if ok {
			cands = append(cands, resource.PastIncident{Incident: p})
		}
	}
	picked := resource.PastCauses(now, inc, cands)
	if len(picked) == 0 {
		return nil, nil
	}
	cands = cands[:0]
	for _, c := range picked {
		p, err := incidents.Get(ctx, c.IncidentID)
		if err != nil {
			return nil, err
		}
		list, err := invs.List(ctx, store.ListOptions{OwnerID: c.IncidentID})
		if err != nil {
			return nil, err
		}
		cands = append(cands, resource.PastIncident{Incident: p, Investigations: list})
	}
	return resource.PastCauses(now, inc, cands), nil
}

// runContext is what a run is given up front with its claim (plan
// decision 15), beyond the Incident: earlier investigations' reports with
// people's judgements, and past causes.
type runContext struct {
	Earlier    []earlierInvestigation `json:"earlier"`
	PastCauses []resource.PastCause   `json:"pastCauses"`
}

// earlierInvestigation is a finished investigation of the same Incident,
// as a later run sees it.
type earlierInvestigation struct {
	ID              string       `json:"id"`
	Purpose         string       `json:"purpose"`
	State           string       `json:"state"`
	Reason          string       `json:"reason,omitempty"`
	FinishedAt      *time.Time   `json:"finishedAt,omitempty"`
	Summary         string       `json:"summary,omitempty"`
	RootCauses      []judgedItem `json:"rootCauses,omitempty"`
	Recommendations []judgedItem `json:"recommendations,omitempty"`
}

// judgedItem is a cause or a recommendation with its verdict, if any.
type judgedItem struct {
	ID        string `json:"id"`
	Text      string `json:"text"`
	Judgement string `json:"judgement,omitempty"`
}

// buildRunContext assembles a run's context for Incident inc, except the
// Investigation self.
func buildRunContext(ctx context.Context, incidents store.Store[resource.IncidentSpec, resource.IncidentStatus],
	invs store.Store[resource.InvestigationSpec, resource.InvestigationStatus], inc resource.Incident, self string, now time.Time) (runContext, error) {
	out := runContext{Earlier: []earlierInvestigation{}}
	list, err := invs.List(ctx, store.ListOptions{OwnerID: inc.Metadata.ID})
	if err != nil {
		return out, err
	}
	slices.SortStableFunc(list, func(a, b resource.Investigation) int { return a.Status.RequestedAt.Compare(b.Status.RequestedAt) })
	for _, iv := range list {
		if iv.Metadata.ID == self || !iv.Status.State.Finished() {
			continue
		}
		e := earlierInvestigation{ID: iv.Metadata.ID, Purpose: string(iv.Spec.Purpose), State: string(iv.Status.State),
			Reason: iv.Status.Reason, FinishedAt: iv.Status.FinishedAt}
		j := iv.Status.Judgements
		if rep := iv.Status.Report; rep != nil {
			e.Summary = rep.Summary
			for _, c := range rep.RootCauses {
				it := judgedItem{ID: c.ID, Text: c.Statement}
				if j != nil {
					it.Judgement = j.RootCauses[c.ID]
				}
				e.RootCauses = append(e.RootCauses, it)
			}
			for _, c := range rep.Recommendations {
				it := judgedItem{ID: c.ID, Text: c.Title}
				if j != nil {
					it.Judgement = j.Recommendations[c.ID]
				}
				e.Recommendations = append(e.Recommendations, it)
			}
		}
		out.Earlier = append(out.Earlier, e)
	}
	out.PastCauses, err = pastCauses(ctx, incidents, invs, inc, now)
	if out.PastCauses == nil {
		out.PastCauses = []resource.PastCause{}
	}
	return out, err
}

// readView builds an investigation as the caller may see it (plan
// decision 12, criterion 11): a finding, a path entry or an unreadable
// entry whose read the caller couldn't make themselves shows as
// {hidden: true, kind}, with no excerpt, note or ID.
type readView struct {
	seen map[check]bool
}

func newReadView() *readView { return &readView{seen: map[check]bool{}} }

// operationRules maps each operation, and each route pattern a refused
// call is logged under, to the route's rule.
var operationRules = sync.OnceValue(func() map[string]rule {
	table := routeTable()
	out := map[string]rule{}
	for _, o := range catalog.Operations() {
		if rts := o.Routes(); len(rts) > 0 {
			if ru, ok := table[rts[0]]; ok {
				out[o.Name] = ru
			}
		}
	}
	for p, ru := range table {
		out[p] = ru
	}
	return out
})

// visible says whether the caller may make read rd themselves: the
// route's own check, at the read's target.
func (v *readView) visible(ctx context.Context, rd resource.InvestigationRead) (bool, error) {
	ru, ok := operationRules()[rd.Operation]
	switch {
	case !ok:
		return false, nil
	case ru.authOnly || ru.list:
		return true, nil
	}
	var c check
	switch {
	case ru.target == targetRoot:
		c = check{ru.action, resource.RootScope}
	case rd.Target == nil:
		return false, nil
	case ru.target == targetGraph:
		c = check{action(rd.Target.Kind, "read"), *rd.Target}
	default:
		c = check{ru.action, *rd.Target}
	}
	if got, ok := v.seen[c]; ok {
		return got, nil
	}
	ok, err := allowedAt(ctx, c.action, c.scope)
	if err != nil {
		return false, err
	}
	v.seen[c] = ok
	return ok, nil
}

// refusalVisible says whether the caller may see that read rd was
// refused, and why: a refused read holds no data, only the reason, so a
// caller who may read its target sees it even when they couldn't make it
// (a person without Log Reader sees that the run couldn't read logs;
// criterion 11, found live in spec 029 T017).
func (v *readView) refusalVisible(ctx context.Context, rd resource.InvestigationRead) (bool, error) {
	if rd.Status < 400 || rd.Target == nil {
		return false, nil
	}
	c := check{action(rd.Target.Kind, "read"), *rd.Target}
	if got, ok := v.seen[c]; ok {
		return got, nil
	}
	ok, err := allowedAt(ctx, c.action, c.scope)
	if err != nil {
		return false, err
	}
	v.seen[c] = ok
	return ok, nil
}

// hiddenEntry is what replaces a finding or an entry the caller can't
// see.
type hiddenEntry struct {
	N      int           `json:"n,omitempty"`
	Read   int           `json:"read,omitempty"`
	Hidden bool          `json:"hidden"`
	Kind   resource.Kind `json:"kind,omitempty"`
}

// investigation renders inv for the caller.
func (v *readView) investigation(ctx context.Context, inv resource.Investigation) (json.RawMessage, error) {
	byN := map[int]resource.InvestigationRead{}
	// shown: the caller may make the read, so its findings show too.
	// listed: the path and unreadable entries show (shown, or a refusal
	// of a target the caller may read).
	shown, listed := map[int]bool{}, map[int]bool{}
	for _, rd := range inv.Status.Path {
		byN[rd.N] = rd
		ok, err := v.visible(ctx, rd)
		if err != nil {
			return nil, err
		}
		shown[rd.N] = ok
		if !ok {
			if ok, err = v.refusalVisible(ctx, rd); err != nil {
				return nil, err
			}
		}
		listed[rd.N] = ok
	}
	kindOf := func(n int) resource.Kind {
		if t := byN[n].Target; t != nil {
			return t.Kind
		}
		return ""
	}
	type view struct {
		resource.Investigation
		Status struct {
			resource.InvestigationStatus
			Path       []any       `json:"path,omitempty"`
			Unreadable []any       `json:"unreadable,omitempty"`
			Report     *reportView `json:"report,omitempty"`
		} `json:"status"`
	}
	var out view
	out.Investigation = inv
	out.Status.InvestigationStatus = inv.Status
	for _, rd := range inv.Status.Path {
		if listed[rd.N] {
			out.Status.Path = append(out.Status.Path, rd)
		} else {
			out.Status.Path = append(out.Status.Path, hiddenEntry{N: rd.N, Hidden: true, Kind: kindOf(rd.N)})
		}
	}
	for _, u := range inv.Status.Unreadable {
		if listed[u.Read] {
			out.Status.Unreadable = append(out.Status.Unreadable, u)
		} else {
			out.Status.Unreadable = append(out.Status.Unreadable, hiddenEntry{Read: u.Read, Hidden: true, Kind: kindOf(u.Read)})
		}
	}
	if rep := inv.Status.Report; rep != nil {
		findings := func(fs []resource.Finding) []any {
			var res []any
			for _, f := range fs {
				if shown[f.Read] {
					res = append(res, f)
				} else {
					res = append(res, hiddenEntry{Read: f.Read, Hidden: true, Kind: kindOf(f.Read)})
				}
			}
			return res
		}
		rv := &reportView{InvestigationReport: *rep}
		for _, c := range rep.RootCauses {
			rv.RootCauses = append(rv.RootCauses, rootCauseView{RootCause: c, Findings: findings(c.Findings)})
		}
		for _, c := range rep.ExcludedCauses {
			rv.ExcludedCauses = append(rv.ExcludedCauses, excludedCauseView{ExcludedCause: c, Findings: findings(c.Findings)})
		}
		for _, rec := range rep.Recommendations {
			rv.Recommendations = append(rv.Recommendations, recommendationView{Recommendation: rec, Request: preparedView(rec.Action)})
		}
		out.Status.Report = rv
	}
	return json.Marshal(out)
}

// reportView, rootCauseView and excludedCauseView are a report with its
// findings in the caller's view.
type reportView struct {
	resource.InvestigationReport
	RootCauses      []rootCauseView      `json:"rootCauses,omitempty"`
	ExcludedCauses  []excludedCauseView  `json:"excludedCauses,omitempty"`
	Recommendations []recommendationView `json:"recommendations,omitempty"`
}

type rootCauseView struct {
	resource.RootCause
	Findings []any `json:"findings,omitempty"`
}

type excludedCauseView struct {
	resource.ExcludedCause
	Findings []any `json:"findings,omitempty"`
}

// recommendationView is a recommendation with the request apply would
// send for its prepared action, so a client shows it before Apply (plan
// decision 10) without building it from the catalogue itself.
type recommendationView struct {
	resource.Recommendation
	Request *preparedRequestView `json:"request,omitempty"`
}

// preparedRequestView is what apply would send, or why it won't.
type preparedRequestView struct {
	Method string          `json:"method,omitempty"`
	Path   string          `json:"path,omitempty"`
	Body   json.RawMessage `json:"body,omitempty"`
	// Refused says why apply won't send it: not on the allowlist, bad
	// args, or destructive.
	Refused string `json:"refused,omitempty"`
}

// preparedView is the request apply would send for a, the same checks as
// sendPrepared's; nil when there's no action.
func preparedView(a *resource.PreparedAction) *preparedRequestView {
	if a == nil {
		return nil
	}
	req, err := catalog.PreparedRequest(a.Operation, a.Args)
	if err != nil {
		return &preparedRequestView{Refused: err.Error()}
	}
	v := &preparedRequestView{Method: req.Method, Path: req.Path, Body: rawJSON(req.Body)}
	if destructive(req) {
		v.Refused = destructiveRefusal
	}
	return v
}

// destructive says whether apply refuses req under constitution 5.
func destructive(req catalog.Request) bool {
	return req.Method == http.MethodDelete || scalesToZero(req.Body)
}

const destructiveRefusal = "this action is destructive (a delete or scaling to zero), so apply won't send it; it needs an Approval, which Serendip files only for a delete you ask for yourself"
