package reconcile

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// DeleteFunc deletes a resource of any kind through its store; the
// context carries the approval (store.WithApproval).
type DeleteFunc func(ctx context.Context, kind resource.Kind, id string, cascade bool) error

// CleanupFunc cleans up after one resource an executed approval removed,
// from what the approval recorded (a Secret's value, at its path). It
// must be idempotent: a retry after a crash runs it again.
type CleanupFunc func(ctx context.Context, ref resource.ApprovalRef) error

// ApprovalReconciler carries approvals through to the end (spec 019 plan.md
// decision 7): it expires overdue requests, executes approved ones through
// the store's delete (which refuses a target that changed since it was
// reviewed), cleans up after what they removed, and verifies the result.
// Deciding is never its job: that's a person's, or policy's, through the
// API.
type ApprovalReconciler struct {
	approvals store.Store[resource.ApprovalSpec, resource.ApprovalStatus]
	delete    DeleteFunc
	// cleaners are the kinds that need clean-up after a delete. A kind
	// listed here is never verified until its clean-up has succeeded.
	cleaners map[resource.Kind]CleanupFunc
	// targetCleaners replace a kind's clean-up for the resource the delete
	// named, where that differs from one a cascade took along.
	targetCleaners map[resource.Kind]CleanupFunc
	exists         func(ctx context.Context, kind resource.Kind, id string) (bool, error)
	now            func() time.Time
	// nodes executes the node verbs (spec 031); nil fails them.
	nodes *NodeVerbs
}

func NewApprovalReconciler(
	approvals store.Store[resource.ApprovalSpec, resource.ApprovalStatus],
	del DeleteFunc,
	cleaners map[resource.Kind]CleanupFunc,
	exists func(ctx context.Context, kind resource.Kind, id string) (bool, error),
	now func() time.Time,
) *ApprovalReconciler {
	return &ApprovalReconciler{approvals: approvals, delete: del, cleaners: cleaners, exists: exists, now: now}
}

// UseTargetCleanup sets kind's clean-up for a resource deleted by name. kind
// needs its ordinary clean-up too.
func (r *ApprovalReconciler) UseTargetCleanup(kind resource.Kind, clean CleanupFunc) *ApprovalReconciler {
	if r.targetCleaners == nil {
		r.targetCleaners = map[resource.Kind]CleanupFunc{}
	}
	r.targetCleaners[kind] = clean
	return r
}

var _ Reconciler = (*ApprovalReconciler)(nil)

// Condition reasons an approval's conditions carry beyond the Decided ones
// the API sets.
const (
	ReasonStaleTarget    = "StaleTarget"
	ReasonDeleteFailed   = "DeleteFailed"
	ReasonCleanupPending = "Pending"
	ReasonCleanupDone    = "Done"
	ReasonNothingToClean = "NothingToClean"
)

func (r *ApprovalReconciler) Reconcile(ctx context.Context, ref graph.ResourceRef) error {
	a, err := r.approvals.Get(ctx, ref.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	switch a.Status.Phase {
	case resource.ApprovalPending:
		return r.expire(ctx, a)
	case resource.ApprovalApproved:
		return r.execute(ctx, a)
	case resource.ApprovalExecuted:
		return r.finish(ctx, a)
	default:
		// Rejected, Expired, Failed: nothing will happen to it again.
		return nil
	}
}

// expire moves an overdue pending approval to Expired, or asks to be
// checked again when it falls due.
func (r *ApprovalReconciler) expire(ctx context.Context, a resource.Approval) error {
	if a.Status.ExpiresAt.IsZero() {
		return nil
	}
	now := r.now().UTC()
	if left := a.Status.ExpiresAt.Sub(now); left > 0 {
		return RequeueAfter{Delay: left}
	}
	if err := resource.ApprovalTransition(a.Status.Phase, resource.ApprovalExpired); err != nil {
		return err
	}
	a.Status.Phase = resource.ApprovalExpired
	a.Status.Settled = true
	a.Status.Conditions = upsertCondition(a.Status.Conditions, resource.Condition{
		Type: resource.ApprovalConditionDecided, Status: resource.ConditionTrue, Reason: "Expired",
		Message: "nobody decided before " + a.Status.ExpiresAt.Format(time.RFC3339), LastTransitionTime: now,
	})
	if a.Spec.Action.Verb == resource.ApprovalVerbJoin && r.nodes != nil {
		return r.expireJoin(ctx, a)
	}
	_, err := r.approvals.Update(ctx, a)
	return err
}

// overtake settles the pending approvals of verb on targetID that events
// made pointless (a plan superseded, a machine a plan joined): Expired,
// saying why, so nobody is asked to decide them. Each is written once:
// a settled one is skipped, so a repeated pass writes nothing.
func overtake(ctx context.Context, approvals store.Store[resource.ApprovalSpec, resource.ApprovalStatus],
	approvalsFor func(context.Context, string) ([]resource.Approval, error), targetID string, verb resource.ApprovalVerb, why string, now time.Time) error {
	if approvals == nil || approvalsFor == nil {
		return nil
	}
	all, err := approvalsFor(ctx, targetID)
	if err != nil {
		return err
	}
	for _, a := range all {
		if a.Spec.Action.Verb != verb || a.Status.Phase != resource.ApprovalPending {
			continue
		}
		if err := resource.ApprovalTransition(a.Status.Phase, resource.ApprovalExpired); err != nil {
			return err
		}
		// Not expire()'s path: for a join, expireJoin would reject the
		// Node, and here the Node goes on (a plan joins it).
		a.Status.Phase = resource.ApprovalExpired
		a.Status.Settled = true
		a.Status.Conditions = upsertCondition(a.Status.Conditions, resource.Condition{
			Type: resource.ApprovalConditionDecided, Status: resource.ConditionTrue, Reason: ReasonOvertaken,
			Message: "no longer needed: " + why, LastTransitionTime: now,
		})
		if _, err := approvals.Update(ctx, a); err != nil {
			return fmt.Errorf("settling approval %s: %w", a.Metadata.ID, err)
		}
	}
	return nil
}

// ReasonOvertaken is a pending approval that events made pointless.
const ReasonOvertaken = "Overtaken"

// execute runs an approved action. The store checks, in the delete's own
// transaction, that the target and what a cascade removes are exactly what
// was reviewed, and moves the approval to Executed with it.
func (r *ApprovalReconciler) execute(ctx context.Context, a resource.Approval) error {
	act := a.Spec.Action
	// A second layer under the API's (constitution 5): only policy, or a
	// person or API key who isn't the requester, can have approved it.
	if err := decidedLegitimately(a); err != nil {
		reason := ReasonDeleteFailed
		if act.Verb != resource.ApprovalVerbDelete {
			reason = ReasonNotExecuted
		}
		return r.fail(ctx, a, reason, "not executed: "+err.Error())
	}
	if act.Verb != resource.ApprovalVerbDelete {
		return r.executeNodeVerb(ctx, a)
	}
	radius := make([]resource.Scope, len(a.Status.BlastRadius))
	for i, ref := range a.Status.BlastRadius {
		radius[i] = ref.Scope()
	}
	intent := store.ApprovalIntent{Approval: a, Existing: true, ExpectedVersion: a.Status.TargetVersion, ExpectedRadius: radius}
	// Only the delete carries the approval as its decision; the approval's
	// own status writes below are the reconciler's.
	delCtx := store.WithApproval(audit.WithPolicyDecision(ctx, executionDecision(a)), intent)

	err := r.delete(delCtx, act.Target.Kind, act.Target.ID, act.Cascade)
	switch {
	case err == nil:
		// The store moved it to Executed; that update's event brings it back
		// here for clean-up.
		return nil
	case errors.Is(err, store.ErrStale), errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrHasChildren):
		return r.fail(ctx, a, ReasonStaleTarget, "the target changed since the request, so nothing was deleted: "+err.Error())
	case errors.Is(err, store.ErrInUse):
		// Something still names the target: retrying won't help until
		// that use is removed, and a new request reviews it again.
		return r.fail(ctx, a, ReasonDeleteFailed, "not executed: "+err.Error())
	case errors.Is(err, store.ErrNoApproval):
		// The record can't authorise the delete (no reviewed version or
		// radius): retrying would never succeed.
		return r.fail(ctx, a, ReasonDeleteFailed, "not executed: "+err.Error())
	default:
		// Transient (or a conflicting write to the approval itself): the
		// engine retries, and the store re-checks everything then. Say so
		// on the approval, once per distinct error.
		log.Printf("reconcile: approval %s: delete of %s failed, will retry: %v", a.Metadata.ID, act.Target, err)
		msg := "the delete failed and will be retried"
		// A cancelled context failed the delete; don't spend it on a write.
		if prev := findCondition(a.Status.Conditions, resource.ApprovalConditionExecuted); ctx.Err() == nil && (prev == nil || prev.Message != msg) {
			a.Status.Conditions = upsertCondition(a.Status.Conditions, resource.Condition{
				Type: resource.ApprovalConditionExecuted, Status: resource.ConditionFalse, Reason: ReasonDeleteFailed,
				Message: msg, LastTransitionTime: r.now().UTC(),
			})
			if _, uerr := r.approvals.Update(ctx, a); uerr != nil {
				return errors.Join(err, uerr)
			}
		}
		return err
	}
}

// decidedLegitimately checks who approved a: policy, or a person or API key
// other than the requester (policy.MayDecide), as the API enforces.
func decidedLegitimately(a resource.Approval) error {
	d := a.Status.Decision
	switch {
	case d == nil:
		return errors.New("the approval records no decision")
	case d.ByPolicy:
		return nil
	case d.By == nil || d.By.Principal == nil:
		return errors.New("the approval records no approver")
	}
	return policy.MayDecide(policy.Principal{Type: d.By.Principal.Type, ID: d.By.Principal.ID}, a.Status.RequestedBy.Principal)
}

// executionDecision is what the delete's audit rows record as the decision
// that allowed it: the approval, who approved it, and who asked.
func executionDecision(a resource.Approval) string {
	by := "policy"
	if d := a.Status.Decision; d != nil && !d.ByPolicy && d.By != nil {
		by = d.By.Actor
	}
	return fmt.Sprintf("approved: %s by %s; requested by %s", a.Metadata.ID, by, a.Status.RequestedBy.Actor)
}

// fail ends an approved action that can't be executed. Nothing was
// deleted.
func (r *ApprovalReconciler) fail(ctx context.Context, a resource.Approval, reason, message string) error {
	if err := resource.ApprovalTransition(a.Status.Phase, resource.ApprovalFailed); err != nil {
		return err
	}
	a.Status.Phase = resource.ApprovalFailed
	a.Status.Settled = true
	a.Status.Conditions = upsertCondition(a.Status.Conditions, resource.Condition{
		Type: resource.ApprovalConditionExecuted, Status: resource.ConditionFalse, Reason: reason,
		Message: message, LastTransitionTime: r.now().UTC(),
	})
	_, err := r.approvals.Update(ctx, a)
	if errors.Is(err, store.ErrNotFound) {
		return nil // the approval itself is gone: nothing left to record
	}
	return err
}

// finish cleans up after an executed action, one removed resource at a
// time, saving progress after each, then verifies that everything it
// removed is gone. An approval is Verified only when both are done.
func (r *ApprovalReconciler) finish(ctx context.Context, a resource.Approval) error {
	if c := findCondition(a.Status.Conditions, resource.ApprovalConditionVerified); c != nil && c.Status == resource.ConditionTrue {
		return nil
	}
	if a.Spec.Action.Verb != resource.ApprovalVerbDelete {
		// The node verbs remove nothing: Verified is the target reaching
		// the verb's end.
		if a.Status.Settled {
			return nil
		}
		return r.verifyNodeVerb(ctx, a)
	}
	for _, i := range cleanupOrder(a.Status.BlastRadius) {
		ref := a.Status.BlastRadius[i]
		clean, ok := r.cleaners[ref.Kind]
		if !ok || ref.CleanedUp {
			continue
		}
		if target, ok := r.targetCleaners[ref.Kind]; ok && ref.Scope() == a.Spec.Action.Target {
			clean = target
		}
		if err := clean(ctx, ref); err != nil {
			return r.cleanupPending(ctx, a, err)
		}
		a.Status.BlastRadius[i].CleanedUp = true
		updated, err := r.approvals.Update(ctx, a)
		if err != nil {
			return err
		}
		a = updated
	}

	now := r.now().UTC()
	// The claim is scoped to what this reconciler did: records removed and
	// any clean-up registered for their kinds. Workload teardown is still
	// reported by each kind's own reconciler (T012 review).
	reason, message := ReasonNothingToClean, "no approval-driven clean-up applies to what it removed"
	if r.needsCleanup(a) {
		reason, message = ReasonCleanupDone, "every clean-up for what it removed is done"
	}
	prevCleaned := findCondition(a.Status.Conditions, resource.ApprovalConditionCleanedUp)
	cleanedRecorded := prevCleaned != nil && prevCleaned.Status == resource.ConditionTrue && prevCleaned.Reason == reason
	a.Status.Conditions = upsertCondition(a.Status.Conditions, resource.Condition{
		Type: resource.ApprovalConditionCleanedUp, Status: resource.ConditionTrue, Reason: reason, Message: message, LastTransitionTime: now,
	})
	var left []string
	for _, ref := range a.Status.BlastRadius {
		ok, err := r.exists(ctx, ref.Kind, ref.ID)
		if err != nil {
			return err
		}
		if ok {
			left = append(left, ref.Scope().String())
		}
	}
	verified := resource.Condition{Type: resource.ApprovalConditionVerified, Status: resource.ConditionTrue, Reason: "Gone",
		Message: fmt.Sprintf("all %d removed record(s) are gone from Serendip", len(a.Status.BlastRadius)), LastTransitionTime: now}
	if len(left) > 0 {
		verified.Status, verified.Reason, verified.Message = resource.ConditionFalse, "StillPresent", fmt.Sprintf("still present: %v", left)
	}
	// No write when nothing changed since the last check
	// (core/reconcile/CLAUDE.md).
	prevVerified := findCondition(a.Status.Conditions, resource.ApprovalConditionVerified)
	if !(prevVerified != nil && prevVerified.Status == verified.Status && prevVerified.Message == verified.Message && cleanedRecorded) {
		a.Status.Conditions = upsertCondition(a.Status.Conditions, verified)
		// Verified ends it: nothing more will happen, so resync stops
		// revisiting it.
		a.Status.Settled = len(left) == 0
		if _, err := r.approvals.Update(ctx, a); err != nil {
			return err
		}
	}
	// Something removed is still there (it shouldn't be): look again soon
	// rather than only at the next resync.
	return requeueWhen(nil, len(left) > 0)
}

// cleanupOrder is the order to clean refs up in: as recorded, with Volumes
// and then Environments last, since a Volume's storage is in a place that
// belongs to its Environment. A Volume's storage is gone only once its
// Deployment's pod is (spec 032), so cleaned before its Deployment it
// would wait for ever.
func cleanupOrder(refs []resource.ApprovalRef) []int {
	var order, volumes, envs []int
	for i, ref := range refs {
		switch ref.Kind {
		case resource.KindVolume:
			volumes = append(volumes, i)
		case resource.KindEnvironment:
			envs = append(envs, i)
		default:
			order = append(order, i)
		}
	}
	return slices.Concat(order, volumes, envs)
}

// cleanupPending records why clean-up hasn't finished, once per distinct
// reason, and asks to be retried: the erase is retried until it succeeds.
func (r *ApprovalReconciler) cleanupPending(ctx context.Context, a resource.Approval, cause error) error {
	left := 0
	for _, ref := range a.Status.BlastRadius {
		if _, ok := r.cleaners[ref.Kind]; ok && !ref.CleanedUp {
			left++
		}
	}
	// The cause is logged, never stored: a provider's error text doesn't
	// belong in what the API returns.
	reason, message := ReasonCleanupPending, fmt.Sprintf("%d left to clean up; retrying", left)
	notReady := errors.Is(cause, ErrProviderNotReady)
	_, underWay := errors.AsType[RequeueAfter](cause)
	if underWay {
		message = fmt.Sprintf("%d left to clean up; under way", left)
	} else if notReady {
		reason, message = ReasonProviderNotReady, fmt.Sprintf("%d left to clean up; waiting for its capability to be ready", left)
	} else {
		log.Printf("reconcile: approval %s: clean-up failed, will retry: %v", a.Metadata.ID, cause)
	}
	prev := findCondition(a.Status.Conditions, resource.ApprovalConditionCleanedUp)
	if prev == nil || prev.Status != resource.ConditionFalse || prev.Reason != reason || prev.Message != message {
		a.Status.Conditions = upsertCondition(a.Status.Conditions, resource.Condition{
			Type: resource.ApprovalConditionCleanedUp, Status: resource.ConditionFalse, Reason: reason, Message: message, LastTransitionTime: r.now().UTC(),
		})
		if _, err := r.approvals.Update(ctx, a); err != nil {
			return err
		}
	}
	if notReady || underWay {
		return RequeueAfter{}
	}
	return cause
}

// needsCleanup reports whether anything a removed has a clean-up.
func (r *ApprovalReconciler) needsCleanup(a resource.Approval) bool {
	for _, ref := range a.Status.BlastRadius {
		if _, ok := r.cleaners[ref.Kind]; ok {
			return true
		}
	}
	return false
}
