package reconcile

import (
	"cmp"
	"context"
	"errors"
	"fmt"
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
	// conditionBackedUp is on an app's Volume once it has a policy or a
	// backup. False means its last backup failed, or one is overdue.
	conditionBackedUp = "BackedUp"
	// ReasonLastBackupFailed and ReasonBackupOverdue are what alerts fire on.
	ReasonLastBackupFailed = "LastBackupFailed"
	ReasonBackupOverdue    = "BackupOverdue"
	ReasonNeverBackedUp    = "NeverBackedUp"

	// overdueAfter is how long after its time a good backup must have begun.
	overdueAfter = time.Hour
	// maxLateStop is how late a backup may still stop the app: an outage
	// planned for the night mustn't come in the morning because Serendip
	// was off. One that stops nothing is made however late.
	maxLateStop = time.Hour
	// maxExpiries bounds the backups one pass deletes.
	maxExpiries = 10
)

// BackupPolicyStores are what a policy reads and writes.
type BackupPolicyStores struct {
	Policies     TxStore[resource.BackupPolicySpec, resource.BackupPolicyStatus]
	Points       store.Store[resource.RecoveryPointSpec, resource.RecoveryPointStatus]
	NewPoints    store.TxCreator[resource.RecoveryPointSpec, resource.RecoveryPointStatus]
	Atomic       store.Atomic
	Volumes      store.Store[resource.VolumeSpec, resource.VolumeStatus]
	Environments store.Store[resource.EnvironmentSpec, resource.EnvironmentStatus]
}

// BackupPolicyReconciler makes each scheduled backup once, as a
// RecoveryPoint that runs like any other, and deletes the oldest beyond
// what the policy keeps. The engine's resync is its clock, so a backup
// begins within one resync interval of its time.
type BackupPolicyReconciler struct {
	BackupPolicyStores
	now func() time.Time
}

func NewBackupPolicyReconciler(s BackupPolicyStores, now func() time.Time) *BackupPolicyReconciler {
	return &BackupPolicyReconciler{BackupPolicyStores: s, now: now}
}

var _ Reconciler = (*BackupPolicyReconciler)(nil)

func (r *BackupPolicyReconciler) Reconcile(ctx context.Context, ref graph.ResourceRef) error {
	p, err := r.Policies.Get(ctx, ref.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	vol, err := r.Volumes.Get(ctx, resource.BackupPolicyVolume(p))
	if errors.Is(err, store.ErrNotFound) {
		return nil // the policy goes with it
	}
	if err != nil {
		return err
	}
	points, err := volumePoints(ctx, r.Points, vol.Metadata.ID)
	if err != nil {
		return err
	}
	now := r.now().UTC()
	was := p.Status
	p.Status.Conditions = slices.Clone(was.Conditions)
	p.Status.NextRun = nil
	var made *resource.RecoveryPoint
	cond := resource.Condition{Status: resource.ConditionFalse, Reason: resource.ReasonDisabled,
		Message: "the policy is off: it makes no backups and deletes none"}
	if p.Spec.IsEnabled() {
		next, err := p.Spec.Schedule.Next(now)
		if err != nil {
			return err
		}
		p.Status.NextRun = &next
		if made, err = r.due(ctx, &p, vol, points, now); err != nil {
			return err
		}
		if cond, err = backupHealth(&p, vol, points, now); err != nil {
			return err
		}
	}
	cond.Type, cond.LastTransitionTime = conditionReady, now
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
			return fmt.Errorf("make the scheduled backup: %w", err)
		}
	case !reflect.DeepEqual(was, p.Status):
		if _, err := r.Policies.Update(ctx, p); err != nil {
			return err
		}
	}
	if !p.Spec.IsEnabled() {
		return nil
	}
	return r.expire(ctx, p, points)
}

// due answers the backup to make now, if any, noting on p the time it's
// for. After a stop of Serendip only the latest missed one is made.
func (r *BackupPolicyReconciler) due(ctx context.Context, p *resource.BackupPolicy, vol resource.Volume, points []resource.RecoveryPoint, now time.Time) (*resource.RecoveryPoint, error) {
	at, err := p.Spec.Schedule.Last(now)
	if err != nil {
		return nil, err
	}
	if !at.After(p.Status.Since) || (p.Status.LastDue != nil && !at.After(*p.Status.LastDue)) {
		return nil, nil
	}
	if slices.ContainsFunc(points, func(o resource.RecoveryPoint) bool { return o.Spec.Policy != "" && !o.Status.Phase.Done() }) {
		return nil, nil // the one before hasn't ended: this one waits, so they don't pile up
	}
	p.Status.LastDue, p.Status.MissedAt = &at, nil
	if vol.Status.Claim == "" {
		return nil, nil // the app never ran, so there's no data
	}
	if p.Spec.Consistency == resource.BackupStop && now.Sub(at) > maxLateStop {
		p.Status.MissedAt = &at
		return nil, nil
	}
	env, err := r.Environments.Get(ctx, vol.Spec.Environment)
	if err != nil {
		return nil, fmt.Errorf("read the volume's Environment: %w", err)
	}
	project := ownerOf(env.Metadata, resource.KindProject)
	if project == "" {
		return nil, fmt.Errorf("the volume's Environment %s has no Project", env.Metadata.ID)
	}
	point := resource.NewRecoveryPoint(vol, project, p.Spec.Vault, p.Spec.Consistency, now)
	point.Metadata.ID = id.New()
	point.Spec.Policy = p.Metadata.ID
	point.Status.RequestedBy = p.Status.SavedBy
	if p.Spec.Consistency == resource.BackupStop {
		point.Status.StopDecision = "BackupPolicy " + p.Metadata.ID + ", when it was saved: " + p.Status.StopDecision
	}
	p.Status.LastRecoveryPoint = point.Metadata.ID
	return &point, nil
}

// expire deletes the scheduled backups beyond what p keeps, oldest first.
// The newest good ones always stay, so nothing goes before a newer good one
// exists. Failed ones' records are kept to the same number, also only once a
// newer good one exists: deleting one takes its vault, and that shows it can
// be reached. Each delete has an Approval decided by policy (constitution
// 5), whose clean-up deletes the files.
func (r *BackupPolicyReconciler) expire(ctx context.Context, p resource.BackupPolicy, points []resource.RecoveryPoint) error {
	var old []resource.RecoveryPoint
	for _, phase := range []resource.RecoveryPointPhase{resource.RecoveryPointSucceeded, resource.RecoveryPointFailed} {
		kept, good := 0, false
		for _, o := range points { // newest first
			good = good || o.Status.Phase == resource.RecoveryPointSucceeded
			if o.Spec.Policy == "" || o.Status.Phase != phase {
				continue
			}
			if kept++; kept > p.Spec.Keep && good && o.Status.Settled {
				old = append(old, o)
			}
		}
	}
	slices.SortFunc(old, func(a, b resource.RecoveryPoint) int { return cmp.Compare(a.Metadata.ID, b.Metadata.ID) })
	for _, o := range old[:min(len(old), maxExpiries)] {
		evidence := fmt.Sprintf("retention: BackupPolicy %s keeps %d", p.Metadata.ID, p.Spec.Keep)
		a := resource.Approval{
			Metadata: resource.Metadata{ID: id.New(), Name: "retention of " + o.Metadata.Name},
			Spec: resource.ApprovalSpec{
				Action: resource.ApprovalAction{Verb: resource.ApprovalVerbDelete, Target: resource.Scope{Kind: resource.KindRecoveryPoint, ID: o.Metadata.ID}},
				Reason: fmt.Sprintf("backup retention: BackupPolicy %s keeps %d backups%s", p.Metadata.Name, p.Spec.Keep, savedBy(p)),
			},
			Status: resource.ApprovalStatus{Phase: resource.ApprovalApproved, RequestedBy: resource.ApprovalActor{Actor: ActorName},
				RequestDecision: evidence, Decision: &resource.ApprovalDecision{ByPolicy: true, Evidence: evidence}},
		}
		dctx := audit.WithPolicyDecision(ctx, fmt.Sprintf("approved: %s by policy (%s)", a.Metadata.ID, evidence))
		err := r.Points.Delete(store.WithApproval(dctx, store.ApprovalIntent{Approval: a}), o.Metadata.ID, false)
		if errors.Is(err, store.ErrInUse) {
			continue // it's being restored; a later pass deletes it
		}
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("delete backup %s, past its policy's %d: %w", o.Metadata.ID, p.Spec.Keep, err)
		}
	}
	return requeueWhen(nil, len(old) > maxExpiries)
}

func savedBy(p resource.BackupPolicy) string {
	if p.Status.SavedBy == nil {
		return ""
	}
	return ", as last saved by " + p.Status.SavedBy.Actor
}

// volumePoints are a Volume's backups, newest first (IDs sort by time).
func volumePoints(ctx context.Context, s store.Store[resource.RecoveryPointSpec, resource.RecoveryPointStatus], volumeID string) ([]resource.RecoveryPoint, error) {
	all, err := s.List(ctx, store.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list the volume's backups: %w", err)
	}
	all = slices.DeleteFunc(all, func(p resource.RecoveryPoint) bool { return p.Spec.Volume != volumeID })
	slices.SortFunc(all, func(a, b resource.RecoveryPoint) int { return cmp.Compare(b.Metadata.ID, a.Metadata.ID) })
	return all, nil
}

// underWay reports whether p is being made, past waiting its turn.
func underWay(p resource.RecoveryPoint) bool {
	return p.Status.Phase == resource.RecoveryPointStopping || p.Status.Phase == resource.RecoveryPointRunning
}

// lastGood is when the newest good backup was taken, or nil.
func lastGood(points []resource.RecoveryPoint) *time.Time {
	var at *time.Time
	for _, p := range points {
		if s := p.Status; s.Phase == resource.RecoveryPointSucceeded && s.StartedAt != nil && (at == nil || s.StartedAt.After(*at)) {
			at = s.StartedAt
		}
	}
	return at
}

// backupHealth says how a Volume's backups are doing: False when the last
// one failed or one is overdue, and Unknown before there's any. policy is
// nil without a schedule, and then nothing is ever overdue. points are
// newest first.
func backupHealth(policy *resource.BackupPolicy, vol resource.Volume, points []resource.RecoveryPoint, now time.Time) (resource.Condition, error) {
	c := resource.Condition{Type: conditionBackedUp, Status: resource.ConditionUnknown, Reason: ReasonNeverBackedUp, Message: "never backed up"}
	good := lastGood(points)
	if good != nil {
		c.Status, c.Reason, c.Message = resource.ConditionTrue, ReasonBackedUp, "the last backup was good"
	}
	// due is the scheduled time no good backup has come after, if it's late.
	var due time.Time
	if policy != nil && policy.Spec.IsEnabled() && vol.Status.Claim != "" {
		at, err := policy.Spec.Schedule.Last(now.Add(-overdueAfter))
		if err != nil {
			return c, err
		}
		if at.After(policy.Status.Since) && (good == nil || good.Before(at)) {
			due = at
		}
	}
	// One that's being made has its own time limit, so it isn't overdue.
	if slices.ContainsFunc(points, underWay) {
		due = time.Time{}
	}
	last := slices.IndexFunc(points, func(p resource.RecoveryPoint) bool { return p.Status.Phase.Done() })
	switch {
	case last >= 0 && points[last].Status.Phase == resource.RecoveryPointFailed && !points[last].Metadata.CreatedAt.Before(due):
		c.Status, c.Reason, c.Message = resource.ConditionFalse, ReasonLastBackupFailed, "the last backup failed"
		if f := findCondition(points[last].Status.Conditions, conditionReady); f != nil {
			c.Message += " (" + f.Reason + "): " + f.Message
		}
	case !due.IsZero():
		c.Status, c.Reason = resource.ConditionFalse, ReasonBackupOverdue
		c.Message = "a backup was due at " + due.Format(time.RFC3339) + ", and no good one was made since"
		if m := policy.Status.MissedAt; m != nil && m.Equal(due) {
			c.Message += ": Serendip wasn't running then, and it was too late to stop the app for it"
		}
	}
	return c, nil
}

// UseBackups lets the reconciler say how an app Volume's backups are doing.
func (r *VolumeReconciler) UseBackups(points store.Store[resource.RecoveryPointSpec, resource.RecoveryPointStatus],
	policies store.Store[resource.BackupPolicySpec, resource.BackupPolicyStatus], now func() time.Time) *VolumeReconciler {
	r.points, r.policies, r.now = points, policies, now
	return r
}

// noteBackups puts the last good backup and the BackedUp Condition on vol,
// for the caller to write. A Volume with no policy and no backup has
// neither.
func (r *VolumeReconciler) noteBackups(ctx context.Context, vol *resource.Volume) error {
	if r.points == nil {
		return nil
	}
	points, err := volumePoints(ctx, r.points, vol.Metadata.ID)
	if err != nil {
		return err
	}
	owned, err := r.policies.List(ctx, store.ListOptions{OwnerID: vol.Metadata.ID})
	if err != nil {
		return fmt.Errorf("read the volume's backup policy: %w", err)
	}
	var policy *resource.BackupPolicy
	if len(owned) > 0 {
		policy = &owned[0]
	}
	vol.Status.LastBackup = lastGood(points)
	if policy == nil && len(points) == 0 {
		vol.Status.Conditions = slices.DeleteFunc(slices.Clone(vol.Status.Conditions), func(c resource.Condition) bool { return c.Type == conditionBackedUp })
		return nil
	}
	now := r.now().UTC()
	c, err := backupHealth(policy, *vol, points, now)
	if err != nil {
		return err
	}
	c.LastTransitionTime = now
	if !conditionUnchanged(vol.Status.Conditions, c) {
		vol.Status.Conditions = upsertCondition(vol.Status.Conditions, keepTransitionTime(vol.Status.Conditions, c))
	}
	return nil
}
