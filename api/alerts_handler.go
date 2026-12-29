package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Alerts and rule silences (specs/024-alerts plan decision 12). Alerts are
// opened and resolved only by serendipd; a person reads them (scoped to
// what they may read, Alert by Alert), and acknowledges them. Silencing
// changes a rule's status, through its own action.

// Alert list pages.
const (
	defaultAlertLimit = 100
	maxAlertLimit     = 500
)

type alertsHandler struct {
	alerts store.Store[resource.AlertSpec, resource.AlertStatus]
	rules  store.Store[resource.AlertRuleSpec, resource.AlertRuleStatus]
	comps  store.Store[resource.ComponentSpec, resource.ComponentStatus]
	apps   store.Store[resource.ApplicationSpec, resource.ApplicationStatus]
	now    func() time.Time
	// evaluated is a rule's live evaluation time; nil reads none.
	evaluated func(id string) (time.Time, bool)
}

// WithRuleEvaluated lets rule responses show when each rule was last
// evaluated, live. The stored lastEvaluated is refreshed only hourly while
// a rule's value holds, since each write is an audit row (RP-080).
func WithRuleEvaluated(f func(id string) (time.Time, bool)) ServerOption {
	return func(o *serverOptions) { o.evaluated = f }
}

// withLiveEvaluated is rule with its live evaluation time, when that's
// later than the stored one.
func withLiveEvaluated(rule resource.AlertRule, evaluated func(id string) (time.Time, bool)) resource.AlertRule {
	if evaluated == nil {
		return rule
	}
	t, ok := evaluated(rule.Metadata.ID)
	if !ok || (rule.Status.LastEvaluated != nil && !t.After(*rule.Status.LastEvaluated)) {
		return rule
	}
	rule.Status.LastEvaluated = &t
	return rule
}

// liveRuleView is the rule handler's view: the live evaluation time.
func liveRuleView(evaluated func(id string) (time.Time, bool)) func(context.Context, resource.AlertRule) (any, error) {
	return func(_ context.Context, r resource.AlertRule) (any, error) {
		return withLiveEvaluated(r, evaluated), nil
	}
}

func (h *alertsHandler) register(mux Mux) {
	mux.HandleFunc("GET /v1/alerts", h.list)
	mux.HandleFunc("GET /v1/alerts/summary", h.summary)
	mux.HandleFunc("GET /v1/alerts/{id}", h.get)
	mux.HandleFunc("POST /v1/alerts/{id}/acknowledge", h.acknowledge)
	mux.HandleFunc("POST /v1/alertrules/{id}/silence", h.silence)
	mux.HandleFunc("POST /v1/alertrules/{id}/unsilence", h.unsilence)
}

func badRequest(w http.ResponseWriter, r *http.Request, detail string) {
	WriteProblem(w, http.StatusBadRequest, "validation failed", detail, audit.RequestIDFrom(r.Context()))
}

// readableAlerts is the Alerts keep accepts that the caller may read. keep
// runs first, so authorization is decided only for the Alerts asked for.
func (h *alertsHandler) readableAlerts(w http.ResponseWriter, r *http.Request, keep func(resource.Alert) bool) ([]resource.Alert, bool) {
	all, err := h.alerts.List(r.Context(), store.ListOptions{})
	if err != nil {
		writeStoreErr(w, r, err)
		return nil, false
	}
	all = slices.DeleteFunc(all, func(a resource.Alert) bool { return !keep(a) })
	out, err := filterReadable(r.Context(), all)
	if err != nil {
		WriteProblem(w, http.StatusInternalServerError, "authorization check failed", "the list couldn't be filtered; retry later", audit.RequestIDFrom(r.Context()))
		return nil, false
	}
	return out, true
}

// list answers the caller's Alerts, newest first, filtered by
// componentId, applicationId, projectId, environmentId, state or severity,
// at most limit of them.
func (h *alertsHandler) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	state, sev := q.Get("state"), resource.Severity(q.Get("severity"))
	if state != "" && state != resource.AlertFiring && state != resource.AlertResolved {
		badRequest(w, r, "state: firing or resolved")
		return
	}
	if sev != "" && !slices.Contains([]resource.Severity{resource.SeverityInfo, resource.SeverityWarning, resource.SeverityCritical}, sev) {
		badRequest(w, r, "severity: info, warning or critical")
		return
	}
	limit := defaultAlertLimit
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxAlertLimit {
			badRequest(w, r, "limit: 1 to "+strconv.Itoa(maxAlertLimit))
			return
		}
		limit = n
	}
	comp, env := q.Get("componentId"), q.Get("environmentId")
	alerts, ok := h.readableAlerts(w, r, func(a resource.Alert) bool {
		return (comp == "" || a.Spec.ComponentID == comp) && (env == "" || a.Spec.EnvironmentID == env) &&
			(state == "" || a.Status.State == state) && (sev == "" || a.Spec.Severity == sev)
	})
	if !ok {
		return
	}
	appOf, projectOf := map[string]string{}, map[string]string{}
	app, project := q.Get("applicationId"), q.Get("projectId")
	out := make([]resource.Alert, 0, len(alerts))
	for _, a := range alerts {
		if app != "" || project != "" {
			gotApp, err := h.applicationOf(r.Context(), a.Spec.ComponentID, appOf)
			if err != nil {
				writeStoreErr(w, r, err)
				return
			}
			if app != "" && gotApp != app {
				continue
			}
			if project != "" {
				gotProject, err := h.projectOf(r.Context(), gotApp, projectOf)
				if err != nil {
					writeStoreErr(w, r, err)
					return
				}
				if gotProject != project {
					continue
				}
			}
		}
		out = append(out, a)
	}
	slices.SortStableFunc(out, func(a, b resource.Alert) int { return b.Status.StartedAt.Compare(a.Status.StartedAt) })
	if len(out) > limit {
		out = out[:limit]
	}
	writeJSON(w, http.StatusOK, out)
}

// applicationOf is a Component's Application, memoised in seen. A
// Component that's gone has none.
func (h *alertsHandler) applicationOf(ctx context.Context, compID string, seen map[string]string) (string, error) {
	if compID == "" {
		return "", nil
	}
	if app, ok := seen[compID]; ok {
		return app, nil
	}
	c, err := h.comps.Get(ctx, compID)
	if errors.Is(err, store.ErrNotFound) {
		seen[compID] = ""
		return "", nil
	}
	if err != nil {
		return "", err
	}
	seen[compID] = owner(c.Metadata, resource.KindApplication)
	return seen[compID], nil
}

// projectOf is an Application's Project, memoised in seen. An Application
// that's gone, or in no Project, has none.
func (h *alertsHandler) projectOf(ctx context.Context, appID string, seen map[string]string) (string, error) {
	if appID == "" {
		return "", nil
	}
	if p, ok := seen[appID]; ok {
		return p, nil
	}
	a, err := h.apps.Get(ctx, appID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return "", err
	}
	seen[appID] = owner(a.Metadata, resource.KindProject)
	return seen[appID], nil
}

// alertSummary is the top bar's bell: the caller's firing Alerts by
// severity.
type alertSummary struct {
	Firing         map[resource.Severity]int `json:"firing"`
	Total          int                       `json:"total"`
	Unacknowledged int                       `json:"unacknowledged"`
}

func (h *alertsHandler) summary(w http.ResponseWriter, r *http.Request) {
	alerts, ok := h.readableAlerts(w, r, func(a resource.Alert) bool { return a.Status.State == resource.AlertFiring })
	if !ok {
		return
	}
	s := alertSummary{Firing: map[resource.Severity]int{resource.SeverityCritical: 0, resource.SeverityWarning: 0, resource.SeverityInfo: 0}}
	for _, a := range alerts {
		s.Firing[a.Spec.Severity]++
		s.Total++
		if a.Status.Acknowledged == nil {
			s.Unacknowledged++
		}
	}
	writeJSON(w, http.StatusOK, s)
}

func (h *alertsHandler) get(w http.ResponseWriter, r *http.Request) {
	a, err := h.alerts.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

// acknowledge records who acknowledged an Alert. Acknowledging it again
// changes nothing. Its audit row is the store's, with the actor and
// interface of the request.
func (h *alertsHandler) acknowledge(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	for attempt := 0; ; attempt++ {
		a, err := h.alerts.Get(ctx, r.PathValue("id"))
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		if a.Status.Acknowledged != nil {
			writeJSON(w, http.StatusOK, a)
			return
		}
		a.Status.Acknowledged = &resource.AlertAck{By: audit.ActorFrom(ctx), At: h.now().UTC()}
		got, err := h.alerts.Update(ctx, a)
		// The evaluator and delivery loop write Alerts too: re-read on a
		// conflict.
		if errors.Is(err, store.ErrConflict) && attempt < 2 {
			continue
		}
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, got)
		return
	}
}

// silenceRequest is POST …/silence's body.
type silenceRequest struct {
	Until  time.Time `json:"until"`
	Reason string    `json:"reason"`
}

// silence suppresses a rule's deliveries, not its Alerts, until a time
// (spec AC 8). A new silence replaces the one before.
func (h *alertsHandler) silence(w http.ResponseWriter, r *http.Request) {
	var req silenceRequest
	if !decodeBody(w, r, &req) {
		return
	}
	s := resource.AlertSilence{By: audit.ActorFrom(r.Context()), Reason: req.Reason, Until: req.Until.UTC()}
	if err := resource.ValidateSilence(s, h.now()); err != nil {
		badRequest(w, r, err.Error())
		return
	}
	h.updateRule(w, r, func(rule *resource.AlertRule) bool {
		rule.Status.Silence = &s
		return true
	})
}

// unsilence ends a rule's silence. With none it changes nothing.
func (h *alertsHandler) unsilence(w http.ResponseWriter, r *http.Request) {
	h.updateRule(w, r, func(rule *resource.AlertRule) bool {
		if rule.Status.Silence == nil {
			return false
		}
		rule.Status.Silence = nil
		return true
	})
}

// updateRule applies mutate to the stored rule's status, re-reading on a
// conflict with the evaluator's writes.
func (h *alertsHandler) updateRule(w http.ResponseWriter, r *http.Request, mutate func(*resource.AlertRule) bool) {
	ctx := r.Context()
	for attempt := 0; ; attempt++ {
		rule, err := h.rules.Get(ctx, r.PathValue("id"))
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		if !mutate(&rule) {
			writeJSON(w, http.StatusOK, withLiveEvaluated(rule, h.evaluated))
			return
		}
		got, err := h.rules.Update(ctx, rule)
		if errors.Is(err, store.ErrConflict) && attempt < 2 {
			continue
		}
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, withLiveEvaluated(got, h.evaluated))
		return
	}
}
