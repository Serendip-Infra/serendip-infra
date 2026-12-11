package reconcile

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// The correlator (spec 028 plan decision 3, ADR 0026): the alert
// evaluator calls it, in its own path, when an Alert opens, fires again
// or resolves, so it knows before queuing an Alert's own notifications
// whether an Incident notifies instead.

// Incident retention (plan decision 11): closed Incidents are kept a
// year, removed at most IncidentRetentionBatch an hour.
const (
	IncidentRetention      = 365 * 24 * time.Hour
	IncidentRetentionBatch = 500
)

// IncidentCorrelatorOptions wires the correlator.
type IncidentCorrelatorOptions struct {
	Incidents store.Store[resource.IncidentSpec, resource.IncidentStatus]
	Owners    OwnerReader
	// Next hands out the next Incident number (sqlite.NextSequence).
	Next func(ctx context.Context) (int64, error)
	// SetAlertIncident records the Incident on the Alert (the evaluator's
	// alert writer, so the two never lose each other's writes).
	SetAlertIncident func(ctx context.Context, alertID, incidentID string) error
	// ClearAlertIncident removes the Incident from the Alert, if it still
	// names incidentID (an Alert a person removed); nil leaves it.
	ClearAlertIncident func(ctx context.Context, alertID, incidentID string) error
	// Rules and Channels find where an Incident opened by hand notifies:
	// its Alerts' rules' channels, or the Project's default channels
	// (nil: it doesn't notify).
	Rules    store.Store[resource.AlertRuleSpec, resource.AlertRuleStatus]
	Channels store.Store[resource.NotificationChannelSpec, resource.NotificationChannelStatus]
	// Investigate starts the automatic Investigation of an Incident opened
	// by a rule with investigate on (spec 029 plan decision 9;
	// InvestigationWriter.CreateAutomatic). Nil: none is started.
	Investigate func(ctx context.Context, ruleID, incidentID string) error
	Now         func() time.Time
}

// IncidentCorrelator places Alerts into Incidents.
type IncidentCorrelator struct {
	o      IncidentCorrelatorOptions
	writer *incidentWriter
	// mu serialises placing, so two Alerts placed at once can't both
	// open an Incident the other should have joined.
	mu sync.Mutex
}

// NewIncidentCorrelator builds the correlator.
func NewIncidentCorrelator(o IncidentCorrelatorOptions) *IncidentCorrelator {
	if o.Now == nil {
		o.Now = time.Now
	}
	return &IncidentCorrelator{o: o, writer: &incidentWriter{incidents: o.Incidents}}
}

// Wants says whether r's Alerts go into Incidents.
func (c *IncidentCorrelator) Wants(r resource.AlertRule) bool {
	return c != nil && r.Spec.CreatesIncidents()
}

// Placed is where an Alert went.
type Placed struct {
	IncidentID string
	// Opened is true when the Alert opened a new Incident.
	Opened bool
}

// Place puts a firing Alert of rule r into an Incident (on an error with
// a non-empty IncidentID, the Incident took it and will notify; only the
// Alert's own record of it failed): an open one it
// groups with (by the rule's grouping and window, under the 150-Alert
// cap), or a new one. channels are the rule's, queued for an opening and
// for a severity rise. The Alert is then marked with the Incident.
func (c *IncidentCorrelator) Place(ctx context.Context, r resource.AlertRule, a resource.Alert, channels []string) (Placed, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.o.Now()
	copyOf, project, err := c.alertCopy(ctx, a, now)
	if err != nil {
		return Placed{}, err
	}
	if inc, ok, err := c.groupWith(ctx, r, copyOf, project, now); err != nil {
		return Placed{}, err
	} else if ok {
		joined, err := c.writer.update(ctx, inc.Metadata.ID, func(i *resource.Incident) bool {
			if slices.ContainsFunc(i.Status.Alerts, func(x resource.IncidentAlert) bool { return x.AlertID == a.Metadata.ID }) {
				return false
			}
			i.Status.Alerts = append(i.Status.Alerts, copyOf)
			i.Status.Affected = resource.IncidentAffected(i.Status.Alerts, i.Spec.Affected)
			if m := resource.IncidentSeverityOf(a.Spec.Severity); !i.Status.SeverityPinned && m.Rank() > i.Spec.Severity.Rank() {
				i.Spec.Severity = m
				for _, ch := range channels {
					i.Status.AddDelivery(resource.AlertDelivery{ChannelID: ch, Event: resource.DeliveryEventSeverityRaised, State: resource.DeliveryPending, At: now})
				}
			}
			return true
		})
		if err != nil {
			return Placed{}, fmt.Errorf("reconcile: incidents: join %s: %w", inc.Metadata.ID, err)
		}
		// Placed is returned even if marking fails: the Incident holds the
		// Alert and notifies, so the caller mustn't notify again.
		return Placed{IncidentID: joined.Metadata.ID}, c.mark(ctx, a.Metadata.ID, joined.Metadata.ID)
	}

	n, err := c.o.Next(ctx)
	if err != nil {
		return Placed{}, fmt.Errorf("reconcile: incidents: number: %w", err)
	}
	inc := resource.Incident{
		Metadata: resource.Metadata{Name: resource.IncidentName(n)},
		Spec: resource.IncidentSpec{
			Title:    a.Spec.Summary,
			Severity: resource.IncidentSeverityOf(a.Spec.Severity),
			Status:   resource.IncidentNew,
		},
		Status: resource.IncidentStatus{
			Number:   n,
			Alerts:   []resource.IncidentAlert{copyOf},
			OpenedAt: now,
			OpenedBy: "rule:" + r.Metadata.ID,
		},
	}
	if project != "" {
		inc.Metadata.OwnerRefs = []resource.OwnerRef{{Kind: resource.KindProject, ID: project}}
	}
	inc.Status.Affected = resource.IncidentAffected(inc.Status.Alerts, nil)
	for _, ch := range channels {
		inc.Status.AddDelivery(resource.AlertDelivery{ChannelID: ch, Event: resource.DeliveryEventOpened, State: resource.DeliveryPending, At: now})
	}
	if err := resource.ValidateIncident(inc.Metadata, inc.Spec); err != nil {
		return Placed{}, fmt.Errorf("reconcile: incidents: open for rule %s: %w", r.Metadata.ID, err)
	}
	created, err := c.writer.create(ctx, inc)
	if err != nil {
		return Placed{}, fmt.Errorf("reconcile: incidents: open for rule %s: %w", r.Metadata.ID, err)
	}
	// Only an opening starts one: a joining Alert never adds a second.
	if r.Spec.Investigates() && c.o.Investigate != nil {
		if err := c.o.Investigate(ctx, r.Metadata.ID, created.Metadata.ID); err != nil {
			log.Printf("reconcile: incidents: %s opened without its automatic investigation: %v", created.Metadata.Name, err)
		}
	}
	return Placed{IncidentID: created.Metadata.ID, Opened: true}, c.mark(ctx, a.Metadata.ID, created.Metadata.ID)
}

func (c *IncidentCorrelator) mark(ctx context.Context, alertID, incidentID string) error {
	if c.o.SetAlertIncident == nil {
		return nil
	}
	if err := c.o.SetAlertIncident(ctx, alertID, incidentID); err != nil {
		return fmt.Errorf("reconcile: incidents: mark Alert %s: %w", alertID, err)
	}
	return nil
}

// AlertChanged keeps an Incident's copy of a in step: fired again or
// resolved. A resolved Incident whose Alert fires again goes back to
// active (plan decision 3). It reports whether a still has an Incident
// that takes it (false: the Incident is closed or gone, so a firing
// Alert should be placed again).
//
// channels are notified when it reopens the Incident (the rule's; nil on
// a resolution).
func (c *IncidentCorrelator) AlertChanged(ctx context.Context, a resource.Alert, channels []string) (bool, error) {
	if c == nil || a.Status.IncidentID == "" {
		return false, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	took := false
	_, err := c.writer.update(ctx, a.Status.IncidentID, func(i *resource.Incident) bool {
		k := slices.IndexFunc(i.Status.Alerts, func(x resource.IncidentAlert) bool { return x.AlertID == a.Metadata.ID })
		if k < 0 || (i.Spec.Status == resource.IncidentClosed && a.Status.State == resource.AlertFiring) {
			return false
		}
		took = true
		x := &i.Status.Alerts[k]
		before := *x
		x.State = a.Status.State
		x.ResolvedAt = nil
		if a.Status.State != resource.AlertFiring && a.Status.ResolvedAt != nil {
			t := *a.Status.ResolvedAt
			x.ResolvedAt = &t
		}
		changed := x.State != before.State || !timesEqual(x.ResolvedAt, before.ResolvedAt)
		if a.Status.State == resource.AlertFiring && i.Spec.Status == resource.IncidentResolved {
			i.Spec.Status, i.Status.ResolvedAt = resource.IncidentActive, nil
			now := c.o.Now()
			for _, ch := range channels {
				i.Status.AddDelivery(resource.AlertDelivery{ChannelID: ch, Event: resource.DeliveryEventReopened, State: resource.DeliveryPending, At: now})
			}
			changed = true
		}
		return changed
	})
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("reconcile: incidents: alert %s changed: %w", a.Metadata.ID, err)
	}
	return took, nil
}

// alertCopy is the Incident's record of a, with its Application looked
// up, and the Project it belongs to ("" for a platform Alert).
func (c *IncidentCorrelator) alertCopy(ctx context.Context, a resource.Alert, now time.Time) (resource.IncidentAlert, string, error) {
	x := resource.IncidentAlert{
		AlertID: a.Metadata.ID, RuleID: a.Spec.RuleID, ComponentID: a.Spec.ComponentID, EnvironmentID: a.Spec.EnvironmentID,
		NodeID: a.Spec.NodeID, Severity: a.Spec.Severity, Summary: a.Spec.Summary, State: a.Status.State, StartedAt: a.Status.StartedAt, JoinedAt: now,
	}
	if a.Spec.ComponentID == "" {
		return x, "", nil
	}
	owners, err := c.o.Owners.Owners(ctx, graph.ResourceRef{Kind: resource.KindComponent, ID: a.Spec.ComponentID})
	if err != nil {
		return x, "", fmt.Errorf("reconcile: incidents: Component %s: %w", a.Spec.ComponentID, err)
	}
	for _, o := range owners {
		if o.Kind == resource.KindApplication {
			x.ApplicationID = o.ID
		}
	}
	if x.ApplicationID == "" {
		return x, "", nil
	}
	project, err := projectOf(ctx, c.o.Owners, graph.ResourceRef{Kind: resource.KindApplication, ID: x.ApplicationID})
	return x, project, err
}

// groupWith finds the open Incident x groups with under r's settings:
// the most recently opened one that matches, within the window, under
// the cap.
func (c *IncidentCorrelator) groupWith(ctx context.Context, r resource.AlertRule, x resource.IncidentAlert, project string, now time.Time) (resource.Incident, bool, error) {
	grouping := r.Spec.IncidentGrouping()
	if grouping == resource.GroupingNone {
		return resource.Incident{}, false, nil
	}
	opts := store.ListOptions{OwnerID: project}
	all, err := c.o.Incidents.List(ctx, opts)
	if err != nil {
		return resource.Incident{}, false, fmt.Errorf("reconcile: incidents: list: %w", err)
	}
	window := r.Spec.IncidentWindow()
	var best resource.Incident
	found := false
	for _, i := range all {
		if project == "" && len(i.Metadata.OwnerRefs) > 0 {
			continue // a platform Alert groups only with platform Incidents
		}
		if !i.Spec.Status.Open() || now.Sub(i.Status.OpenedAt) > window || len(i.Status.Alerts) >= resource.MaxIncidentAlerts {
			continue
		}
		if !slices.ContainsFunc(i.Status.Alerts, func(y resource.IncidentAlert) bool { return matches(grouping, r.Metadata.ID, x, y) }) {
			continue
		}
		if !found || i.Status.OpenedAt.After(best.Status.OpenedAt) {
			best, found = i, true
		}
	}
	return best, found, nil
}

// matches says whether Alert x groups with Incident Alert y.
func matches(grouping, ruleID string, x, y resource.IncidentAlert) bool {
	switch grouping {
	case resource.GroupingRule:
		return y.RuleID == ruleID
	case resource.GroupingApplicationEnvironment:
		return x.ApplicationID != "" && y.ApplicationID == x.ApplicationID && y.EnvironmentID == x.EnvironmentID
	}
	return false
}

// incidentWriter re-reads an Incident under a lock before each change
// and retries a conflict with the API's writes twice, as alertWriter.
type incidentWriter struct {
	mu        sync.Mutex
	incidents store.Store[resource.IncidentSpec, resource.IncidentStatus]
}

func (w *incidentWriter) update(ctx context.Context, id string, mutate func(*resource.Incident) bool) (resource.Incident, error) {
	return w.edit(ctx, id, func(i *resource.Incident) (bool, error) { return mutate(i), nil })
}

// edit is update with a mutate that can refuse the change: its error is
// returned, and nothing is written.
func (w *incidentWriter) edit(ctx context.Context, id string, mutate func(*resource.Incident) (bool, error)) (resource.Incident, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for attempt := 0; ; attempt++ {
		i, err := w.incidents.Get(ctx, id)
		if err != nil {
			return i, err
		}
		changed, err := mutate(&i)
		if err != nil {
			return i, err
		}
		if !changed {
			return i, nil
		}
		got, err := w.incidents.Update(ctx, i)
		if errors.Is(err, store.ErrConflict) && attempt < 2 {
			continue
		}
		return got, err
	}
}

func (w *incidentWriter) create(ctx context.Context, i resource.Incident) (resource.Incident, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.incidents.Create(ctx, i)
}

func timesEqual(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}
