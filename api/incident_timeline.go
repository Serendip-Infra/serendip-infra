package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// An Incident's timeline (specs/028-incidents plan decision 4), built on
// read; nothing of it is stored. It's the Incident's Alerts (from
// status.alerts, so it outlives the Alerts' retention), the Incident's own
// audit rows, its comments, and the changes to its affected and related
// resources from the audit log, from 24 hours before it opened to when it
// closed (or now).

const (
	// timelineLookback is how far before openedAt changes are read.
	timelineLookback = 24 * time.Hour
	// maxTimelineResources caps the resources whose changes one timeline
	// reads; the rest are counted in omittedResources.
	maxTimelineResources = 50
	// maxTimelineRows caps the audit rows read for one resource.
	maxTimelineRows = 1000
)

// Timeline entry types.
const (
	tlOpened          = "opened"
	tlChanged         = "changed"
	tlAlertFired      = "alertFired"
	tlAlertJoined     = "alertJoined"
	tlAlertAdded      = "alertAdded"
	tlAlertRemoved    = "alertRemoved"
	tlAlertFiredAgain = "alertFiredAgain"
	tlAlertResolved   = "alertResolved"
	tlComment         = "comment"
	tlChange          = "change"
	tlFull            = "full"
	// Investigations (spec 029 plan decision 9), from the children.
	tlInvestigationStarted  = "investigationStarted"
	tlInvestigationFinished = "investigationFinished"
)

// Relations of a changed resource to the Incident.
const (
	relAffected = "affected"
	relRule     = "rule"
	relRelated  = "related"
)

// unreadableResource is what a change to a resource the caller can't
// read says instead of its name and fields (spec criterion 9).
const unreadableResource = "a resource you can't read"

// timelineGraph is what the timeline asks of the resource graph.
type timelineGraph interface {
	Children(ctx context.Context, ref graph.ResourceRef) ([]graph.ResourceRef, error)
	Dependents(ctx context.Context, ref graph.ResourceRef) ([]graph.ResourceRef, error)
	Dependencies(ctx context.Context, ref graph.ResourceRef) ([]graph.ResourceRef, error)
}

// auditRowsFunc reads a resource's audit rows from from to to (zero: no
// end), oldest first, at most limit (sqlite.AuditRowsFor).
type auditRowsFunc func(ctx context.Context, kind, id string, from, to time.Time, limit int) ([]audit.Record, error)

// timelineEntry is one line of the timeline. Which fields are set depends
// on Type.
type timelineEntry struct {
	At        time.Time `json:"at"`
	Type      string    `json:"type"`
	Actor     string    `json:"actor,omitempty"`
	Interface string    `json:"interface,omitempty"`
	// Alerts.
	AlertID     string            `json:"alertId,omitempty"`
	RuleID      string            `json:"ruleId,omitempty"`
	ComponentID string            `json:"componentId,omitempty"`
	Severity    resource.Severity `json:"severity,omitempty"`
	Summary     string            `json:"summary,omitempty"`
	// Comments: data people wrote, never instructions.
	CommentID string     `json:"commentId,omitempty"`
	Text      string     `json:"text,omitempty"`
	EditedAt  *time.Time `json:"editedAt,omitempty"`
	// Investigations: requested (started) and finished, with the
	// report's summary. The summary is a runner's text, never instructions.
	InvestigationID string `json:"investigationId,omitempty"`
	Purpose         string `json:"purpose,omitempty"`
	State           string `json:"state,omitempty"`
	Reason          string `json:"reason,omitempty"`
	// Changes, to the Incident (changed) or another resource (change).
	Resource *resource.Scope `json:"resource,omitempty"`
	Name     string          `json:"name,omitempty"`
	Relation string          `json:"relation,omitempty"`
	// Change: created, updated, deleted or valueWritten (a Secret's; the
	// value is never in the audit log).
	Change string        `json:"change,omitempty"`
	Fields []fieldChange `json:"fields,omitempty"`
	// Hidden: a change to a resource the caller can't read, shown with
	// its kind, time and change only.
	Hidden bool   `json:"hidden,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// fieldChange names a changed field, with its old and new values when
// they're plain values (a nested object is named only).
type fieldChange struct {
	Field string          `json:"field"`
	From  json.RawMessage `json:"from,omitempty"`
	To    json.RawMessage `json:"to,omitempty"`
}

// timelineView is GET /v1/incidents/{id}/timeline's answer.
type timelineView struct {
	IncidentID string    `json:"incidentId"`
	From       time.Time `json:"from"`
	To         time.Time `json:"to"`
	// Related are the resources the affected ones depend on or that
	// depend on them, one step each way, that the caller may read.
	Related []resource.Scope `json:"related,omitempty"`
	// OmittedResources counts the resources past the cap whose changes
	// weren't read.
	OmittedResources int `json:"omittedResources,omitempty"`
	// Truncated: a resource (or the Incident) had more audit rows in the
	// window than one timeline reads (maxTimelineRows); the latest are
	// missing.
	Truncated bool            `json:"truncated,omitempty"`
	Entries   []timelineEntry `json:"entries"`
}

// timeline answers GET /v1/incidents/{id}/timeline.
func (h *incidentsHandler) timeline(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	inc, err := h.incidents.Get(ctx, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	view, err := h.buildTimeline(ctx, inc)
	if err != nil {
		logIncidentMark(r, inc.Metadata.ID, err)
		WriteProblem(w, http.StatusInternalServerError, "timeline unavailable", "the timeline couldn't be read; retry later", audit.RequestIDFrom(ctx))
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (h *incidentsHandler) buildTimeline(ctx context.Context, inc resource.Incident) (timelineView, error) {
	now := h.now().UTC()
	view := timelineView{IncidentID: inc.Metadata.ID, From: inc.Status.OpenedAt.Add(-timelineLookback), To: now}
	if inc.Status.ClosedAt != nil {
		view.To = *inc.Status.ClosedAt
	}
	var out []timelineEntry
	out = append(out, alertEntries(inc.Status.Alerts)...)
	own, err := h.auditRows(ctx, string(resource.KindIncident), inc.Metadata.ID, time.Time{}, time.Time{}, maxTimelineRows)
	if err != nil {
		return view, err
	}
	view.Truncated = len(own) >= maxTimelineRows
	fromRows := incidentEntries(own)
	// An Alert's current resolve is in both its copy and the rows; keep
	// one.
	out = slices.DeleteFunc(out, func(e timelineEntry) bool {
		return e.Type == tlAlertResolved && slices.ContainsFunc(fromRows, func(r timelineEntry) bool {
			return r.Type == tlAlertResolved && r.AlertID == e.AlertID && r.At.Equal(e.At)
		})
	})
	out = append(out, fromRows...)
	if len(inc.Status.Alerts) >= resource.MaxIncidentAlerts {
		last := inc.Status.Alerts[len(inc.Status.Alerts)-1]
		out = append(out, timelineEntry{At: last.JoinedAt, Type: tlFull,
			Detail: "this Incident holds the most Alerts it can; later Alerts open a new Incident"})
	}
	comments, err := h.comments.List(ctx, store.ListOptions{OwnerID: inc.Metadata.ID})
	if err != nil {
		return view, err
	}
	for _, c := range comments {
		out = append(out, timelineEntry{At: c.Metadata.CreatedAt, Type: tlComment, Actor: c.Status.Author,
			CommentID: c.Metadata.ID, Text: c.Spec.Text, EditedAt: c.Status.EditedAt})
	}
	if h.investigations != nil {
		invs, err := h.investigations.List(ctx, store.ListOptions{OwnerID: inc.Metadata.ID})
		if err != nil {
			return view, err
		}
		out = append(out, investigationEntries(invs)...)
	}
	refs, err := h.timelineResources(ctx, inc)
	if err != nil {
		return view, err
	}
	if len(refs) > maxTimelineResources {
		view.OmittedResources = len(refs) - maxTimelineResources
		refs = refs[:maxTimelineResources]
	}
	readable, err := readableSet(ctx, refs)
	if err != nil {
		return view, err
	}
	var to time.Time
	if inc.Status.ClosedAt != nil {
		to = *inc.Status.ClosedAt
	}
	for _, ref := range refs {
		rows, err := h.auditRows(ctx, string(ref.Kind), ref.ID, view.From, to, maxTimelineRows)
		if err != nil {
			return view, err
		}
		view.Truncated = view.Truncated || len(rows) >= maxTimelineRows
		ok := readable[graph.ResourceRef{Kind: ref.Kind, ID: ref.ID}]
		for _, row := range rows {
			if e, keep := changeEntry(row, ref, ok); keep {
				out = append(out, e)
			}
		}
		if ref.relation == relRelated && ok {
			view.Related = append(view.Related, resource.Scope{Kind: ref.Kind, ID: ref.ID})
		}
	}
	slices.SortStableFunc(out, func(a, b timelineEntry) int { return a.At.Compare(b.At) })
	view.Entries = out
	if view.Entries == nil {
		view.Entries = []timelineEntry{}
	}
	return view, nil
}

// investigationEntries are each investigation's request and, once it
// finished, its end.
func investigationEntries(invs []resource.Investigation) []timelineEntry {
	var out []timelineEntry
	for _, iv := range invs {
		out = append(out, timelineEntry{At: iv.Status.RequestedAt, Type: tlInvestigationStarted, Actor: iv.Status.RequestedBy,
			InvestigationID: iv.Metadata.ID, Purpose: string(iv.Spec.Purpose)})
		if iv.Status.FinishedAt == nil {
			continue
		}
		e := timelineEntry{At: *iv.Status.FinishedAt, Type: tlInvestigationFinished, InvestigationID: iv.Metadata.ID,
			Purpose: string(iv.Spec.Purpose), State: string(iv.Status.State), Reason: iv.Status.Reason}
		if iv.Status.Report != nil {
			e.Summary = iv.Status.Report.Summary
		}
		out = append(out, e)
	}
	return out
}

// readableSet is which of refs the caller may read. Unlike
// filterReadableRefs it fails closed: without the route's read filter
// (readsOthers) nothing is readable.
func readableSet(ctx context.Context, refs []timelineRef) (map[graph.ResourceRef]bool, error) {
	set := make(map[graph.ResourceRef]bool, len(refs))
	f, ok := ctx.Value(readFilterKey{}).(readFilter)
	if !ok {
		return set, nil
	}
	for _, r := range refs {
		ok, err := f(ctx, r.Kind, r.ID)
		if err != nil {
			return nil, err
		}
		set[r.ResourceRef] = ok
	}
	return set, nil
}

// alertEntries are the Alerts' own moments, from their copies in the
// Incident: fired, joined (by the correlator; one added by hand is the
// Incident's audit rows' alertAdded, with its actor) and resolved.
func alertEntries(alerts []resource.IncidentAlert) []timelineEntry {
	var out []timelineEntry
	for _, a := range alerts {
		base := timelineEntry{AlertID: a.AlertID, RuleID: a.RuleID, ComponentID: a.ComponentID, Severity: a.Severity, Summary: a.Summary}
		fired := base
		fired.At, fired.Type = a.StartedAt, tlAlertFired
		out = append(out, fired)
		if !a.ByHand {
			joined := base
			joined.At, joined.Type = a.JoinedAt, tlAlertJoined
			out = append(out, joined)
		}
		if a.ResolvedAt != nil {
			res := base
			res.At, res.Type = *a.ResolvedAt, tlAlertResolved
			out = append(out, res)
		}
	}
	return out
}

// incidentDoc is what an Incident's audit row holds.
type incidentDoc struct {
	Spec   resource.IncidentSpec   `json:"spec"`
	Status resource.IncidentStatus `json:"status"`
}

// incidentEntries turn the Incident's audit rows into its opening, its
// changes with who made them, and Alerts added by hand, removed or firing
// again. A row that changed none of those (a delivery's bookkeeping, an
// Alert the correlator placed) adds nothing.
func incidentEntries(rows []audit.Record) []timelineEntry {
	var out []timelineEntry
	for _, row := range rows {
		if row.After == nil {
			continue // deleted: nobody reads its timeline any more
		}
		var after incidentDoc
		if json.Unmarshal(row.After, &after) != nil {
			continue
		}
		var before *incidentDoc
		if row.Before != nil {
			var b incidentDoc
			if json.Unmarshal(row.Before, &b) != nil {
				continue
			}
			before = &b
		}
		at := func(t string) timelineEntry {
			return timelineEntry{At: row.At, Type: t, Actor: row.Actor, Interface: row.Interface}
		}
		if before == nil {
			e := at(tlOpened)
			e.Fields = []fieldChange{plain("status", nil, after.Spec.Status), plain("severity", nil, after.Spec.Severity)}
			if after.Spec.Owner != "" {
				e.Fields = append(e.Fields, plain("owner", nil, after.Spec.Owner))
			}
			out = append(out, e)
		} else if fields := incidentFields(before.Spec, after.Spec); len(fields) > 0 {
			e := at(tlChanged)
			e.Fields = fields
			out = append(out, e)
		}
		var was []resource.IncidentAlert
		if before != nil {
			was = before.Status.Alerts
		}
		for _, a := range after.Status.Alerts {
			i := slices.IndexFunc(was, func(b resource.IncidentAlert) bool { return b.AlertID == a.AlertID })
			switch {
			case i < 0 && a.ByHand:
				e := at(tlAlertAdded)
				e.AlertID, e.RuleID, e.ComponentID, e.Severity, e.Summary = a.AlertID, a.RuleID, a.ComponentID, a.Severity, a.Summary
				out = append(out, e)
			case i >= 0 && was[i].ResolvedAt != nil && a.ResolvedAt == nil:
				e := at(tlAlertFiredAgain)
				e.AlertID, e.RuleID, e.ComponentID, e.Severity, e.Summary = a.AlertID, a.RuleID, a.ComponentID, a.Severity, a.Summary
				out = append(out, e)
			case i >= 0 && was[i].ResolvedAt == nil && a.ResolvedAt != nil:
				// From the rows, not only the Incident's copy: an Alert
				// that fires again clears its copy's resolvedAt, and its
				// earlier resolve would be lost (T012 finding F1).
				e := at(tlAlertResolved)
				e.At = *a.ResolvedAt
				e.AlertID, e.RuleID, e.ComponentID, e.Severity, e.Summary = a.AlertID, a.RuleID, a.ComponentID, a.Severity, a.Summary
				out = append(out, e)
			}
		}
		for _, b := range was {
			if !slices.ContainsFunc(after.Status.Alerts, func(a resource.IncidentAlert) bool { return a.AlertID == b.AlertID }) {
				e := at(tlAlertRemoved)
				e.AlertID, e.RuleID, e.ComponentID, e.Severity, e.Summary = b.AlertID, b.RuleID, b.ComponentID, b.Severity, b.Summary
				out = append(out, e)
			}
		}
	}
	return out
}

// incidentFields are the person-facing fields that differ, the plain ones
// with their values.
func incidentFields(a, b resource.IncidentSpec) []fieldChange {
	var out []fieldChange
	for _, f := range []struct {
		name     string
		was, now string
	}{
		{"title", a.Title, b.Title},
		{"status", string(a.Status), string(b.Status)},
		{"severity", string(a.Severity), string(b.Severity)},
		{"owner", a.Owner, b.Owner},
		{"classification", a.Classification, b.Classification},
	} {
		if f.was != f.now {
			out = append(out, plain(f.name, f.was, f.now))
		}
	}
	for _, f := range []struct {
		name     string
		was, now any
	}{
		{"description", a.Description, b.Description},
		{"classificationComment", a.ClassificationComment, b.ClassificationComment},
		{"resolution", a.Resolution, b.Resolution},
		{"affected", a.Affected, b.Affected},
		{"postmortem", a.Postmortem, b.Postmortem},
	} {
		if !sameJSON(f.was, f.now) {
			out = append(out, fieldChange{Field: f.name})
		}
	}
	return out
}

// plain is a field change with its values; an empty or nil one is left
// out.
func plain(field string, was, now any) fieldChange {
	fc := fieldChange{Field: field}
	if v, _ := json.Marshal(was); was != nil && string(v) != `""` {
		fc.From = v
	}
	if v, _ := json.Marshal(now); now != nil && string(v) != `""` {
		fc.To = v
	}
	return fc
}

func sameJSON(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

// timelineRef is a resource whose changes the timeline reads.
type timelineRef struct {
	graph.ResourceRef
	relation string
}

// timelineKinds are the kinds whose changes count (plan decision 4).
var timelineKinds = []resource.Kind{resource.KindComponent, resource.KindApplication, resource.KindDeployment,
	resource.KindSecret, resource.KindEnvironment, resource.KindAlertRule}

// timelineResources are the resources whose changes the timeline reads,
// affected first: the Incident's affected resources, its Alerts' rules,
// the Deployments of its Components in its Environments, then the related
// ones (what the affected Components and those Deployments depend on, and
// what depends on the Components, one step each way; plan decision 8).
func (h *incidentsHandler) timelineResources(ctx context.Context, inc resource.Incident) ([]timelineRef, error) {
	var out []timelineRef
	seen := map[graph.ResourceRef]bool{}
	add := func(ref graph.ResourceRef, rel string) {
		if ref.ID == "" || seen[ref] || !slices.Contains(timelineKinds, ref.Kind) {
			return
		}
		seen[ref] = true
		out = append(out, timelineRef{ref, rel})
	}
	var comps, envs []graph.ResourceRef
	for _, s := range inc.Status.Affected {
		ref := graph.ResourceRef{Kind: s.Kind, ID: s.ID}
		add(ref, relAffected)
		switch s.Kind {
		case resource.KindComponent:
			comps = append(comps, ref)
		case resource.KindEnvironment:
			envs = append(envs, ref)
		}
	}
	for _, a := range inc.Status.Alerts {
		add(graph.ResourceRef{Kind: resource.KindAlertRule, ID: a.RuleID}, relRule)
	}
	// The Deployments of the affected Components in the affected
	// Environments.
	inEnvs := map[graph.ResourceRef]bool{}
	for _, env := range envs {
		kids, err := h.tree.Children(ctx, env)
		if err != nil {
			return nil, err
		}
		for _, k := range kids {
			if k.Kind == resource.KindDeployment {
				inEnvs[k] = true
			}
		}
	}
	var related []graph.ResourceRef
	var deployments []graph.ResourceRef
	for _, c := range comps {
		deps, err := h.tree.Dependents(ctx, c)
		if err != nil {
			return nil, err
		}
		for _, d := range deps {
			switch {
			case d.Kind == resource.KindDeployment && inEnvs[d]:
				add(d, relAffected)
				deployments = append(deployments, d)
			case d.Kind == resource.KindComponent:
				related = append(related, d)
			}
		}
		uses, err := h.tree.Dependencies(ctx, c)
		if err != nil {
			return nil, err
		}
		related = append(related, uses...)
	}
	for _, d := range deployments {
		uses, err := h.tree.Dependencies(ctx, d)
		if err != nil {
			return nil, err
		}
		for _, u := range uses {
			if u.Kind != resource.KindComponent { // its own Component is affected already
				related = append(related, u)
			}
		}
	}
	for _, r := range related {
		add(r, relRelated)
	}
	return out, nil
}

// resourceDoc is what any resource's audit row holds, for a change.
type resourceDoc struct {
	Metadata struct {
		Name string `json:"name"`
	} `json:"metadata"`
	Spec   map[string]json.RawMessage `json:"spec"`
	Status struct {
		LastSyncedAt *time.Time `json:"lastSyncedAt"`
	} `json:"status"`
}

// changeEntry turns one audit row of ref into a change, or nothing for a
// row that changed only the server's status. A Secret counts only for its
// value writes, which the audit log records without the value. An
// unreadable resource's change keeps its kind, time and change only.
func changeEntry(row audit.Record, ref timelineRef, readable bool) (timelineEntry, bool) {
	var before, after *resourceDoc
	for _, p := range []struct {
		raw json.RawMessage
		to  **resourceDoc
	}{{row.Before, &before}, {row.After, &after}} {
		if p.raw == nil {
			continue
		}
		var d resourceDoc
		if json.Unmarshal(p.raw, &d) != nil {
			return timelineEntry{}, false
		}
		*p.to = &d
	}
	e := timelineEntry{At: row.At, Type: tlChange, Relation: ref.relation}
	switch {
	case ref.Kind == resource.KindSecret:
		if before == nil || after == nil || !specEqual(before.Spec, after.Spec) ||
			after.Status.LastSyncedAt == nil || (before.Status.LastSyncedAt != nil && before.Status.LastSyncedAt.Equal(*after.Status.LastSyncedAt)) {
			return timelineEntry{}, false
		}
		e.Change = "valueWritten"
	case before == nil && after != nil:
		e.Change = "created"
	case after == nil && before != nil:
		e.Change = "deleted"
	case before != nil && after != nil:
		e.Fields = specFields(before.Spec, after.Spec)
		if before.Metadata.Name != after.Metadata.Name {
			e.Fields = append([]fieldChange{{Field: "name", From: mustJSON(before.Metadata.Name), To: mustJSON(after.Metadata.Name)}}, e.Fields...)
		}
		if len(e.Fields) == 0 {
			return timelineEntry{}, false // the server's status only
		}
		e.Change = "updated"
	default:
		return timelineEntry{}, false
	}
	if !readable {
		e.Resource = &resource.Scope{Kind: ref.Kind}
		// No relation either: it would say how the resource is tied to
		// the Incident.
		e.Fields, e.Relation, e.Hidden, e.Detail = nil, "", true, unreadableResource
		return e, true
	}
	e.Resource = &resource.Scope{Kind: ref.Kind, ID: ref.ID}
	e.Actor, e.Interface = row.Actor, row.Interface
	if after != nil {
		e.Name = after.Metadata.Name
	} else {
		e.Name = before.Metadata.Name
	}
	return e, true
}

func specEqual(a, b map[string]json.RawMessage) bool {
	return len(specFields(a, b)) == 0
}

// specFields are the top-level spec fields that differ, with their values
// when both are plain (a string, number or bool).
func specFields(a, b map[string]json.RawMessage) []fieldChange {
	var names []string
	for k := range a {
		names = append(names, k)
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			names = append(names, k)
		}
	}
	slices.Sort(names)
	var out []fieldChange
	for _, k := range names {
		x, y := a[k], b[k]
		if bytes.Equal(compactJSON(x), compactJSON(y)) {
			continue
		}
		fc := fieldChange{Field: k}
		if isPlainJSON(x) && isPlainJSON(y) {
			fc.From, fc.To = x, y
		}
		out = append(out, fc)
	}
	return out
}

func compactJSON(raw json.RawMessage) []byte {
	var b bytes.Buffer
	if json.Compact(&b, raw) != nil {
		return raw
	}
	return b.Bytes()
}

// isPlainJSON: absent, or a string, number or bool.
func isPlainJSON(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	return len(t) == 0 || (t[0] != '{' && t[0] != '[' && !bytes.Equal(t, []byte("null")))
}

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}
