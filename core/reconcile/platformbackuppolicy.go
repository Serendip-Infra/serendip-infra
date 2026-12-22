package reconcile

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"reflect"
	"slices"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

const (
	// ReasonKitOutOfDate: the recovery kit a person saved no longer opens
	// the backups, because the vault or one of its keys changed since.
	ReasonKitOutOfDate = "RecoveryKitOutOfDate"
	// ReasonPolicyVaultGone: the policy's vault was deleted.
	ReasonPolicyVaultGone = "VaultNotFound"
	// ReasonNoSchedule: there are good platform backups, but nothing makes
	// new ones, so how current they are is for a person to judge.
	ReasonNoSchedule = "NoSchedule"
)

// PlatformBackupPolicyDeps are what the platform backup's policy reads and
// writes.
type PlatformBackupPolicyDeps struct {
	Policies  TxStore[resource.PlatformBackupPolicySpec, resource.PlatformBackupPolicyStatus]
	Points    store.Store[resource.PlatformRecoveryPointSpec, resource.PlatformRecoveryPointStatus]
	NewPoints store.TxCreator[resource.PlatformRecoveryPointSpec, resource.PlatformRecoveryPointStatus]
	Atomic    store.Atomic
	Vaults    VaultAccess
	Marks     VaultMarks
	Now       func() time.Time
}

// PlatformBackupPolicyReconciler makes each scheduled platform backup once,
// deletes the oldest beyond what the policy keeps, and says how the backups
// are doing (spec 038 plan decision 12). It works as spec 032's
// BackupPolicyReconciler does for a volume, and the engine's resync is its
// clock too.
type PlatformBackupPolicyReconciler struct {
	PlatformBackupPolicyDeps
}

func NewPlatformBackupPolicyReconciler(d PlatformBackupPolicyDeps) *PlatformBackupPolicyReconciler {
	return &PlatformBackupPolicyReconciler{PlatformBackupPolicyDeps: d}
}

var _ Reconciler = (*PlatformBackupPolicyReconciler)(nil)

func (r *PlatformBackupPolicyReconciler) Reconcile(ctx context.Context, ref graph.ResourceRef) error {
	p, err := r.Policies.Get(ctx, ref.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	points, err := platformPoints(ctx, r.Points)
	if err != nil {
		return err
	}
	install, err := r.Marks.Install(ctx)
	if err != nil {
		return err
	}
	now := r.Now().UTC()
	was := p.Status
	p.Status.Conditions = slices.Clone(was.Conditions)
	p.Status.NextRun = nil
	var made *resource.PlatformRecoveryPoint
	if p.Spec.IsEnabled() {
		next, err := p.Spec.Schedule.Next(now)
		if err != nil {
			return err
		}
		p.Status.NextRun = &next
		if made, err = platformDue(&p, points, install, now); err != nil {
			return err
		}
	}
	h, err := r.Health(ctx, &p, points, now)
	if err != nil {
		return err
	}
	cond := resource.Condition{Type: conditionReady, Status: h.Status, Reason: h.Reason, Message: h.Message, LastTransitionTime: now}
	if !p.Spec.IsEnabled() && h.Status != resource.ConditionFalse {
		cond.Status, cond.Reason = resource.ConditionFalse, resource.ReasonDisabled
		cond.Message = "the schedule is off: it makes no backups and deletes none. " + h.Message
	}
	if !conditionUnchanged(p.Status.Conditions, cond) {
		p.Status.Conditions = upsertCondition(p.Status.Conditions, keepTransitionTime(p.Status.Conditions, cond))
	}
	switch {
	case made != nil:
		// The backup and the note that its time was dealt with are written
		// together, so a crash can't lose it or make it twice.
		if err := r.Atomic.Atomically(ctx, func(tx store.Tx) error {
			if _, err := r.NewPoints.CreateIn(ctx, tx, *made); err != nil {
				return err
			}
			_, err := r.Policies.UpdateIn(ctx, tx, p)
			return err
		}); err != nil {
			return fmt.Errorf("make the scheduled platform backup: %w", err)
		}
	case !reflect.DeepEqual(was, p.Status):
		if _, err := r.Policies.Update(ctx, p); err != nil {
			return err
		}
	}
	// Nothing is deleted from a vault another install has taken over: it
	// may be restoring from those backups now.
	if !p.Spec.IsEnabled() || h.Reason == ReasonTakenOver {
		return nil
	}
	return r.expire(ctx, p, points)
}

// platformDue answers the backup to make now, if any, noting on p the time
// it's for. After a stop of Serendip only the latest missed one is made,
// and only if it isn't too late to stop the services for it.
func platformDue(p *resource.PlatformBackupPolicy, points []resource.PlatformRecoveryPoint, install string, now time.Time) (*resource.PlatformRecoveryPoint, error) {
	at, err := p.Spec.Schedule.Last(now)
	if err != nil {
		return nil, err
	}
	if !at.After(p.Status.Since) || (p.Status.LastDue != nil && !at.After(*p.Status.LastDue)) {
		return nil, nil
	}
	if slices.ContainsFunc(points, func(o resource.PlatformRecoveryPoint) bool { return o.Spec.Scheduled && !o.Status.Phase.Done() }) {
		return nil, nil // the one before hasn't ended: this one waits, so they don't pile up
	}
	p.Status.LastDue, p.Status.MissedAt = &at, nil
	if now.Sub(at) > maxLateStop {
		p.Status.MissedAt = &at
		return nil, nil
	}
	point := resource.NewPlatformRecoveryPoint(p.Spec.Vault, install, true, now)
	point.Metadata.ID = id.New()
	point.Status.RequestedBy = p.Status.SavedBy
	point.Status.StopDecision = "PlatformBackupPolicy " + p.Metadata.ID + ", when it was saved: " + p.Status.StopDecision
	p.Status.LastRecoveryPoint = point.Metadata.ID
	return &point, nil
}

// expire deletes the scheduled backups beyond what p keeps, oldest first,
// as spec 032 does: the newest good ones always stay, and failed ones'
// records are kept to the same number. Each delete has an Approval decided
// by policy (constitution 5), whose clean-up deletes the files.
func (r *PlatformBackupPolicyReconciler) expire(ctx context.Context, p resource.PlatformBackupPolicy, points []resource.PlatformRecoveryPoint) error {
	var old []resource.PlatformRecoveryPoint
	for _, phase := range []resource.PlatformBackupPhase{resource.PlatformBackupSucceeded, resource.PlatformBackupFailed} {
		kept, good := 0, false
		for _, o := range points { // newest first
			good = good || o.Status.Phase == resource.PlatformBackupSucceeded
			if !o.Spec.Scheduled || o.Status.Phase != phase {
				continue
			}
			// A newer Succeeded one is whole, settled or not.
			if kept++; kept > p.Spec.Keep && good && o.Status.Settled {
				old = append(old, o)
			}
		}
	}
	slices.SortFunc(old, func(a, b resource.PlatformRecoveryPoint) int { return cmp.Compare(a.Metadata.ID, b.Metadata.ID) })
	for _, o := range old[:min(len(old), maxExpiries)] {
		evidence := fmt.Sprintf("retention: PlatformBackupPolicy %s keeps %d", p.Metadata.ID, p.Spec.Keep)
		by := ""
		if p.Status.SavedBy != nil {
			by = ", as last saved by " + p.Status.SavedBy.Actor
		}
		a := resource.Approval{
			Metadata: resource.Metadata{ID: id.New(), Name: "retention of " + o.Metadata.Name},
			Spec: resource.ApprovalSpec{
				Action: resource.ApprovalAction{Verb: resource.ApprovalVerbDelete, Target: resource.Scope{Kind: resource.KindPlatformRecoveryPoint, ID: o.Metadata.ID}},
				Reason: fmt.Sprintf("platform backup retention: the policy keeps %d backups%s", p.Spec.Keep, by),
			},
			Status: resource.ApprovalStatus{Phase: resource.ApprovalApproved, RequestedBy: resource.ApprovalActor{Actor: ActorName},
				RequestDecision: evidence, Decision: &resource.ApprovalDecision{ByPolicy: true, Evidence: evidence}},
		}
		dctx := audit.WithPolicyDecision(ctx, fmt.Sprintf("approved: %s by policy (%s)", a.Metadata.ID, evidence))
		err := r.Points.Delete(store.WithApproval(dctx, store.ApprovalIntent{Approval: a}), o.Metadata.ID, false)
		if errors.Is(err, store.ErrInUse) {
			continue // it's being restored from; a later pass deletes it
		}
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("delete platform backup %s, past its policy's %d: %w", o.Metadata.ID, p.Spec.Keep, err)
		}
	}
	return requeueWhen(nil, len(old) > maxExpiries)
}

// platformPoints are the platform backups, newest first (IDs sort by time).
func platformPoints(ctx context.Context, s store.Store[resource.PlatformRecoveryPointSpec, resource.PlatformRecoveryPointStatus]) ([]resource.PlatformRecoveryPoint, error) {
	all, err := s.List(ctx, store.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list the platform backups: %w", err)
	}
	slices.SortFunc(all, func(a, b resource.PlatformRecoveryPoint) int { return cmp.Compare(b.Metadata.ID, a.Metadata.ID) })
	return all, nil
}

// PlatformBackupHealth is how the platform's backups are doing: what
// GET /v1/availability answers, and what alerts fire on.
type PlatformBackupHealth struct {
	// Status is True while they're good and on time, False when something
	// needs a person, and Unknown before the first good one.
	Status  resource.ConditionStatus `json:"status"`
	Reason  string                   `json:"reason"`
	Message string                   `json:"message"`
	// LastGood is when the newest good backup was taken.
	LastGood *time.Time `json:"lastGood,omitempty"`
	NextRun  *time.Time `json:"nextRun,omitempty"`
}

// Health says how the platform's backups are doing under p, which is nil
// without a policy. points are newest first.
func (r *PlatformBackupPolicyReconciler) Health(ctx context.Context, p *resource.PlatformBackupPolicy, points []resource.PlatformRecoveryPoint, now time.Time) (PlatformBackupHealth, error) {
	h := PlatformBackupHealth{Status: resource.ConditionUnknown, Reason: ReasonNeverBackedUp, Message: "never backed up"}
	for _, o := range points {
		if s := o.Status; s.Phase == resource.PlatformBackupSucceeded && s.StartedAt != nil && (h.LastGood == nil || s.StartedAt.After(*h.LastGood)) {
			h.LastGood = s.StartedAt
		}
	}
	bad := func(reason, message string) (PlatformBackupHealth, error) {
		h.Status, h.Reason, h.Message = resource.ConditionFalse, reason, message
		return h, nil
	}
	// The newest that ended failed: whatever else is true, that's said.
	last := slices.IndexFunc(points, func(o resource.PlatformRecoveryPoint) bool { return o.Status.Phase.Done() })
	lastFailed := func() (PlatformBackupHealth, error) {
		msg := "the last platform backup failed"
		if f := findCondition(points[last].Status.Conditions, conditionReady); f != nil {
			msg += " (" + f.Reason + "): " + f.Message
		}
		return bad(ReasonLastBackupFailed, msg)
	}
	failed := last >= 0 && points[last].Status.Phase == resource.PlatformBackupFailed
	if h.LastGood != nil {
		h.Status, h.Reason = resource.ConditionTrue, ReasonBackedUp
		h.Message = "the newest good platform backup was taken at " + h.LastGood.UTC().Format(time.RFC3339)
	}
	// Without a schedule nothing is ever overdue, so a good backup only
	// says when it was taken, never that all is well.
	unscheduled := func(why string) (PlatformBackupHealth, error) {
		if failed {
			return lastFailed()
		}
		if h.LastGood == nil {
			h.Message = "never backed up: " + why
			return h, nil
		}
		h.Status, h.Reason = resource.ConditionUnknown, ReasonNoSchedule
		h.Message += ", and nothing makes new ones: " + why
		return h, nil
	}
	if p == nil {
		return unscheduled("there's no platform backup policy")
	}
	h.NextRun = p.Status.NextRun
	// What only a person can put right comes first.
	if p.Status.Kit == nil {
		return bad(ReasonKitNotSaved, "nobody has confirmed they saved the recovery kit, and no platform backup runs before that")
	}
	vault, err := r.Vaults.Vaults.Get(ctx, p.Spec.Vault)
	if errors.Is(err, store.ErrNotFound) {
		return bad(ReasonPolicyVaultGone, "the policy's vault no longer exists")
	}
	if err != nil {
		return h, err
	}
	mark, err := r.Marks.Mark(ctx, vault.Metadata.ID, vault.Spec.Location())
	if err != nil {
		return h, err
	}
	if mark != nil && mark.TakenBy != "" {
		return bad(ReasonTakenOver, "an install restored from this one's backup makes its platform backups in the vault now, so this one makes none there")
	}
	install, err := r.Marks.Install(ctx)
	if err != nil {
		return h, err
	}
	sources, err := KitSourcesNow(ctx, r.Vaults.Secrets, install, vault)
	if err != nil {
		return h, err
	}
	if !sources.Same(p.Status.Kit.From) {
		return bad(ReasonKitOutOfDate, "the vault or one of its keys changed since the recovery kit was saved, so that kit no longer opens the backups: save a new one")
	}
	if !p.Spec.IsEnabled() {
		return unscheduled("the schedule is off")
	}
	// due is the scheduled time no good backup has come after, if it's late.
	var due time.Time
	at, err := p.Spec.Schedule.Last(now.Add(-overdueAfter))
	if err != nil {
		return h, err
	}
	if at.After(p.Status.Since) && (h.LastGood == nil || h.LastGood.Before(at)) {
		due = at
	}
	// One that's being made has its own time limit, so it isn't overdue.
	if slices.ContainsFunc(points, func(o resource.PlatformRecoveryPoint) bool { return !o.Status.Phase.Done() }) {
		due = time.Time{}
	}
	switch {
	case failed && !points[last].Metadata.CreatedAt.Before(due):
		return lastFailed()
	case !due.IsZero():
		msg := "a platform backup was due at " + due.Format(time.RFC3339) + ", and no good one was made since"
		if m := p.Status.MissedAt; m != nil && m.Equal(due) {
			msg += ": Serendip wasn't running then, and it was too late to stop the services for it"
		}
		return bad(ReasonBackupOverdue, msg)
	}
	return h, nil
}

// KitSourcesNow are the sources a recovery kit made now from vault would
// have: the time each of its Secrets' values was written, read from the
// store. A Secret that's gone has none.
func KitSourcesNow(ctx context.Context, secrets store.Store[resource.SecretSpec, resource.SecretStatus], install string, vault resource.BackupVault) (resource.KitSources, error) {
	written := map[string]time.Time{}
	for _, id := range vault.Spec.SecretIDs() {
		sec, err := secrets.Get(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return resource.KitSources{}, err
		}
		if t := sec.Status.LastSyncedAt; t != nil {
			written[id] = t.UTC()
		}
	}
	return resource.NewKitSources(install, vault, written), nil
}

// HealthNow is Health as it is now, for the API and the alerts: of the
// install's one policy, or of none.
func (r *PlatformBackupPolicyReconciler) HealthNow(ctx context.Context) (PlatformBackupHealth, error) {
	policies, err := r.Policies.List(ctx, store.ListOptions{})
	if err != nil {
		return PlatformBackupHealth{}, err
	}
	points, err := platformPoints(ctx, r.Points)
	if err != nil {
		return PlatformBackupHealth{}, err
	}
	var p *resource.PlatformBackupPolicy
	if len(policies) > 0 {
		p = &policies[0]
	}
	return r.Health(ctx, p, points, r.Now().UTC())
}

// PlatformBackupForget deletes a platform backup from its vault once its
// record was deleted: by a person, or by retention. It waits while another
// platform backup is under way, since both need the vault's repository,
// and none starts while it's pending (PlatformBackupDeps.Unsettled).
func PlatformBackupForget(access VaultAccess, points store.Store[resource.PlatformRecoveryPointSpec, resource.PlatformRecoveryPointStatus],
	provider BackupProvider) CleanupFunc {
	return func(ctx context.Context, ref resource.ApprovalRef) error {
		runner, ok := provider.(PlatformBackupRunner)
		if !ok {
			return nil // it never made one
		}
		if err := PlatformBackupCleanup(provider)(ctx, ref); err != nil {
			return err
		}
		var spec resource.PlatformRecoveryPointSpec
		if err := json.Unmarshal(ref.LastSpec, &spec); err != nil {
			return fmt.Errorf("read where platform backup %s is: %w", ref.ID, err)
		}
		if spec.Install == "" {
			// Only one asked for before spec 038 T008 lacks it. Guessing the
			// install could delete another's backup, so its files stay.
			log.Printf("reconcile: platform backup %s: no install in its record, so it's left in its vault", ref.ID)
			return nil
		}
		others, err := platformPoints(ctx, points)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(others, func(o resource.PlatformRecoveryPoint) bool { return underWayPlatform(o.Status.Phase) }) {
			return RequeueAfter{}
		}
		if _, err := access.Vaults.Get(ctx, spec.Vault); errors.Is(err, store.ErrNotFound) {
			return nil // nowhere to delete it from
		}
		a, reason, message, err := access.write(ctx, spec.Vault)
		if err != nil {
			return err
		}
		if reason == ReasonTakenOver {
			// The install restored from it keeps it as its history.
			log.Printf("reconcile: platform backup %s: left in its vault, which another Serendip restored from this one's backup has now", ref.ID)
			return nil
		}
		if reason != "" {
			return fmt.Errorf("delete platform backup %s from its vault: %s: %s", ref.ID, reason, message)
		}
		done, err := runner.ForgetPlatform(ctx, a, spec.Install, ref.ID)
		if err == nil && !done {
			err = RequeueAfter{}
		}
		return err
	}
}

// PlatformBackupCleanup removes what a deleted platform backup left on the
// platform. It leaves the vault alone: that's PlatformBackupForget's, for
// a backup deleted on purpose.
func PlatformBackupCleanup(provider BackupProvider) CleanupFunc {
	return func(ctx context.Context, ref resource.ApprovalRef) error {
		runner, ok := provider.(PlatformBackupRunner)
		if !ok {
			return nil
		}
		gone, err := runner.RemovePlatform(ctx, ref.ID)
		if err == nil && !gone {
			err = fmt.Errorf("platform backup %s is still being stopped", ref.ID)
		}
		return err
	}
}

// underWayPlatform reports whether a backup in phase p uses its vault now.
func underWayPlatform(p resource.PlatformBackupPhase) bool {
	return p == resource.PlatformBackupPreparing || p == resource.PlatformBackupCopying || p == resource.PlatformBackupUploading
}

// forgetting reports whether a platform backup is being deleted from a vault.
func forgetting(approvals []resource.Approval) bool {
	return slices.ContainsFunc(approvals, func(a resource.Approval) bool {
		t := a.Spec.Action
		return t.Verb == resource.ApprovalVerbDelete && t.Target.Kind == resource.KindPlatformRecoveryPoint && !a.Status.Settled
	})
}
