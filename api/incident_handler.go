package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Incidents (specs/028-incidents plan decisions 1, 2 and 10). The spec is
// the person's, through PUT (title, description, severity, owner,
// affected, the postmortem) and the status route (take, resolve, close,
// reopen); the status is the server's. Every change goes through the
// correlator's writer, so a person's change and an Alert joining never
// lose each other's writes, and through resource.ValidateIncidentTransition,
// the one place the lifecycle's rules are.

// Incident list pages.
const (
	defaultIncidentLimit = 100
	maxIncidentLimit     = 500
)

type incidentsHandler struct {
	incidents store.Store[resource.IncidentSpec, resource.IncidentStatus]
	comments  store.Store[resource.IncidentCommentSpec, resource.IncidentCommentStatus]
	alerts    store.Store[resource.AlertSpec, resource.AlertStatus]
	work      *reconcile.IncidentCorrelator
	// recordDenied audits a refused mutation the route's rule let
	// through (an Alert the caller can't read; another's comment).
	recordDenied dbForAudit
	now          func() time.Time
	// deliver wakes the delivery loop for an Incident with notifications
	// queued (nil: they're sent when serendipd next resumes its loop).
	deliver func(incidentID string)
	// commentMu keeps the 100-comment cap: a count and its create happen
	// together. In-process only, as serendipd is one process (a --role
	// split would need the cap in the store).
	commentMu sync.Mutex
	// tree and auditRows build the timeline (incident_timeline.go).
	tree      timelineGraph
	auditRows auditRowsFunc
	// investigations are the Incident's children for the timeline (spec
	// 029); nil leaves them out.
	investigations store.Store[resource.InvestigationSpec, resource.InvestigationStatus]
}

func (h *incidentsHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/incidents", h.list)
	mux.HandleFunc("POST /v1/incidents", h.create)
	mux.HandleFunc("GET /v1/incidents/{id}", h.get)
	mux.HandleFunc("PUT /v1/incidents/{id}", h.update)
	mux.HandleFunc("DELETE /v1/incidents/{id}", h.delete)
	mux.HandleFunc("POST /v1/incidents/{id}/status", h.status)
	mux.HandleFunc("POST /v1/incidents/{id}/alerts", h.editAlerts)
	mux.HandleFunc("GET /v1/incidents/{id}/timeline", h.timeline)
	mux.HandleFunc("GET /v1/incidents/{id}/comments", h.listComments)
	mux.HandleFunc("POST /v1/incidents/{id}/comments", h.createComment)
	mux.HandleFunc("PUT /v1/incidents/{id}/comments/{commentId}", h.updateComment)
	mux.HandleFunc("DELETE /v1/incidents/{id}/comments/{commentId}", h.deleteComment)
}

// writeIncidentErr answers an Incident write's error: a broken lifecycle
// rule is 422 with its fields, an Alert in another Incident, a closed
// Incident or the cap 409, the rest as the store's.
func writeIncidentErr(w http.ResponseWriter, r *http.Request, err error) {
	reqID := audit.RequestIDFrom(r.Context())
	var tr *transitionError
	var other *reconcile.AlertInIncidentError
	switch {
	case errors.As(err, &tr):
		writeProblem(w, Problem{Title: "not allowed in this status", Status: http.StatusUnprocessableEntity,
			Detail: tr.errs.Error(), Instance: reqID, Errors: tr.errs})
	case errors.As(err, &other):
		WriteProblem(w, http.StatusConflict, "Alert in another Incident", other.Error(), reqID)
	case errors.Is(err, reconcile.ErrIncidentClosed), errors.Is(err, reconcile.ErrIncidentFull):
		WriteProblem(w, http.StatusConflict, "conflict", err.Error(), reqID)
	default:
		writeStoreErr(w, r, err)
	}
}

// transitionError is a change the lifecycle refuses (plan decision 2),
// as opposed to a field that's wrong on its own (400).
type transitionError struct{ errs resource.FieldErrors }

func (e *transitionError) Error() string { return e.errs.Error() }

// checkTransition runs resource.ValidateIncidentTransition, marking its
// refusal as a transition's.
func checkTransition(before *resource.IncidentSpec, after resource.IncidentSpec, firing bool) error {
	err := resource.ValidateIncidentTransition(before, after, firing)
	var fe resource.FieldErrors
	if errors.As(err, &fe) {
		return &transitionError{fe}
	}
	return err
}

// list answers the caller's Incidents, newest first, filtered by status,
// severity, owner, ownerId (the Project) and labels, at most limit of
// them.
func (h *incidentsHandler) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	status, sev, owner := resource.IncidentState(q.Get("status")), resource.IncidentSeverity(q.Get("severity")), q.Get("owner")
	if status != "" && !slices.Contains([]resource.IncidentState{resource.IncidentNew, resource.IncidentActive, resource.IncidentResolved, resource.IncidentClosed}, status) {
		badRequest(w, r, "status: new, active, resolved or closed")
		return
	}
	if sev != "" && sev.Rank() == 0 {
		badRequest(w, r, "severity: high, medium, low or informational")
		return
	}
	limit := defaultIncidentLimit
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxIncidentLimit {
			badRequest(w, r, "limit: 1 to "+strconv.Itoa(maxIncidentLimit))
			return
		}
		limit = n
	}
	all, err := h.incidents.List(r.Context(), listOptions(r))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	// Filtered before authorization, so only the Incidents asked for are
	// decided.
	all = slices.DeleteFunc(all, func(i resource.Incident) bool {
		return (status != "" && i.Spec.Status != status) || (sev != "" && i.Spec.Severity != sev) || (owner != "" && i.Spec.Owner != owner)
	})
	out, err := filterReadable(r.Context(), all)
	if err != nil {
		WriteProblem(w, http.StatusInternalServerError, "authorization check failed", "the list couldn't be filtered; retry later", audit.RequestIDFrom(r.Context()))
		return
	}
	slices.SortStableFunc(out, func(a, b resource.Incident) int {
		if c := b.Status.OpenedAt.Compare(a.Status.OpenedAt); c != 0 {
			return c
		}
		return int(b.Status.Number - a.Status.Number)
	})
	if len(out) > limit {
		out = out[:limit]
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *incidentsHandler) get(w http.ResponseWriter, r *http.Request) {
	i, err := h.incidents.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, i)
}

// create opens an Incident by hand (spec scope 3): a resource document
// with metadata.ownerRefs (a Project, or none for a platform Incident) and
// spec (title, severity, optionally description, owner and affected), plus
// alertIds. The server numbers it and sets its status; it starts new, or
// active when it has an owner.
func (h *incidentsHandler) create(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if !decoded(w, r, err) {
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	var inc resource.Incident
	if !decodeResourceBody(w, r, &inc) {
		return
	}
	var extra struct {
		AlertIDs []string `json:"alertIds"`
	}
	if !decoded(w, r, json.Unmarshal(body, &extra)) {
		return
	}
	ctx := r.Context()
	// The server chooses the ID and the name (INC-<n>).
	inc.Metadata.ID, inc.Metadata.Name = "", ""
	var errs resource.FieldErrors
	if inc.Spec.Classification != "" || inc.Spec.ClassificationComment != "" {
		errs = append(errs, resource.FieldError{Field: "classification", Detail: "set when closing, through the status route"})
	}
	if inc.Spec.Resolution != nil {
		errs = append(errs, resource.FieldError{Field: "resolution", Detail: "set when resolving, through the status route"})
	}
	if len(extra.AlertIDs) > resource.MaxIncidentAlerts {
		errs = append(errs, resource.FieldError{Field: "alertIds", Detail: "at most " + strconv.Itoa(resource.MaxIncidentAlerts)})
	}
	if inc.Spec.Severity == "" && len(extra.AlertIDs) == 0 {
		errs = append(errs, resource.FieldError{Field: "severity", Detail: "required for an Incident with no Alerts: high, medium, low or informational"})
	}
	if errs != nil {
		writeFieldErrors(w, errs, audit.RequestIDFrom(ctx))
		return
	}
	if inc.Spec.Status == "" {
		inc.Spec.Status = resource.IncidentNew
		if inc.Spec.Owner != "" {
			inc.Spec.Status = resource.IncidentActive
		}
	}
	if err := checkTransition(nil, inc.Spec, false); err != nil {
		writeIncidentErr(w, r, err)
		return
	}
	alerts, ok := h.readAlerts(w, r, "", slices.Compact(slices.Sorted(slices.Values(extra.AlertIDs))))
	if !ok {
		return
	}
	inc.Status = resource.IncidentStatus{OpenedBy: audit.ActorFrom(ctx)}
	created, err := h.work.OpenByHand(ctx, inc, alerts)
	if !h.done(w, r, created.Metadata.ID, err) {
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

// readAlerts reads each Alert named, checking the caller may read it (an
// Incident copies its summary and where it fired). An Alert that's missing
// is 400; one the caller can't read is 403, audited.
func (h *incidentsHandler) readAlerts(w http.ResponseWriter, r *http.Request, incidentID string, ids []string) ([]resource.Alert, bool) {
	ctx := r.Context()
	out := make([]resource.Alert, 0, len(ids))
	for _, id := range ids {
		act := action(resource.KindAlert, "read")
		at := resource.Scope{Kind: resource.KindAlert, ID: id}
		ok, err := allowedAt(ctx, act, at)
		if err != nil {
			writeStoreErr(w, r, err)
			return nil, false
		}
		if !ok {
			h.deny(w, r, incidentID, "missing "+act.Name+" at "+at.String())
			return nil, false
		}
		a, err := h.alerts.Get(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			writeFieldErrors(w, resource.FieldErrors{{Field: "alertIds", Detail: "no Alert " + id}}, audit.RequestIDFrom(ctx))
			return nil, false
		}
		if err != nil {
			writeStoreErr(w, r, err)
			return nil, false
		}
		out = append(out, a)
	}
	return out, true
}

// deny answers 403 for a check the handler made, auditing it as a refused
// mutation of the Incident.
func (h *incidentsHandler) deny(w http.ResponseWriter, r *http.Request, incidentID, detail string) {
	reqID := audit.RequestIDFrom(r.Context())
	if h.recordDenied != nil {
		if err := h.recordDenied(r.Context(), resource.KindIncident, incidentID, "deny: "+detail); err != nil {
			logIncidentMark(r, incidentID, err)
		}
	}
	WriteProblem(w, http.StatusForbidden, "forbidden", detail, reqID)
}

// update changes what a person sets beyond the status: title, description,
// severity (pinned from then on), owner (taking a new one makes it
// active), affected, the postmortem and labels. The status, classification
// and resolution change only through the status route, so a client can't
// skip a rule by sending a whole document; a body that changes them is
// refused. Send the resourceVersion read: a stale one is 409.
func (h *incidentsHandler) update(w http.ResponseWriter, r *http.Request) {
	var body resource.Incident
	if !decodeResourceBody(w, r, &body) {
		return
	}
	id := r.PathValue("id")
	got, err := h.work.Edit(r.Context(), id, func(i *resource.Incident) (bool, error) {
		if body.Metadata.ResourceVersion != i.Metadata.ResourceVersion {
			return false, store.ErrConflict
		}
		var errs resource.FieldErrors
		if !slices.Equal(body.Metadata.OwnerRefs, i.Metadata.OwnerRefs) {
			errs = append(errs, resource.FieldError{Field: "metadata.ownerRefs", Detail: "an Incident stays where it was opened"})
		}
		b, s := body.Spec, i.Spec
		if b.Status != s.Status || b.Classification != s.Classification || b.ClassificationComment != s.ClassificationComment ||
			!resolutionEqual(b.Resolution, s.Resolution) {
			errs = append(errs, resource.FieldError{Field: "status", Detail: "status, classification and resolution change through POST /v1/incidents/{id}/status"})
		}
		if errs != nil {
			return false, errs
		}
		before := i.Spec
		after := before
		after.Title, after.Description, after.Owner, after.Affected, after.Postmortem = b.Title, b.Description, b.Owner, b.Affected, b.Postmortem
		after.Severity = b.Severity
		if after.Owner != "" && after.Owner != before.Owner && after.Status == resource.IncidentNew {
			after.Status = resource.IncidentActive
		}
		if err := resource.ValidateIncident(i.Metadata, after); err != nil {
			return false, err
		}
		if err := checkTransition(&before, after, len(i.Status.Firing()) > 0); err != nil {
			return false, err
		}
		if after.Severity != before.Severity {
			i.Status.SeverityPinned = true
			if after.Severity.Rank() > before.Severity.Rank() {
				i.Status.Notify(resource.DeliveryEventSeverityRaised, h.now().UTC())
			}
		}
		i.Spec, i.Metadata.Labels = after, body.Metadata.Labels
		i.Status.Affected = resource.IncidentAffected(i.Status.Alerts, after.Affected)
		return true, nil
	})
	if err != nil {
		writeIncidentErr(w, r, err)
		return
	}
	if got.Status.Pending() {
		h.notify(got.Metadata.ID)
	}
	writeJSON(w, http.StatusOK, got)
}

func resolutionEqual(a, b *resource.IncidentResolution) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// delete removes an Incident, with its comments when cascade=true. Its
// Alerts stay; the approval's clean-up clears their record of it.
func (h *incidentsHandler) delete(w http.ResponseWriter, r *http.Request) {
	if err := h.incidents.Delete(r.Context(), r.PathValue("id"), r.URL.Query().Get("cascade") == "true"); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// incidentStatusRequest is POST …/status's body: the status to move to,
// and what that move needs. take makes the caller the owner (and the
// Incident active, with no status given).
type incidentStatusRequest struct {
	Status                resource.IncidentState       `json:"status"`
	Take                  bool                         `json:"take"`
	Owner                 *string                      `json:"owner"`
	Classification        *string                      `json:"classification"`
	ClassificationComment *string                      `json:"classificationComment"`
	Resolution            *resource.IncidentResolution `json:"resolution"`
}

// status takes, resolves, closes or reopens an Incident (plan decision
// 2): resolving needs a summary, and a reason while an Alert fires;
// closing needs a classification, and a high true positive a postmortem.
func (h *incidentsHandler) status(w http.ResponseWriter, r *http.Request) {
	var req incidentStatusRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if req.Take && req.Owner != nil {
		badRequest(w, r, "take and owner: give one")
		return
	}
	actor := audit.ActorFrom(r.Context())
	got, err := h.work.Edit(r.Context(), r.PathValue("id"), func(i *resource.Incident) (bool, error) {
		before := i.Spec
		after := before
		switch {
		case req.Take:
			after.Owner = actor
		case req.Owner != nil:
			after.Owner = *req.Owner
		}
		if req.Classification != nil {
			after.Classification = *req.Classification
		}
		if req.ClassificationComment != nil {
			after.ClassificationComment = *req.ClassificationComment
		}
		if req.Resolution != nil {
			res := *req.Resolution
			after.Resolution = &res
		}
		after.Status = req.Status
		if after.Status == "" {
			after.Status = before.Status
			if after.Owner != "" && after.Owner != before.Owner && before.Status == resource.IncidentNew {
				after.Status = resource.IncidentActive
			}
		}
		if err := resource.ValidateIncident(i.Metadata, after); err != nil {
			return false, err
		}
		if err := checkTransition(&before, after, len(i.Status.Firing()) > 0); err != nil {
			return false, err
		}
		now := h.now().UTC()
		if after.Status != before.Status {
			switch after.Status {
			case resource.IncidentResolved:
				i.Status.ResolvedAt, i.Status.ClosedAt = &now, nil
				i.Status.Notify(resource.DeliveryEventResolved, now)
			case resource.IncidentClosed:
				i.Status.ClosedAt = &now
			case resource.IncidentActive:
				if before.Status == resource.IncidentResolved || before.Status == resource.IncidentClosed {
					i.Status.Notify(resource.DeliveryEventReopened, now)
				}
				i.Status.ResolvedAt, i.Status.ClosedAt = nil, nil
			}
		}
		changed := !incidentSpecSame(before, after)
		i.Spec = after
		return changed, nil
	})
	if err != nil {
		writeIncidentErr(w, r, err)
		return
	}
	if got.Status.Pending() {
		h.notify(got.Metadata.ID)
	}
	writeJSON(w, http.StatusOK, got)
}

// incidentSpecSame compares the fields the status route changes.
func incidentSpecSame(a, b resource.IncidentSpec) bool {
	return a.Status == b.Status && a.Owner == b.Owner && a.Classification == b.Classification &&
		a.ClassificationComment == b.ClassificationComment && resolutionEqual(a.Resolution, b.Resolution)
}

// incidentAlertsRequest is POST …/alerts's body.
type incidentAlertsRequest struct {
	Add    []string `json:"add"`
	Remove []string `json:"remove"`
}

// editAlerts adds and removes an Incident's Alerts (spec criterion 7). Each
// needs read on the Alert; one already in another Incident that isn't
// closed is 409, naming that Incident.
func (h *incidentsHandler) editAlerts(w http.ResponseWriter, r *http.Request) {
	var req incidentAlertsRequest
	if !decodeBody(w, r, &req) {
		return
	}
	id := r.PathValue("id")
	if len(req.Add)+len(req.Remove) == 0 {
		badRequest(w, r, "add or remove: at least one Alert ID")
		return
	}
	if len(req.Add) > resource.MaxIncidentAlerts || len(req.Remove) > resource.MaxIncidentAlerts {
		badRequest(w, r, "add and remove: at most "+strconv.Itoa(resource.MaxIncidentAlerts)+" each")
		return
	}
	add := slices.Compact(slices.Sorted(slices.Values(req.Add)))
	for _, x := range req.Remove {
		if slices.Contains(add, x) {
			badRequest(w, r, "Alert "+x+" is in both add and remove")
			return
		}
	}
	if _, err := h.incidents.Get(r.Context(), id); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	alerts, ok := h.readAlerts(w, r, id, add)
	if !ok {
		return
	}
	// Removing names Alerts that may be gone already: read is checked on
	// each, as the Incident's copy shows them.
	for _, x := range req.Remove {
		act, at := action(resource.KindAlert, "read"), resource.Scope{Kind: resource.KindAlert, ID: x}
		if ok, err := allowedAt(r.Context(), act, at); err != nil {
			writeStoreErr(w, r, err)
			return
		} else if !ok {
			h.deny(w, r, id, "missing "+act.Name+" at "+at.String())
			return
		}
	}
	got, err := h.work.EditAlerts(r.Context(), id, alerts, req.Remove)
	if !h.done(w, r, id, err) {
		return
	}
	writeJSON(w, http.StatusOK, got)
}

// Comments (plan decision 1): plain text, at most 100 an Incident, edited
// only by their author.

func (h *incidentsHandler) listComments(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := h.incidents.Get(r.Context(), id); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	list, err := h.comments.List(r.Context(), store.ListOptions{OwnerID: id})
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	slices.SortStableFunc(list, func(a, b resource.IncidentComment) int { return a.Metadata.CreatedAt.Compare(b.Metadata.CreatedAt) })
	if list == nil {
		list = []resource.IncidentComment{} // [], not null (T012 finding F2)
	}
	writeJSON(w, http.StatusOK, list)
}

// commentRequest is a comment's body.
type commentRequest struct {
	Text string `json:"text"`
}

func (h *incidentsHandler) createComment(w http.ResponseWriter, r *http.Request) {
	var req commentRequest
	if !decodeBody(w, r, &req) {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	c := resource.IncidentComment{
		Metadata: resource.Metadata{Name: "comment", OwnerRefs: []resource.OwnerRef{{Kind: resource.KindIncident, ID: id}}},
		Spec:     resource.IncidentCommentSpec{Text: req.Text},
		Status:   resource.IncidentCommentStatus{Author: audit.ActorFrom(ctx)},
	}
	if err := resource.ValidateIncidentComment(c.Metadata, c.Spec); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	h.commentMu.Lock()
	defer h.commentMu.Unlock()
	if _, err := h.incidents.Get(ctx, id); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	have, err := h.comments.List(ctx, store.ListOptions{OwnerID: id})
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	if len(have) >= resource.MaxIncidentComments {
		WriteProblem(w, http.StatusConflict, "too many comments",
			"an Incident holds at most "+strconv.Itoa(resource.MaxIncidentComments)+" comments", audit.RequestIDFrom(ctx))
		return
	}
	created, err := h.comments.Create(ctx, c)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

// comment reads the comment named by the path, answering 404 when it
// isn't the Incident's.
func (h *incidentsHandler) comment(w http.ResponseWriter, r *http.Request) (resource.IncidentComment, bool) {
	c, err := h.comments.Get(r.Context(), r.PathValue("commentId"))
	if err == nil && !slices.Contains(c.Metadata.OwnerRefs, resource.OwnerRef{Kind: resource.KindIncident, ID: r.PathValue("id")}) {
		err = store.ErrNotFound
	}
	if err != nil {
		writeStoreErr(w, r, err)
		return c, false
	}
	return c, true
}

// updateComment changes a comment's text. Only its author may, as in
// Sentinel; anyone else gets 403, audited.
func (h *incidentsHandler) updateComment(w http.ResponseWriter, r *http.Request) {
	var req commentRequest
	if !decodeBody(w, r, &req) {
		return
	}
	c, ok := h.comment(w, r)
	if !ok {
		return
	}
	if actor := audit.ActorFrom(r.Context()); actor != c.Status.Author {
		h.deny(w, r, r.PathValue("id"), "only a comment's author edits it")
		return
	}
	if c.Spec.Text == req.Text {
		writeJSON(w, http.StatusOK, c)
		return
	}
	c.Spec.Text = req.Text
	if err := resource.ValidateIncidentComment(c.Metadata, c.Spec); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	now := h.now().UTC()
	c.Status.EditedAt = &now
	got, err := h.comments.Update(r.Context(), c)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

// deleteComment removes a comment, through its Approval like every DELETE.
func (h *incidentsHandler) deleteComment(w http.ResponseWriter, r *http.Request) {
	c, ok := h.comment(w, r)
	if !ok {
		return
	}
	if err := h.comments.Delete(r.Context(), c.Metadata.ID, false); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// done answers err unless it's only an Alert's record of its Incident
// that failed: the Incident holds its Alerts, so that's logged, and the
// change answered.
func (h *incidentsHandler) done(w http.ResponseWriter, r *http.Request, incidentID string, err error) bool {
	switch {
	case err == nil:
		h.notify(incidentID)
		return true
	case errors.Is(err, reconcile.ErrAlertRecord):
		logIncidentMark(r, incidentID, err)
		h.notify(incidentID)
		return true
	}
	writeIncidentErr(w, r, err)
	return false
}

// notify wakes the delivery loop for the Incident; a pass with nothing
// pending sends nothing.
func (h *incidentsHandler) notify(incidentID string) {
	if h.deliver != nil && incidentID != "" {
		h.deliver(incidentID)
	}
}

func logIncidentMark(r *http.Request, incidentID string, err error) {
	log.Printf("api: %s %s: Incident %s (request %s): %v", r.Method, r.URL.Path, incidentID, audit.RequestIDFrom(r.Context()), err)
}

// incidentCorrelator is the API's own correlator, for when no alert
// evaluator runs (WithIncidentCorrelator hands over the evaluator's, so
// placing and a person's edits share one lock): it numbers Incidents
// opened by hand, finds their channels and marks their Alerts.
func incidentCorrelator(incidents store.Store[resource.IncidentSpec, resource.IncidentStatus], alerts reconcile.AlertStore,
	rules store.Store[resource.AlertRuleSpec, resource.AlertRuleStatus],
	channels store.Store[resource.NotificationChannelSpec, resource.NotificationChannelStatus],
	owners reconcile.OwnerReader, next func(ctx context.Context) (int64, error)) *reconcile.IncidentCorrelator {
	return reconcile.NewIncidentCorrelator(reconcile.IncidentCorrelatorOptions{
		Incidents: incidents, Owners: owners, Next: next, Rules: rules, Channels: channels,
		SetAlertIncident: reconcile.MarkAlert(alerts), ClearAlertIncident: reconcile.UnmarkAlert(alerts),
		Now: func() time.Time { return time.Now().UTC() },
	})
}
