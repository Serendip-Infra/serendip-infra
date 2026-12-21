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

// After a restore from a platform backup, apps' Volumes name storage that
// was on the old cluster (spec 038 plan decision 11). At the resume a person
// chose for each: restore one of its backups, start empty, or decide later.
// The resume only records the choice on the Volume (NoteResumeChoice). Its
// reconciler then looks for the storage: only if it's gone is the choice
// carried out, by spec 032's restore or new storage. Storage that came back
// with the cluster keeps its data, so nothing a person didn't review is
// replaced without an Approval. "Later" leaves the app waiting with its data
// missing, until a restore (with an Approval, as any restore over a Volume)
// or a delete. The app waits while a choice is pending.

// NoteResumeChoice records c on vol, as made by by at the resume.
func NoteResumeChoice(vol *resource.Volume, c resource.RestoreVolumeChoice, by resource.ApprovalActor, at time.Time) error {
	if err := c.Validate(); err != nil {
		return err
	}
	vol.Status.Resume = &resource.VolumeResume{Choice: c.Choice, RecoveryPoint: c.RecoveryPoint, By: by, At: at.UTC()}
	return nil
}

// ReasonKeptAfterRestore: the storage came back with the cluster, so the
// choice made at the resume wasn't needed.
const ReasonKeptAfterRestore = "KeptAfterRestore"

// resumeStep carries out vol's choice from the resume, once it's known
// whether its storage came back, and answers vol as stored.
func (r *VolumeReconciler) resumeStep(ctx context.Context, vol resource.Volume) (resource.Volume, error) {
	choice := vol.Status.Resume
	if choice == nil {
		return vol, nil
	}
	claims, ok := r.provider.(ClaimProvider)
	if !ok || r.placer == nil {
		return vol, nil // claimPass says it's unsupported; the choice waits
	}
	gone := true
	if vol.Status.Claim != "" {
		place, err := r.place(ctx, vol)
		if err != nil {
			return vol, err
		}
		if place != "" {
			st, err := claims.EnsureClaim(ctx, claimFor(vol, vol.Status.Claim, place), false)
			if err != nil {
				return vol, err
			}
			gone = !st.Exists
		}
	}
	next := vol
	next.Status.Resume = nil
	now := r.clock()
	switch {
	case !gone:
		next.Status.Conditions = upsertCondition(slices.Clone(next.Status.Conditions), resource.Condition{Type: conditionBound,
			Status: resource.ConditionUnknown, Reason: ReasonKeptAfterRestore, LastTransitionTime: now,
			Message: fmt.Sprintf("the storage came back with the cluster, so its data is kept: the choice at the resume (%s) wasn't needed", choice.Choice)})
	default:
		var point *resource.RecoveryPoint
		if choice.Choice == resource.VolumeRestoreBackup && r.points != nil {
			p, err := r.points.Get(ctx, choice.RecoveryPoint)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return vol, err
			}
			if err == nil {
				point = &p
			}
		}
		if err := applyResumeChoice(&next, *choice, point, now); err != nil {
			// Refused now (the backup is gone, say): the data stays missing,
			// and the reason is said.
			next = vol
			next.Status.Resume = nil
			next.Status.Conditions = upsertCondition(slices.Clone(next.Status.Conditions), resource.Condition{Type: conditionBound,
				Status: resource.ConditionFalse, Reason: ReasonDataMissing, LastTransitionTime: now,
				Message: fmt.Sprintf("the storage stayed with the cluster lost in the restore, and the choice at the resume couldn't be carried out (%v): restore a backup, or delete the Volume to start empty", err)})
		}
	}
	return r.volumes.Update(ctx, next)
}

func (r *VolumeReconciler) clock() time.Time {
	if r.now != nil {
		return r.now().UTC()
	}
	return time.Now().UTC()
}

// applyResumeChoice changes vol, whose storage is gone, as c chose. point
// is c's backup, for a restore only. On an error vol may be changed in
// part: the caller drops it.
func applyResumeChoice(vol *resource.Volume, c resource.VolumeResume, point *resource.RecoveryPoint, now time.Time) error {
	bound := func(reason, message string) {
		vol.Status.Conditions = upsertCondition(slices.Clone(vol.Status.Conditions), resource.Condition{Type: conditionBound,
			Status: resource.ConditionFalse, Reason: reason, Message: message, LastTransitionTime: now})
	}
	switch c.Choice {
	case resource.VolumeDecideLater:
		bound(ReasonDataMissing, "the storage stayed with the cluster lost in the restore, and the data was left for later: restore a backup, or delete the Volume to start empty")
		return nil
	case resource.VolumeStartEmpty:
		dropLostStorage(vol)
		vol.Status.Restore = nil
		vol.Status.Conditions = removeCondition(vol.Status.Conditions, conditionRestored)
		bound(ReasonPending, fmt.Sprintf("starts empty, as %s chose when resuming after the restore", c.By.Actor))
		return nil
	case resource.VolumeRestoreBackup:
		if point == nil || point.Metadata.ID != c.RecoveryPoint {
			return fmt.Errorf("%w: backup %s is gone", ErrRestoreRefused, c.RecoveryPoint)
		}
		// A restore from before is the old cluster's, and nothing more
		// will happen to it here.
		if r := vol.Status.Restore; r != nil && !r.Active() && !r.Settled {
			r = r.Clone()
			r.Settled, r.Replaced = true, nil
			vol.Status.Restore = r
		}
		if err := CheckRestore(*vol, *point); err != nil {
			return err
		}
		dropLostStorage(vol)
		BeginRestore(vol, *point, "", c.By, now)
		bound(ReasonRestoring, "a backup is being restored into it")
		return nil
	}
	return fmt.Errorf("%w: no such choice %q", resource.ErrValidation, c.Choice)
}

// dropLostStorage forgets the storage vol names, which is gone with the
// cluster it was on, and where it was: the restore or the empty start
// makes new storage, as for a new Volume, so the app waits for that.
func dropLostStorage(vol *resource.Volume) {
	vol.Status.Claim, vol.Status.Nodes, vol.Status.Protection, vol.Status.Usage = "", nil, nil, nil
	vol.Status.SizeEnforced, vol.Status.Expandable = nil, false
	if r := vol.Status.Restore; r != nil && len(r.Replaced) > 0 {
		r = r.Clone()
		r.Replaced = nil
		vol.Status.Restore = r
	}
}
