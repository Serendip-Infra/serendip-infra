package reconcile

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// The Investigation writer (spec 029 plan decisions 1, 2 and 9, ADR
// 0027): every change to an Investigation's state goes through it, one
// writer that re-reads under a lock, like the Incident writer. It keeps
// one active Investigation per Incident and 20 in all, moves claims and
// leases, and queues an automatic run's success to the Incident's
// channels once. Its reaper, every 30 s, fails a pending one whose window
// passed (noRunner) and puts a running one whose lease expired back to
// pending.

// Investigation timing (plan decisions 2 and 9).
const (
	InvestigationReapEvery = 30 * time.Second
	InvestigationLease     = 5 * time.Minute
)

// InvestigationsActor is who the reaper's writes are recorded as.
const InvestigationsActor = "system:investigations"

// ActiveInvestigationError refuses a second active Investigation on an
// Incident (the API's 409, naming the one there is).
type ActiveInvestigationError struct{ ID string }

func (e *ActiveInvestigationError) Error() string {
	return "the Incident already has an investigation pending or running: " + e.ID
}

// ErrNotPending: only a pending Investigation can be claimed.
var ErrNotPending = errors.New("reconcile: investigations: not pending")

// ErrClaimGone: the Investigation isn't running under this claim any more
// (finished, cancelled, reaped, or claimed again), so the session is dead.
var ErrClaimGone = errors.New("reconcile: investigations: the claim is no longer held")

// InvestigationWriterOptions wires the writer.
type InvestigationWriterOptions struct {
	Investigations store.Store[resource.InvestigationSpec, resource.InvestigationStatus]
	// EditIncident changes an Incident under the Incident writer's lock
	// (IncidentCorrelator.Edit). Nil: successes aren't notified.
	EditIncident func(ctx context.Context, id string, mutate func(*resource.Incident) (bool, error)) (resource.Incident, error)
	// Deliver queues an Incident's deliveries (DeliveryLoop.EnqueueIncident).
	Deliver func(incidentID string)
	Now     func() time.Time
	// NewClaimID makes claim IDs; nil is id.New.
	NewClaimID func() string
}

// InvestigationWriter changes Investigations.
type InvestigationWriter struct {
	o  InvestigationWriterOptions
	mu sync.Mutex
	// watch holds the IDs the reaper looks at: active ones, and automatic
	// successes not yet notified. loaded is false until the first pass
	// has read them all (after a restart).
	watch  map[string]bool
	loaded bool
}

// NewInvestigationWriter builds the writer.
func NewInvestigationWriter(o InvestigationWriterOptions) *InvestigationWriter {
	if o.Now == nil {
		o.Now = func() time.Time { return time.Now().UTC() }
	}
	if o.NewClaimID == nil {
		o.NewClaimID = id.New
	}
	return &InvestigationWriter{o: o, watch: map[string]bool{}}
}

// Create stores a new pending Investigation. Its owner Incident may have
// no other active one (*ActiveInvestigationError); past
// MaxInvestigationsPerIncident the oldest finished ones are removed.
// Status.RequestedBy is kept; the rest of the status is the writer's.
func (w *InvestigationWriter) Create(ctx context.Context, inv resource.Investigation) (resource.Investigation, error) {
	if inv.Metadata.Name == "" {
		inv.Metadata.Name = "investigation"
	}
	if err := resource.ValidateInvestigation(inv.Metadata, inv.Spec); err != nil {
		return resource.Investigation{}, err
	}
	incidentID := inv.Metadata.OwnerRefs[0].ID
	w.mu.Lock()
	defer w.mu.Unlock()
	siblings, err := w.o.Investigations.List(ctx, store.ListOptions{OwnerID: incidentID})
	if err != nil {
		return resource.Investigation{}, fmt.Errorf("reconcile: investigations: list %s: %w", incidentID, err)
	}
	if k := slices.IndexFunc(siblings, func(s resource.Investigation) bool { return s.Status.State.Active() }); k >= 0 {
		return resource.Investigation{}, &ActiveInvestigationError{ID: siblings[k].Metadata.ID}
	}
	if c := inv.Spec.Continues; c != "" && !slices.ContainsFunc(siblings, func(s resource.Investigation) bool {
		return s.Metadata.ID == c && !s.Status.State.Active()
	}) {
		return resource.Investigation{}, fmt.Errorf("%w: continues: a finished investigation of the same Incident", resource.ErrValidation)
	}
	inv.Status = resource.InvestigationStatus{
		State: resource.InvestigationPending, RequestedBy: inv.Status.RequestedBy, RequestedAt: w.o.Now(),
		AccessBy: inv.Status.AccessBy, AccessAt: inv.Status.AccessAt,
	}
	// A run at cluster access always records who allowed it (plan
	// decision 18): by default, whoever asked for it, now.
	if inv.Spec.Access == resource.AccessCluster && inv.Status.AccessBy == "" {
		if inv.Status.RequestedBy == "" {
			return resource.Investigation{}, fmt.Errorf("%w: access: a run at cluster access needs the person who allowed it", resource.ErrValidation)
		}
		now := inv.Status.RequestedAt
		inv.Status.AccessBy, inv.Status.AccessAt = inv.Status.RequestedBy, &now
	}
	created, err := w.o.Investigations.Create(ctx, inv)
	if err != nil {
		return resource.Investigation{}, fmt.Errorf("reconcile: investigations: create for %s: %w", incidentID, err)
	}
	w.watch[created.Metadata.ID] = true
	// Trimmed after the create, so a failed create never costs an old
	// report; a failed trim leaves one over the cap until the next create.
	if err := w.trim(ctx, siblings); err != nil {
		log.Printf("reconcile: investigations: %v", err)
	}
	return created, nil
}

// CreateAutomatic starts the automatic diagnosis of an Incident that rule
// ruleID opened (IncidentCorrelatorOptions.Investigate).
func (w *InvestigationWriter) CreateAutomatic(ctx context.Context, ruleID, incidentID string) error {
	_, err := w.Create(ctx, resource.Investigation{
		Metadata: resource.Metadata{OwnerRefs: []resource.OwnerRef{{Kind: resource.KindIncident, ID: incidentID}}},
		Spec:     resource.InvestigationSpec{Purpose: resource.PurposeDiagnosis, Trigger: resource.TriggerAutomatic},
		Status:   resource.InvestigationStatus{RequestedBy: "rule:" + ruleID},
	})
	return err
}

// trim removes the oldest finished of siblings (the Incident's others,
// before a new one was created) until they and the new one fit under the
// cap. Each removal is recorded as an Approval made by policy,
// as retention's are.
func (w *InvestigationWriter) trim(ctx context.Context, siblings []resource.Investigation) error {
	finished := slices.DeleteFunc(slices.Clone(siblings), func(s resource.Investigation) bool { return !s.Status.State.Finished() })
	slices.SortFunc(finished, func(a, b resource.Investigation) int { return a.Status.RequestedAt.Compare(b.Status.RequestedAt) })
	for n := len(siblings) + 1; n > resource.MaxInvestigationsPerIncident && len(finished) > 0; n-- {
		old := finished[0]
		finished = finished[1:]
		evidence := fmt.Sprintf("an Incident keeps its last %d investigations", resource.MaxInvestigationsPerIncident)
		intent := store.ApprovalIntent{Approval: resource.Approval{
			Metadata: resource.Metadata{Name: "cap of " + old.Metadata.Name},
			Spec: resource.ApprovalSpec{
				Action: resource.ApprovalAction{Verb: resource.ApprovalVerbDelete, Target: resource.Scope{Kind: resource.KindInvestigation, ID: old.Metadata.ID}},
				Reason: "Investigation cap: " + evidence,
			},
			Status: resource.ApprovalStatus{
				Phase:           resource.ApprovalApproved,
				RequestedBy:     resource.ApprovalActor{Actor: audit.ActorFrom(ctx)},
				RequestDecision: evidence,
				Decision:        &resource.ApprovalDecision{ByPolicy: true, Evidence: evidence},
			},
		}}
		err := w.o.Investigations.Delete(store.WithApproval(ctx, intent), old.Metadata.ID, false)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("reconcile: investigations: remove the oldest, %s: %w", old.Metadata.ID, err)
		}
		delete(w.watch, old.Metadata.ID)
	}
	return nil
}

// Update applies mutate to the stored Investigation under the lock,
// re-reading on a conflict. mutate's error is returned and nothing is
// written. An automatic run that this change made succeed is notified.
func (w *InvestigationWriter) Update(ctx context.Context, id string, mutate func(*resource.Investigation) (bool, error)) (resource.Investigation, error) {
	w.mu.Lock()
	got, err := w.update(ctx, id, mutate)
	w.mu.Unlock()
	if err != nil {
		return got, err
	}
	if w.needsNotify(got) {
		return w.notify(ctx, got), nil
	}
	return got, nil
}

func (w *InvestigationWriter) update(ctx context.Context, id string, mutate func(*resource.Investigation) (bool, error)) (resource.Investigation, error) {
	for attempt := 0; ; attempt++ {
		inv, err := w.o.Investigations.Get(ctx, id)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				delete(w.watch, id)
			}
			return inv, err
		}
		changed, err := mutate(&inv)
		if err != nil {
			return inv, err
		}
		if !changed {
			return inv, nil
		}
		got, err := w.o.Investigations.Update(ctx, inv)
		if errors.Is(err, store.ErrConflict) && attempt < 2 {
			continue
		}
		if err == nil {
			w.track(got)
		}
		return got, err
	}
}

// track keeps the reaper's set in step with a stored Investigation.
func (w *InvestigationWriter) track(inv resource.Investigation) {
	if inv.Status.State.Active() || w.needsNotify(inv) {
		w.watch[inv.Metadata.ID] = true
	} else {
		delete(w.watch, inv.Metadata.ID)
	}
}

// Claim moves a pending Investigation to running under a new claim ID,
// with a lease of InvestigationLease (ErrNotPending otherwise).
func (w *InvestigationWriter) Claim(ctx context.Context, id string, runner resource.InvestigationRunner) (resource.Investigation, error) {
	return w.Update(ctx, id, func(inv *resource.Investigation) (bool, error) {
		if inv.Status.State != resource.InvestigationPending {
			return false, ErrNotPending
		}
		now := w.o.Now()
		r := runner
		inv.Status.State = resource.InvestigationRunning
		inv.Status.Runner = &r
		inv.Status.Lease = &resource.InvestigationLease{ClaimID: w.o.NewClaimID(), ExpiresAt: now.Add(InvestigationLease)}
		inv.Status.StartedAt = &now
		inv.Status.Reason, inv.Status.Message = "", ""
		return true, nil
	})
}

// held is the check every claimed call makes: running, under claimID.
func held(inv *resource.Investigation, claimID string) error {
	if inv.Status.State != resource.InvestigationRunning || inv.Status.Lease == nil || claimID == "" || inv.Status.Lease.ClaimID != claimID {
		return ErrClaimGone
	}
	return nil
}

// Renew extends the lease by InvestigationLease from now.
func (w *InvestigationWriter) Renew(ctx context.Context, id, claimID string) (resource.Investigation, error) {
	return w.Update(ctx, id, func(inv *resource.Investigation) (bool, error) {
		if err := held(inv, claimID); err != nil {
			return false, err
		}
		inv.Status.Lease.ExpiresAt = w.o.Now().Add(InvestigationLease)
		return true, nil
	})
}

// Release gives up a claim. planLimit puts it back to pending while its
// window lasts; anything else, or a window that has passed, fails it with
// reason.
func (w *InvestigationWriter) Release(ctx context.Context, id, claimID, reason, message string) (resource.Investigation, error) {
	return w.Update(ctx, id, func(inv *resource.Investigation) (bool, error) {
		if err := held(inv, claimID); err != nil {
			return false, err
		}
		now := w.o.Now()
		if reason == resource.ReasonPlanLimit && now.Before(resource.InvestigationWindowEnds(*inv)) {
			toPending(inv)
			inv.Status.Reason, inv.Status.Message = reason, message
			return true, nil
		}
		finish(inv, resource.InvestigationFailed, reason, message, now)
		return true, nil
	})
}

// InvestigationResult is what a successful run submits, after
// validation (resource.ValidateReport) and with the server's read log.
type InvestigationResult struct {
	Report     resource.InvestigationReport
	Validation []resource.ReportProblem
	Usage      *resource.InvestigationUsage
	Path       []resource.InvestigationRead
	Unreadable []resource.InvestigationUnreadable
}

// Submit stores a run's report and ends it as succeeded; an automatic
// run's success is then queued to the Incident's channels.
func (w *InvestigationWriter) Submit(ctx context.Context, id, claimID string, res InvestigationResult) (resource.Investigation, error) {
	return w.Update(ctx, id, func(inv *resource.Investigation) (bool, error) {
		if err := held(inv, claimID); err != nil {
			return false, err
		}
		rep := res.Report
		inv.Status.Report = &rep
		inv.Status.Validation = res.Validation
		inv.Status.Usage = res.Usage
		inv.Status.Path = res.Path
		inv.Status.Unreadable = res.Unreadable
		refused := slices.ContainsFunc(res.Unreadable, func(u resource.InvestigationUnreadable) bool {
			return u.Reason == resource.UnreadableNeedsClusterAccess
		})
		inv.Status.NeedsClusterAccess = resource.NeedsClusterAccess(inv.Spec, rep, refused)
		finish(inv, resource.InvestigationSucceeded, "", "", w.o.Now())
		return true, nil
	})
}

// Fail ends a claimed run as failed (a malformed report, a timeout), with
// the read log so far.
func (w *InvestigationWriter) Fail(ctx context.Context, id, claimID, reason, message string, path []resource.InvestigationRead, unreadable []resource.InvestigationUnreadable) (resource.Investigation, error) {
	return w.Update(ctx, id, func(inv *resource.Investigation) (bool, error) {
		if err := held(inv, claimID); err != nil {
			return false, err
		}
		inv.Status.Path, inv.Status.Unreadable = path, unreadable
		finish(inv, resource.InvestigationFailed, reason, message, w.o.Now())
		return true, nil
	})
}

// Cancel ends an active Investigation as cancelled (a person's act); a
// finished one is left as it is.
func (w *InvestigationWriter) Cancel(ctx context.Context, id, message string) (resource.Investigation, error) {
	return w.Update(ctx, id, func(inv *resource.Investigation) (bool, error) {
		if !inv.Status.State.Active() {
			return false, nil
		}
		finish(inv, resource.InvestigationCancelled, resource.ReasonCancelled, message, w.o.Now())
		return true, nil
	})
}

func toPending(inv *resource.Investigation) {
	inv.Status.State = resource.InvestigationPending
	inv.Status.Runner, inv.Status.Lease, inv.Status.StartedAt = nil, nil, nil
}

func finish(inv *resource.Investigation, state resource.InvestigationState, reason, message string, now time.Time) {
	inv.Status.State = state
	inv.Status.Lease = nil
	inv.Status.FinishedAt = &now
	inv.Status.Reason, inv.Status.Message = reason, message
}

// Run reaps every InvestigationReapEvery until ctx ends.
func (w *InvestigationWriter) Run(ctx context.Context) {
	ctx = audit.WithInterface(audit.WithActor(ctx, InvestigationsActor), InterfaceName)
	t := time.NewTicker(InvestigationReapEvery)
	defer t.Stop()
	for {
		if err := w.Reap(ctx); err != nil && ctx.Err() == nil {
			log.Printf("reconcile: investigations: reaper: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Reap is one reaper pass:
//   - a pending Investigation past its window fails as noRunner;
//   - a running one whose lease expired goes back to pending (its claim
//     ID gone, so the old session is dead), keeping its window, and fails
//     as noRunner if that has passed too;
//   - an automatic success not yet notified is notified.
//
// The first pass reads every Investigation; later ones read only those
// the writer is watching.
func (w *InvestigationWriter) Reap(ctx context.Context) error {
	ids, err := w.watched(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		if _, err := w.Update(ctx, id, w.reap); err != nil && !errors.Is(err, store.ErrNotFound) {
			errs = append(errs, fmt.Errorf("%s: %w", id, err))
		}
	}
	return errors.Join(errs...)
}

// reap is the reaper's change to one Investigation.
func (w *InvestigationWriter) reap(inv *resource.Investigation) (bool, error) {
	now := w.o.Now()
	ends := resource.InvestigationWindowEnds(*inv)
	switch inv.Status.State {
	case resource.InvestigationPending:
		if now.Before(ends) {
			return false, nil
		}
		finish(inv, resource.InvestigationFailed, resource.ReasonNoRunner,
			"no runner claimed it within "+pluralMinutes(int(inv.Spec.Window()/time.Minute)), now)
		return true, nil
	case resource.InvestigationRunning:
		if l := inv.Status.Lease; l != nil && now.Before(l.ExpiresAt) {
			return false, nil
		}
		if !now.Before(ends) {
			finish(inv, resource.InvestigationFailed, resource.ReasonNoRunner,
				"its runner stopped renewing the claim, and the window has passed", now)
			return true, nil
		}
		toPending(inv)
		inv.Status.Message = "its runner stopped renewing the claim; waiting for another"
		return true, nil
	}
	return false, nil
}

// watched is the reaper's list of IDs, read in full the first time.
func (w *InvestigationWriter) watched(ctx context.Context) ([]string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.loaded {
		all, err := w.o.Investigations.List(ctx, store.ListOptions{})
		if err != nil {
			return nil, fmt.Errorf("reconcile: investigations: list: %w", err)
		}
		for _, inv := range all {
			w.track(inv)
		}
		w.loaded = true
	}
	ids := make([]string, 0, len(w.watch))
	for id := range w.watch {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids, nil
}

// needsNotify: an automatic success not yet queued to the channels.
func (w *InvestigationWriter) needsNotify(inv resource.Investigation) bool {
	return w.o.EditIncident != nil && inv.Spec.Trigger == resource.TriggerAutomatic &&
		inv.Status.State == resource.InvestigationSucceeded && !inv.Status.Notified
}

// notify queues one investigated delivery per channel of the Incident
// (deduped by the Investigation's ID), then marks the Investigation
// notified. On an error it's left unmarked, and the reaper tries again.
func (w *InvestigationWriter) notify(ctx context.Context, inv resource.Investigation) resource.Investigation {
	if len(inv.Metadata.OwnerRefs) == 0 {
		return inv
	}
	incidentID := inv.Metadata.OwnerRefs[0].ID
	queued := false
	_, err := w.o.EditIncident(ctx, incidentID, func(i *resource.Incident) (bool, error) {
		if slices.ContainsFunc(i.Status.Deliveries, func(d resource.AlertDelivery) bool {
			return d.Event == resource.DeliveryEventInvestigated && d.Ref == inv.Metadata.ID
		}) {
			return false, nil
		}
		at := w.o.Now()
		for _, ch := range i.Status.Channels() {
			i.Status.AddDelivery(resource.AlertDelivery{ChannelID: ch, Event: resource.DeliveryEventInvestigated, State: resource.DeliveryPending, At: at, Ref: inv.Metadata.ID})
			queued = true
		}
		return queued, nil
	})
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		log.Printf("reconcile: investigations: notify %s on Incident %s (retried by the reaper): %v", inv.Metadata.ID, incidentID, err)
		return inv
	}
	if queued && w.o.Deliver != nil {
		w.o.Deliver(incidentID)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	got, err := w.update(ctx, inv.Metadata.ID, func(x *resource.Investigation) (bool, error) {
		if x.Status.Notified {
			return false, nil
		}
		x.Status.Notified = true
		return true, nil
	})
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			log.Printf("reconcile: investigations: mark %s notified: %v", inv.Metadata.ID, err)
		}
		return inv
	}
	return got
}

// pluralMinutes is n minutes in words: "1 minute", "30 minutes".
func pluralMinutes(n int) string {
	if n == 1 {
		return "1 minute"
	}
	return fmt.Sprintf("%d minutes", n)
}
