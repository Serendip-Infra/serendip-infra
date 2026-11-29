package reconcile

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// A person's changes to Incidents (spec 028 plan decision 10): opening one
// by hand, adding and removing its Alerts, and editing it. They share the
// correlator's lock and writer, so a person's change and an Alert being
// placed never lose each other's writes.

// AlertInIncidentError is an Alert that's already in another Incident that
// isn't closed (spec criterion 7): it's answered with 409, naming it.
type AlertInIncidentError struct {
	AlertID    string
	IncidentID string
	// Incident is the other Incident's name (INC-<n>).
	Incident string
}

func (e *AlertInIncidentError) Error() string {
	return fmt.Sprintf("Alert %s is already in %s (%s); remove it there first", e.AlertID, e.Incident, e.IncidentID)
}

// Refusals of a person's Incident change, each answered with 409.
var (
	ErrIncidentClosed = errors.New("a closed Incident takes no Alerts; reopen it first")
	ErrIncidentFull   = fmt.Errorf("an Incident holds at most %d Alerts", resource.MaxIncidentAlerts)
)

// ErrAlertRecord is a change that was made, except that an Alert's own
// record of its Incident wasn't written: the Incident is right, and the
// Alert's next change puts it right.
var ErrAlertRecord = errors.New("reconcile: incidents: an Alert's record of its Incident wasn't written")

// Edit applies mutate to the stored Incident under the writer's lock,
// re-reading on a conflict with the correlator's writes. mutate's error is
// returned, and nothing is written.
func (c *IncidentCorrelator) Edit(ctx context.Context, id string, mutate func(*resource.Incident) (bool, error)) (resource.Incident, error) {
	return c.writer.edit(ctx, id, mutate)
}

// OpenByHand creates inc, a person's Incident, numbered, with alerts in it.
// inc's spec and owner are the caller's (checked already); its status is
// set here, keeping only OpenedBy. With no severity given, it takes its
// Alerts' highest, as one the correlator opens does; a severity given is
// the person's choice, and stays. It notifies its Alerts' rules'
// channels, or with no Alerts, the Project's default channels (or the
// platform's), as an Incident a rule opens does.
func (c *IncidentCorrelator) OpenByHand(ctx context.Context, inc resource.Incident, alerts []resource.Alert) (resource.Incident, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(alerts) > resource.MaxIncidentAlerts {
		return resource.Incident{}, ErrIncidentFull
	}
	now := c.o.Now()
	copies, err := c.copiesFor(ctx, "", projectOwner(inc), alerts, now)
	if err != nil {
		return resource.Incident{}, err
	}
	n, err := c.o.Next(ctx)
	if err != nil {
		return resource.Incident{}, fmt.Errorf("reconcile: incidents: number: %w", err)
	}
	inc.Metadata.Name = resource.IncidentName(n)
	inc.Status = resource.IncidentStatus{Number: n, Alerts: copies, OpenedAt: now, OpenedBy: inc.Status.OpenedBy}
	if inc.Spec.Severity == "" {
		inc.Spec.Severity = inc.Status.HighestAlertSeverity()
	} else {
		inc.Status.SeverityPinned = true
	}
	inc.Status.Affected = resource.IncidentAffected(copies, inc.Spec.Affected)
	if err := resource.ValidateIncident(inc.Metadata, inc.Spec); err != nil {
		return resource.Incident{}, err
	}
	chs, err := c.byHandChannels(ctx, projectOwner(inc), alerts)
	if err != nil {
		return resource.Incident{}, fmt.Errorf("reconcile: incidents: channels: %w", err)
	}
	for _, ch := range chs {
		inc.Status.AddDelivery(resource.AlertDelivery{ChannelID: ch, Event: resource.DeliveryEventOpened, State: resource.DeliveryPending, At: now})
	}
	created, err := c.writer.create(ctx, inc)
	if err != nil {
		return resource.Incident{}, err
	}
	for _, a := range alerts {
		if err := c.mark(ctx, a.Metadata.ID, created.Metadata.ID); err != nil {
			return created, fmt.Errorf("%w: %w", ErrAlertRecord, err)
		}
	}
	return created, nil
}

// EditAlerts adds alerts to the Incident id and removes the Alerts named
// in remove (spec criterion 7). An Alert in another Incident that isn't
// closed is refused (*AlertInIncidentError), as is adding to a closed
// Incident or past the cap. A joining Alert above the severity raises it
// unless a person pinned it, notifying its channels; removing one never
// lowers it.
func (c *IncidentCorrelator) EditAlerts(ctx context.Context, id string, add []resource.Alert, remove []string) (resource.Incident, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cur, err := c.o.Incidents.Get(ctx, id)
	if err != nil {
		return resource.Incident{}, err
	}
	if len(add) > 0 && cur.Spec.Status == resource.IncidentClosed {
		return resource.Incident{}, ErrIncidentClosed
	}
	copies, err := c.copiesFor(ctx, id, projectOwner(cur), add, c.o.Now())
	if err != nil {
		return resource.Incident{}, err
	}
	var removed []string
	got, err := c.writer.edit(ctx, id, func(i *resource.Incident) (bool, error) {
		removed = removed[:0]
		changed := false
		if len(copies) > 0 && i.Spec.Status == resource.IncidentClosed {
			return false, ErrIncidentClosed
		}
		for _, r := range remove {
			if k := slices.IndexFunc(i.Status.Alerts, func(x resource.IncidentAlert) bool { return x.AlertID == r }); k >= 0 {
				i.Status.Alerts = slices.Delete(i.Status.Alerts, k, k+1)
				removed = append(removed, r)
				changed = true
			}
		}
		raised := false
		for _, x := range copies {
			if slices.ContainsFunc(i.Status.Alerts, func(y resource.IncidentAlert) bool { return y.AlertID == x.AlertID }) {
				continue
			}
			i.Status.Alerts = append(i.Status.Alerts, x)
			changed = true
			if m := resource.IncidentSeverityOf(x.Severity); !i.Status.SeverityPinned && m.Rank() > i.Spec.Severity.Rank() {
				i.Spec.Severity, raised = m, true
			}
		}
		if raised {
			i.Status.Notify(resource.DeliveryEventSeverityRaised, c.o.Now())
		}
		if len(i.Status.Alerts) > resource.MaxIncidentAlerts {
			return false, ErrIncidentFull
		}
		if changed {
			i.Status.Affected = resource.IncidentAffected(i.Status.Alerts, i.Spec.Affected)
		}
		return changed, nil
	})
	if err != nil {
		return got, err
	}
	for _, a := range add {
		if err := c.mark(ctx, a.Metadata.ID, id); err != nil {
			return got, fmt.Errorf("%w: %w", ErrAlertRecord, err)
		}
	}
	for _, r := range removed {
		if c.o.ClearAlertIncident == nil {
			continue
		}
		if err := c.o.ClearAlertIncident(ctx, r, id); err != nil {
			return got, fmt.Errorf("%w: unmark Alert %s: %w", ErrAlertRecord, r, err)
		}
	}
	return got, nil
}

// byHandChannels are where an Incident opened by hand notifies: each of
// its Alerts' rules' channels, once; with no Alerts, the Project's
// default channels, or the platform's. A rule that's gone adds none.
func (c *IncidentCorrelator) byHandChannels(ctx context.Context, project string, alerts []resource.Alert) ([]string, error) {
	if c.o.Rules == nil || c.o.Channels == nil {
		return nil, nil
	}
	if len(alerts) == 0 {
		return defaultChannels(ctx, c.o.Channels, project)
	}
	var out []string
	seen := map[string]bool{}
	for _, a := range alerts {
		if seen[a.Spec.RuleID] {
			continue
		}
		seen[a.Spec.RuleID] = true
		r, err := c.o.Rules.Get(ctx, a.Spec.RuleID)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		chs, err := ruleChannels(ctx, c.o.Channels, c.o.Owners, r)
		if err != nil {
			return nil, err
		}
		for _, ch := range chs {
			if !slices.Contains(out, ch) {
				out = append(out, ch)
			}
		}
	}
	return out, nil
}

// copiesFor is the Incident's record of each Alert, joined by hand, after
// checking it may join the Incident self ("" for one being opened) in
// project ("" for a platform Incident): an Alert of another Project is
// refused, so an Incident never shows its readers another Project's
// Alerts, and one in another Incident that isn't closed is refused.
func (c *IncidentCorrelator) copiesFor(ctx context.Context, self, project string, alerts []resource.Alert, now time.Time) ([]resource.IncidentAlert, error) {
	out := make([]resource.IncidentAlert, 0, len(alerts))
	for _, a := range alerts {
		if other := a.Status.IncidentID; other != "" && other != self {
			o, err := c.o.Incidents.Get(ctx, other)
			switch {
			case errors.Is(err, store.ErrNotFound):
			case err != nil:
				return nil, fmt.Errorf("reconcile: incidents: Alert %s's Incident: %w", a.Metadata.ID, err)
			case o.Spec.Status != resource.IncidentClosed:
				return nil, &AlertInIncidentError{AlertID: a.Metadata.ID, IncidentID: other, Incident: o.Metadata.Name}
			}
		}
		x, p, err := c.alertCopy(ctx, a, now)
		if err != nil {
			return nil, err
		}
		if project != "" && p != project {
			return nil, resource.FieldErrors{{Field: "alertIds", Detail: "Alert " + a.Metadata.ID + " isn't in this Incident's Project"}}
		}
		x.ByHand = true
		out = append(out, x)
	}
	return out, nil
}

// projectOwner is the Project an Incident belongs to, "" for a platform
// one.
func projectOwner(i resource.Incident) string {
	for _, o := range i.Metadata.OwnerRefs {
		if o.Kind == resource.KindProject {
			return o.ID
		}
	}
	return ""
}

// AlertStore is the Alerts' store, as the Incident helpers below use it.
type AlertStore = store.Store[resource.AlertSpec, resource.AlertStatus]

// MarkAlert records incidentID on the Alert, re-reading on a conflict with
// the evaluator's writes. For a correlator outside the evaluator (the
// API's), as IncidentCorrelatorOptions.SetAlertIncident.
func MarkAlert(alerts AlertStore) func(ctx context.Context, alertID, incidentID string) error {
	return func(ctx context.Context, alertID, incidentID string) error {
		return updateAlert(ctx, alerts, alertID, func(a *resource.Alert) bool {
			if a.Status.IncidentID == incidentID {
				return false
			}
			a.Status.IncidentID = incidentID
			return true
		})
	}
}

// UnmarkAlert clears the Alert's Incident if it still names incidentID, as
// IncidentCorrelatorOptions.ClearAlertIncident. An Alert that's gone is
// left.
func UnmarkAlert(alerts AlertStore) func(ctx context.Context, alertID, incidentID string) error {
	return func(ctx context.Context, alertID, incidentID string) error {
		return updateAlert(ctx, alerts, alertID, func(a *resource.Alert) bool {
			if a.Status.IncidentID != incidentID {
				return false
			}
			a.Status.IncidentID = ""
			return true
		})
	}
}

// IncidentAlertsCleanup is the clean-up after an Incident's delete (by a
// person or by retention): its Alerts stay, and no longer name it (plan
// decision 1). Idempotent, as a CleanupFunc must be.
func IncidentAlertsCleanup(alerts AlertStore) CleanupFunc {
	unmark := UnmarkAlert(alerts)
	return func(ctx context.Context, ref resource.ApprovalRef) error {
		all, err := alerts.List(ctx, store.ListOptions{})
		if err != nil {
			return err
		}
		for _, a := range all {
			if a.Status.IncidentID != ref.ID {
				continue
			}
			if err := unmark(ctx, a.Metadata.ID, ref.ID); err != nil {
				return err
			}
		}
		return nil
	}
}

func updateAlert(ctx context.Context, alerts AlertStore, id string, mutate func(*resource.Alert) bool) error {
	for attempt := 0; ; attempt++ {
		a, err := alerts.Get(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if !mutate(&a) {
			return nil
		}
		_, err = alerts.Update(ctx, a)
		if errors.Is(err, store.ErrConflict) && attempt < 2 {
			continue
		}
		return err
	}
}
