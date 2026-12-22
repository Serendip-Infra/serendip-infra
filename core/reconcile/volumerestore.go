package reconcile

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Restoring a backup into a Volume (spec 032 plan decision 9). The backup
// fills new storage that nothing else uses. Only once it's complete and
// checked does the Volume switch to it, in one write, and the Deployment's
// next rollout stops the app and starts it with the new storage. So the app
// never runs on part of a backup, wherever this is cut short. The storage
// from before goes once the app serves.

// conditionRestored is on a Volume a backup was restored into: Unknown while
// that's under way.
const conditionRestored = "Restored"

const (
	// ReasonRestoring: a backup is being restored.
	ReasonRestoring = "Restoring"
	ReasonRestored  = "Restored"
	// ReasonRestoreFailed: the restore's run failed. On Bound, a new Volume
	// has no storage because its restore failed, for any reason.
	ReasonRestoreFailed = "RestoreFailed"
	// ReasonAppNotReady: the files are restored, and the app didn't become
	// ready with them.
	ReasonAppNotReady = "AppNotReady"
	// ReasonBackupMissing: the backup is gone, from Serendip or its vault.
	ReasonBackupMissing = "BackupMissing"
	// ReasonRestoreWaiting: the restore waits for its turn.
	ReasonRestoreWaiting = "WaitingForTurn"

	// restoreLimit ends a run that takes longer.
	restoreLimit = 6 * time.Hour
)

// ErrRestoreRefused is CheckRestore's answer.
var ErrRestoreRefused = errors.New("restore refused")

// CheckRestore says whether point can be restored into vol now. The API
// checks it when the restore is asked for, and an Approval's execution
// again.
func CheckRestore(vol resource.Volume, point resource.RecoveryPoint) error {
	switch r := vol.Status.Restore; {
	case !vol.Spec.ForComponent():
		return fmt.Errorf("%w: only an app's volume can be restored into", ErrRestoreRefused)
	case r != nil && !r.Settled:
		return fmt.Errorf("%w: another restore into the volume hasn't ended", ErrRestoreRefused)
	case point.Status.Phase != resource.RecoveryPointSucceeded || point.Status.Snapshot == "":
		return fmt.Errorf("%w: the backup didn't succeed, so there's nothing to restore", ErrRestoreRefused)
	}
	return nil
}

// BeginRestore notes on vol that point is to be restored into it. approval
// is empty for a new Volume.
func BeginRestore(vol *resource.Volume, point resource.RecoveryPoint, approval string, by resource.ApprovalActor, now time.Time) {
	if vol.Metadata.ID == "" {
		vol.Metadata.ID = id.New() // a new Volume's: its storage is named after it
	}
	if c := findCondition(vol.Status.Conditions, conditionBound); c != nil && c.Reason == ReasonDataMissing {
		// Its storage is gone (after a platform restore, its app may never
		// have run on this cluster): it's filled as a new Volume's, so the
		// app is deployed and waits for it, not for what's gone.
		dropLostStorage(vol)
	}
	// Never the first storage's number: a pod deployed before the Volume has
	// any names that one, and would start on it half filled.
	n := max(claimNumber(vol.Status.Claim), 0)
	var replaced []string
	if last := vol.Status.Restore; last != nil {
		n = max(n, claimNumber(last.Claim))
		replaced = slices.Clone(last.Replaced) // the app never ran on what came after
	}
	vol.Status.Restore = &resource.VolumeRestore{ID: id.New(), RecoveryPoint: point.Metadata.ID, Approval: approval,
		RequestedBy: &by, RequestedAt: now.UTC(), Phase: resource.RestoreQueued, Claim: ClaimName(vol.Metadata.ID, n+1), Replaced: replaced}
	vol.Status.Conditions = upsertCondition(slices.Clone(vol.Status.Conditions), resource.Condition{Type: conditionRestored,
		Status: resource.ConditionUnknown, Reason: ReasonRestoring, Message: "the restore begins in a moment", LastTransitionTime: now.UTC()})
}

// claimNumber is which of its Volume's storages name is, or -1.
func claimNumber(name string) int {
	n, err := strconv.Atoi(name[strings.LastIndexByte(name, '-')+1:])
	if err != nil {
		return -1
	}
	return n
}

// claimsBefore are the storages a pod of vol's app may still have from
// before the last restore.
func claimsBefore(vol resource.Volume) []string {
	first := ClaimName(vol.Metadata.ID, 0)
	if slices.Contains(vol.Status.Restore.Replaced, first) {
		return vol.Status.Restore.Replaced
	}
	return append(slices.Clone(vol.Status.Restore.Replaced), first)
}

// unrestored is the state of a new Volume that has no storage yet because a
// backup is to fill it.
func unrestored(r *resource.VolumeRestore) ClaimState {
	if r.Phase == resource.RestoreFailed {
		return ClaimState{Reason: ReasonRestoreFailed, Message: "the restore that was to fill it failed; restore again, or delete the Volume to start empty"}
	}
	return ClaimState{Reason: ReasonRestoring, Message: "a backup is being restored into it"}
}

// restoring is what restores need beyond a VolumeReconciler's own stores.
type restoring struct {
	access   VaultAccess
	provider BackupProvider
	enqueue  func(graph.ResourceRef)
}

// UseRestores lets the reconciler carry restores out. It needs UseApps and
// UseBackups.
func (r *VolumeReconciler) UseRestores(access VaultAccess, provider BackupProvider, enqueue func(graph.ResourceRef)) *VolumeReconciler {
	r.restores = &restoring{access: access, provider: provider, enqueue: enqueue}
	return r
}

// restoreStep takes vol's restore one step on, and answers vol as stored.
// again asks for another pass soon.
func (r *VolumeReconciler) restoreStep(ctx context.Context, vol resource.Volume) (_ resource.Volume, again bool, err error) {
	if vol.Status.Restore == nil {
		return vol, false, nil
	}
	s := &restoreStep{r: r, vol: vol, rs: vol.Status.Restore.Clone()}
	if s.rs.Settled {
		if s.rs.AppReadyAt == nil || len(s.rs.Replaced) == 0 {
			return vol, false, nil
		}
		// The app became ready after all, so what's kept for it can go.
		s.rs.Settled = false
		if s.rs.SwitchedAt == nil { // with an earlier restore's files
			c := findCondition(vol.Status.Conditions, conditionRestored)
			return s.write(ctx, c.Status, c.Reason, c.Message)
		}
		s.rs.Phase = resource.RestoreSucceeded
		return s.write(ctx, resource.ConditionTrue, ReasonRestored, "the app runs with the restored files")
	}
	runner, claims, ok := r.restoreParts()
	if !ok {
		s.rs.Settled = true // nothing was started that needs removing
		return s.end(ctx, resource.RestoreFailed, ReasonVolumesUnsupported, "this install can't restore backups")
	}
	s.runner, s.claims = runner, claims
	switch s.rs.Phase {
	case resource.RestoreFilling:
		vol, again, err = s.filling(ctx)
	case resource.RestoreStarting:
		vol, again, err = s.starting(ctx)
	case resource.RestoreSucceeded, resource.RestoreFailed:
		vol, again, err = s.settle(ctx)
	default:
		vol, again, err = s.queued(ctx)
	}
	if errors.Is(err, ErrProviderNotReady) {
		return vol, true, nil
	}
	return vol, again, err
}

func (r *VolumeReconciler) restoreParts() (RestoreRunner, ClaimProvider, bool) {
	if r.restores == nil || r.placer == nil || r.points == nil {
		return nil, nil, false
	}
	runner, ok := r.restores.provider.(RestoreRunner)
	claims, can := r.provider.(ClaimProvider)
	_, backups := r.restores.provider.(BackupRunner)
	return runner, claims, ok && can && backups
}

// restoreStep is one pass over one restore. rs is changed, and written with
// vol.
type restoreStep struct {
	r      *VolumeReconciler
	vol    resource.Volume
	rs     *resource.VolumeRestore
	runner RestoreRunner
	claims ClaimProvider
}

func (s *restoreStep) now() time.Time { return s.r.now().UTC() }

func (s *restoreStep) write(ctx context.Context, status resource.ConditionStatus, reason, message string) (resource.Volume, bool, error) {
	next := s.vol
	c := resource.Condition{Type: conditionRestored, Status: status, Reason: reason, Message: message, LastTransitionTime: s.now()}
	next.Status.Conditions = upsertCondition(slices.Clone(next.Status.Conditions), keepTransitionTime(next.Status.Conditions, c))
	next.Status.Restore = s.rs
	out, err := s.r.volumes.Update(ctx, next)
	if err != nil {
		return s.vol, false, fmt.Errorf("write the restore into volume %s: %w", s.vol.Metadata.ID, err)
	}
	return out, true, nil
}

// waiting records why the restore isn't going on, once, and looks again.
func (s *restoreStep) waiting(ctx context.Context, reason, message string) (resource.Volume, bool, error) {
	c := findCondition(s.vol.Status.Conditions, conditionRestored)
	if c != nil && c.Status == resource.ConditionUnknown && c.Reason == reason && c.Message == message {
		return s.vol, true, nil
	}
	return s.write(ctx, resource.ConditionUnknown, reason, message)
}

func (s *restoreStep) end(ctx context.Context, phase resource.RestorePhase, reason, message string) (resource.Volume, bool, error) {
	now := s.now()
	s.rs.Phase, s.rs.FinishedAt = phase, &now
	return s.write(ctx, readyStatus(phase == resource.RestoreSucceeded), reason, message)
}

// fail ends a restore that didn't get as far as the switch: the Volume has
// what it had.
func (s *restoreStep) fail(ctx context.Context, reason, message string) (resource.Volume, bool, error) {
	if s.vol.Status.Claim != "" {
		message += "; the volume keeps the data it had"
	}
	return s.end(ctx, resource.RestoreFailed, reason, message)
}

func (s *restoreStep) queued(ctx context.Context) (resource.Volume, bool, error) {
	r := s.r
	point, err := r.points.Get(ctx, s.rs.RecoveryPoint)
	if errors.Is(err, store.ErrNotFound) {
		return s.fail(ctx, ReasonBackupMissing, "the backup was deleted")
	}
	if err != nil {
		return s.vol, false, err
	}
	place, err := r.place(ctx, s.vol)
	if err != nil {
		return s.vol, false, err
	}
	if place == "" {
		return s.waiting(ctx, ReasonPending, "waiting for the app to be deployed: its storage is made where it runs")
	}
	// A backup that has begun may have its app stopped, so it goes first.
	// Those that haven't wait for this. StartRestore looks for other Jobs,
	// and knows its own.
	all, err := r.points.List(ctx, store.ListOptions{})
	if err != nil {
		return s.vol, false, err
	}
	busy := slices.ContainsFunc(all, func(p resource.RecoveryPoint) bool {
		return (p.Spec.Volume == s.vol.Metadata.ID || p.Spec.Volume == point.Spec.Volume) && underWay(p)
	})
	if busy {
		return s.waiting(ctx, ReasonRestoreWaiting, "waiting for other work on these backups to end")
	}
	access, reason, message, err := r.restores.access.write(ctx, point.Spec.Vault) // a restore locks the repository
	if err != nil {
		return s.vol, false, err
	}
	if reason != "" {
		return s.fail(ctx, reason, message)
	}
	run := RestoreRun{ID: s.rs.ID, VolumeID: s.vol.Metadata.ID, SourceVolume: point.Spec.Volume, Snapshot: point.Status.Snapshot,
		Place: place, Claim: s.rs.Claim, Limit: restoreLimit}
	if run.Nodes, run.OnlyNodes, err = s.nodes(ctx); err != nil {
		return s.vol, false, err
	}
	// Found again by name, so a pass cut short makes no second one.
	if _, err := s.claims.EnsureClaim(ctx, claimFor(s.vol, s.rs.Claim, place), true); err != nil {
		return s.vol, false, fmt.Errorf("make the storage to restore into: %w", err)
	}
	if err := s.runner.StartRestore(ctx, access, run); errors.Is(err, ErrVolumeBusy) {
		return s.waiting(ctx, ReasonRestoreWaiting, "waiting for other work on these backups to end")
	} else if errors.Is(err, ErrBackupRefused) {
		log.Printf("reconcile: restore %s into volume %s: %v", s.rs.ID, s.vol.Metadata.ID, err)
		return s.fail(ctx, ReasonBackupNotStarted, "the platform refused to run the restore")
	} else if err != nil {
		return s.vol, false, err
	}
	now := s.now()
	s.rs.Phase, s.rs.Place, s.rs.StartedAt = resource.RestoreFilling, place, &now
	return s.write(ctx, resource.ConditionUnknown, ReasonRestoring, "the backup is being copied into new storage")
}

// nodes are where the new storage should be: with the app's other volumes,
// which its one pod needs on one machine, or else where the data is now.
// Replicated storage can be used from any machine, so it neither needs a
// place nor gives one.
func (s *restoreStep) nodes(ctx context.Context) (nodes []string, only bool, err error) {
	if s.vol.Spec.Storage.Replicated() {
		return nil, false, nil
	}
	all, err := s.r.volumes.List(ctx, store.ListOptions{OwnerID: s.vol.Spec.Environment})
	if err != nil {
		return nil, false, err
	}
	for _, o := range all {
		c := findCondition(o.Status.Conditions, conditionBound)
		if o.Spec.Component == s.vol.Spec.Component && o.Metadata.ID != s.vol.Metadata.ID && !o.Spec.Storage.Replicated() && len(o.Status.Nodes) > 0 &&
			c != nil && c.Status == resource.ConditionTrue {
			return o.Status.Nodes, true, nil
		}
	}
	return s.vol.Status.Nodes, false, nil
}

func (s *restoreStep) filling(ctx context.Context) (resource.Volume, bool, error) {
	obs, err := s.runner.ObserveRestore(ctx, RestoreRun{ID: s.rs.ID, Place: s.rs.Place})
	if err != nil {
		return s.vol, false, err
	}
	now := s.now()
	switch {
	case !obs.Found:
		return s.fail(ctx, ReasonBackupLost, "the restore's run is gone from the cluster, so how it ended isn't known")
	case !obs.Done && !obs.Begun && now.Sub(*s.rs.StartedAt) > beginWait:
		return s.fail(ctx, ReasonBackupNotStarted, "the platform didn't get the restore running in time")
	case !obs.Done:
		return s.vol, true, nil
	case obs.Reason != "":
		return s.fail(ctx, obs.Reason, obs.Message)
	}
	st, err := s.claims.EnsureClaim(ctx, claimFor(s.vol, s.rs.Claim, s.rs.Place), false)
	if err != nil {
		return s.vol, false, err
	}
	if !st.Exists || !st.Bound {
		return s.fail(ctx, ReasonDataMissing, "the storage the backup was restored into is gone")
	}
	// One write switches the Volume: before it the app has its old data,
	// and after it all of the backup's.
	if old := s.vol.Status.Claim; old != "" {
		s.rs.Replaced = append(s.rs.Replaced, old)
	}
	s.vol.Status.Claim, s.vol.Status.Nodes = s.rs.Claim, st.Nodes
	s.vol.Status.Usage = &resource.VolumeUsage{Bytes: obs.SizeBytes, MeasuredAt: now}
	s.rs.SwitchedAt, s.rs.AppReadyAt = &now, nil
	app := s.vol.Status.AttachedTo
	if app == "" {
		s.rs.AppReadyAt = &now
		return s.end(ctx, resource.RestoreSucceeded, ReasonRestored, "the backup is restored")
	}
	s.rs.Phase = resource.RestoreStarting
	vol, again, err := s.write(ctx, resource.ConditionUnknown, ReasonRestoring, "the files are restored, and the app is being restarted with them")
	if err == nil {
		s.r.restores.enqueue(graph.ResourceRef{Kind: resource.KindDeployment, ID: app})
	}
	return vol, again, err
}

// starting waits for the Deployment's reconciler to see the app serve.
func (s *restoreStep) starting(ctx context.Context) (resource.Volume, bool, error) {
	// The run's copy of the credentials isn't needed while the app starts.
	if _, err := s.runner.RemoveRestores(ctx, s.vol.Metadata.ID); err != nil {
		return s.vol, false, err
	}
	kept := ""
	if len(s.rs.Replaced) > 0 {
		kept = "; the data from before is kept until it is"
	}
	switch {
	case s.rs.AppReadyAt != nil:
		return s.end(ctx, resource.RestoreSucceeded, ReasonRestored, "the app runs with the restored files")
	case s.vol.Status.AttachedTo == "":
		return s.end(ctx, resource.RestoreFailed, ReasonAppNotReady, "the files are restored, and the app was undeployed before it was ready with them"+kept)
	case s.now().Sub(*s.rs.SwitchedAt) > startAgainWait:
		return s.end(ctx, resource.RestoreFailed, ReasonAppNotReady, "the files are restored, but the app isn't ready with them"+kept)
	}
	return s.vol, true, nil
}

// settle removes what an ended restore left: its run, storage it only
// partly filled, and, once the app serves, the storage from before.
func (s *restoreStep) settle(ctx context.Context) (resource.Volume, bool, error) {
	if gone, err := s.runner.RemoveRestores(ctx, s.vol.Metadata.ID); err != nil || !gone {
		return s.vol, true, err
	}
	var drop []string
	if s.rs.SwitchedAt == nil {
		drop = append(drop, s.rs.Claim)
	}
	if s.rs.AppReadyAt != nil {
		drop = append(drop, s.rs.Replaced...)
	}
	for _, name := range drop {
		if name == s.vol.Status.Claim {
			return s.vol, false, fmt.Errorf("volume %s: storage %s is in use, so it isn't removed", s.vol.Metadata.ID, name)
		}
		if gone, err := s.claims.DeleteClaim(ctx, s.vol.Metadata.ID, name); err != nil || !gone {
			return s.vol, true, err
		}
	}
	if s.rs.AppReadyAt != nil {
		s.rs.Replaced = nil
	}
	s.rs.Settled = true
	c := findCondition(s.vol.Status.Conditions, conditionRestored)
	vol, _, err := s.write(ctx, c.Status, c.Reason, c.Message)
	return vol, false, err
}

// noteRestored records that the app serves with what was restored: it's
// ready, and neither its workload nor a pod has the storage from before.
func (r *DeploymentReconciler) noteRestored(ctx context.Context, restored []resource.Volume, obs DeploymentObservation) {
	if !obs.Ready || obs.RolloutPending {
		return
	}
	for _, vol := range restored {
		if slices.ContainsFunc(claimsBefore(vol), func(c string) bool { return !slices.Contains(obs.DetachedClaims, c) }) {
			continue
		}
		now := time.Now().UTC()
		if r.now != nil {
			now = r.now().UTC()
		}
		vol.Status.Restore = vol.Status.Restore.Clone()
		vol.Status.Restore.AppReadyAt = &now
		// Written by someone else meanwhile: the next pass does it.
		if _, err := r.volumes.Update(ctx, vol); err != nil && !errors.Is(err, store.ErrConflict) && !errors.Is(err, store.ErrNotFound) {
			log.Printf("reconcile: volume %s: note that its app is ready: %v", vol.Metadata.ID, err)
		}
	}
}

// RestoreCleanup removes what a restore into a deleted Volume left running,
// and then does the Volume's own clean-up: its storage stays while a pod
// uses it.
func RestoreCleanup(provider BackupProvider, volume CleanupFunc) CleanupFunc {
	return func(ctx context.Context, ref resource.ApprovalRef) error {
		if runner, ok := provider.(RestoreRunner); ok {
			if gone, err := runner.RemoveRestores(ctx, ref.ID); err != nil {
				return err
			} else if !gone {
				return RequeueAfter{}
			}
		}
		return volume(ctx, ref)
	}
}

// restoreWrite is a restore Approval's: the restore on its Volume. The
// Volume's version moves with every backup, so the reviewed one isn't
// compared.
func (r *ApprovalReconciler) restoreWrite(ctx context.Context, a resource.Approval) (txWrite, string, error) {
	if r.nodes.Volumes == nil || r.nodes.Points == nil {
		return nil, "", notNow(ReasonNotExecuted, "this server can't restore backups")
	}
	vol, err := r.nodes.Volumes.Get(ctx, a.Spec.Action.Target.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, "", notNow(ReasonStaleTarget, "the Volume is gone")
	}
	if err != nil {
		return nil, "", err
	}
	point, err := r.nodes.Points.Get(ctx, a.Spec.Action.RecoveryPoint)
	if errors.Is(err, store.ErrNotFound) {
		return nil, "", notNow(ReasonStaleTarget, "the backup is gone")
	}
	if err != nil {
		return nil, "", err
	}
	if err := CheckRestore(vol, point); err != nil {
		return nil, "", notNow(ReasonRefused, "%s", err.Error())
	}
	BeginRestore(&vol, point, a.Metadata.ID, a.Status.RequestedBy, r.now())
	write := func(ctx context.Context, tx store.Tx) error {
		_, err := r.nodes.Volumes.UpdateIn(ctx, tx, vol)
		return err
	}
	return write, "backup " + point.Metadata.Name + " is restored into the volume next", nil
}

// restoreOutcome is how the restore an Approval allowed ended.
func (r *ApprovalReconciler) restoreOutcome(ctx context.Context, a resource.Approval) (resource.ConditionStatus, string, string, error) {
	vol, err := r.nodes.Volumes.Get(ctx, a.Spec.Action.Target.ID)
	if errors.Is(err, store.ErrNotFound) {
		return resource.ConditionFalse, ReasonNotReached, "the Volume is gone", nil
	}
	if err != nil {
		return "", "", "", err
	}
	rs, message := vol.Status.Restore, ""
	if c := findCondition(vol.Status.Conditions, conditionRestored); c != nil {
		message = c.Message
	}
	switch {
	case rs == nil || rs.Approval != a.Metadata.ID:
		return resource.ConditionFalse, ReasonNotReached, "another restore took its place", nil
	case rs.Phase == resource.RestoreSucceeded:
		return resource.ConditionTrue, ReasonReached, message, nil
	case rs.Phase == resource.RestoreFailed:
		return resource.ConditionFalse, ReasonNotReached, "not restored: " + message, nil
	}
	return resource.ConditionFalse, ReasonWaiting, "the restore is " + strings.ToLower(string(cmp.Or(rs.Phase, resource.RestoreQueued))), nil
}
