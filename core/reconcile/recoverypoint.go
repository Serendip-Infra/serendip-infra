package reconcile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"reflect"
	"slices"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

const (
	// liveBackupLimit ends a backup that stopped nothing.
	liveBackupLimit = 6 * time.Hour
	// startAgainWait is how long a backup waits to see the app it stopped
	// serve again. After it, the Deployment's own condition says why not.
	startAgainWait = 10 * time.Minute
	// beginWait is how long a run may take to get going, its image's first
	// download included, before the backup gives up on it.
	beginWait = 5 * time.Minute
	// ReasonWaitingForBackup: another backup of the Volume is running.
	ReasonWaitingForBackup = "WaitingForTurn"
	ReasonNothingToBackUp  = "NothingToBackUp"
	ReasonVaultNotReady    = "VaultNotReady"
	ReasonStopTimedOut     = "StopTimedOut"
)

// RecoveryPointStores are what a backup reads and writes.
type RecoveryPointStores struct {
	Points       TxStore[resource.RecoveryPointSpec, resource.RecoveryPointStatus]
	Deployments  TxStore[resource.DeploymentSpec, resource.DeploymentStatus]
	Approvals    store.TxCreator[resource.ApprovalSpec, resource.ApprovalStatus]
	Atomic       store.Atomic
	Volumes      store.Store[resource.VolumeSpec, resource.VolumeStatus]
	Vaults       store.Store[resource.BackupVaultSpec, resource.BackupVaultStatus]
	Components   store.Store[resource.ComponentSpec, resource.ComponentStatus]
	Environments store.Store[resource.EnvironmentSpec, resource.EnvironmentStatus]
	Applications store.Store[resource.ApplicationSpec, resource.ApplicationStatus]
	Projects     store.Store[resource.ProjectSpec, resource.ProjectStatus]
	Secrets      store.Store[resource.SecretSpec, resource.SecretStatus]
}

// RecoveryPointReconciler runs each backup once: it stops the app if the
// backup asks for that, copies the Volume and records the result. It never
// starts the app again: the Deployment's reconciler does, as soon as the
// backup has ended, so that doesn't depend on this one.
type RecoveryPointReconciler struct {
	RecoveryPointStores
	read     SecretStrings
	provider BackupProvider
	platform DeploymentProvider
	enqueue  func(graph.ResourceRef)
	now      func() time.Time
}

func NewRecoveryPointReconciler(s RecoveryPointStores, read SecretStrings, provider BackupProvider, platform DeploymentProvider,
	enqueue func(graph.ResourceRef), now func() time.Time) *RecoveryPointReconciler {
	return &RecoveryPointReconciler{RecoveryPointStores: s, read: read, provider: provider, platform: platform, enqueue: enqueue, now: now}
}

var _ Reconciler = (*RecoveryPointReconciler)(nil)

func (r *RecoveryPointReconciler) Reconcile(ctx context.Context, ref graph.ResourceRef) error {
	p, err := r.Points.Get(ctx, ref.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil // what it left goes with the approval's clean-up
	}
	if err != nil || p.Status.Settled {
		return err
	}
	runner, ok := r.provider.(BackupRunner)
	stopper, can := r.platform.(AppStopper)
	placer, places := r.platform.(VolumePlacer)
	if !ok || !can || !places {
		p.Status.Settled = true // nothing was started that needs removing
		return r.fail(ctx, p, ReasonVolumesUnsupported, "this install can't run backups")
	}
	b := backup{r: r, p: p, runner: runner, stopper: stopper, placer: placer}
	switch p.Status.Phase {
	case resource.RecoveryPointStopping:
		err = b.stopping(ctx)
	case resource.RecoveryPointRunning:
		err = b.running(ctx)
	case resource.RecoveryPointSucceeded, resource.RecoveryPointFailed:
		err = b.settle(ctx)
	default:
		err = b.queued(ctx)
	}
	if errors.Is(err, ErrProviderNotReady) {
		return RequeueAfter{}
	}
	return err
}

// backup is one pass over one RecoveryPoint.
type backup struct {
	r       *RecoveryPointReconciler
	p       resource.RecoveryPoint
	runner  BackupRunner
	stopper AppStopper
	placer  VolumePlacer
}

func (b *backup) app() (resource.Component, resource.Environment) {
	return resource.Component{Metadata: resource.Metadata{ID: b.p.Spec.Component}}, resource.Environment{Metadata: resource.Metadata{ID: b.p.Spec.Environment}}
}

// waiting records why a backup hasn't started, and looks again later.
func (b *backup) waiting(ctx context.Context, reason, message string) error {
	c := resource.Condition{Type: conditionReady, Status: resource.ConditionFalse, Reason: reason, Message: message, LastTransitionTime: b.r.now()}
	if !conditionUnchanged(b.p.Status.Conditions, c) {
		b.p.Status.Conditions = upsertCondition(slices.Clone(b.p.Status.Conditions), c)
		if _, err := b.r.Points.Update(ctx, b.p); err != nil {
			return err
		}
	}
	return RequeueAfter{}
}

// fail ends a backup without a good copy.
func (r *RecoveryPointReconciler) fail(ctx context.Context, p resource.RecoveryPoint, reason, message string) error {
	return r.end(ctx, p, resource.RecoveryPointFailed, reason, message)
}

// end writes the final phase, which is what lets the app start again.
func (r *RecoveryPointReconciler) end(ctx context.Context, p resource.RecoveryPoint, phase resource.RecoveryPointPhase, reason, message string) error {
	now := r.now().UTC()
	p.Status.Phase, p.Status.FinishedAt = phase, &now
	p.Status.Conditions = upsertCondition(slices.Clone(p.Status.Conditions), resource.Condition{Type: conditionReady,
		Status: readyStatus(phase == resource.RecoveryPointSucceeded), Reason: reason, Message: message, LastTransitionTime: now})
	if _, err := r.Points.Update(ctx, p); err != nil {
		return err
	}
	if p.Status.StoppedDeployment != "" {
		r.enqueue(graph.ResourceRef{Kind: resource.KindDeployment, ID: p.Status.StoppedDeployment})
	}
	r.enqueue(graph.ResourceRef{Kind: resource.KindVolume, ID: p.Spec.Volume}) // its BackedUp Condition
	if p.Spec.Policy != "" {
		r.enqueue(graph.ResourceRef{Kind: resource.KindBackupPolicy, ID: p.Spec.Policy})
	}
	return RequeueAfter{}
}

// queued checks everything that can be checked while the app still runs,
// then stops it or starts the copy.
func (b *backup) queued(ctx context.Context) error {
	r, p := b.r, b.p
	all, err := r.Points.List(ctx, store.ListOptions{Kind: resource.KindRecoveryPoint})
	if err != nil {
		return err
	}
	for _, o := range all {
		if o.Spec.Volume != p.Spec.Volume || o.Status.Settled || o.Metadata.ID == p.Metadata.ID {
			continue
		}
		// One that has begun goes first, then the oldest: IDs sort by time.
		begun := o.Status.Phase != "" && o.Status.Phase != resource.RecoveryPointQueued
		if begun || o.Metadata.ID < p.Metadata.ID {
			return b.waiting(ctx, ReasonWaitingForBackup, "waiting for another backup of this volume to end")
		}
	}
	// Asked before the app is stopped, so it isn't down while an old backup
	// is deleted.
	if busy, err := b.runner.VolumeBusy(ctx, p.Spec.Volume); err != nil {
		return err
	} else if busy {
		return b.waiting(ctx, ReasonWaitingForBackup, "waiting for other work on this volume's backups to end")
	}
	run, vol, err := b.run(ctx)
	if err != nil {
		return err
	}
	if vol.Status.Restore.Active() {
		return b.waiting(ctx, ReasonWaitingForBackup, "waiting for a restore into this volume to end")
	}
	if run.Claim == "" {
		return r.fail(ctx, p, ReasonNothingToBackUp, "the volume has no storage yet, or its data is missing")
	}
	access, reason, message, err := b.r.access().read(ctx, p.Spec.Vault)
	if err != nil {
		return err
	}
	if reason == "" {
		// Now, not from the vault's last check: the app may be about to
		// stop for this.
		cctx, cancel := context.WithTimeout(ctx, vaultCheckTimeout)
		err := r.provider.CheckVault(cctx, access)
		cancel()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if ve, ok := errors.AsType[*VaultError](err); ok {
			reason, message = ve.Reason, ve.Message
		} else if err != nil {
			return fmt.Errorf("check the vault before a backup: %w", err)
		}
	}
	if reason != "" {
		return r.fail(ctx, p, reason, message)
	}
	now := r.now().UTC()
	if p.Spec.Consistency != resource.BackupStop || vol.Status.AttachedTo == "" {
		return b.start(ctx, p, run, liveBackupLimit)
	}
	comp, env, err := b.owners(ctx)
	if err != nil {
		return err
	}
	st, err := b.stopper.AppState(ctx, comp, env)
	if err != nil {
		return err
	}
	if st.Stopped {
		return b.start(ctx, p, run, liveBackupLimit) // a person scaled it to 0
	}
	d, err := r.Deployments.Get(ctx, vol.Status.AttachedTo)
	if errors.Is(err, store.ErrNotFound) {
		return RequeueAfter{} // just undeployed
	}
	if err != nil {
		return err
	}
	if d.Status.Stop != nil {
		return b.waiting(ctx, ReasonWaitingForBackup, "waiting for the app to start after another backup")
	}
	// The stop, the Approval it's made under and the backup's phase are
	// written together, before anything is stopped.
	a := stopApproval(p, d, env, now)
	d.Status.Stop = &resource.DeploymentStop{RecoveryPoint: p.Metadata.ID, Approval: a.Metadata.ID, Since: now, Deadline: now.Add(resource.MaxBackupStop)}
	p.Status.Phase, p.Status.StopApproval, p.Status.StoppedDeployment, p.Status.StoppedAt = resource.RecoveryPointStopping, a.Metadata.ID, d.Metadata.ID, &now
	return r.Atomic.Atomically(ctx, func(tx store.Tx) error {
		if _, err := r.Approvals.CreateIn(ctx, tx, a); err != nil {
			return err
		}
		if _, err := r.Deployments.UpdateIn(ctx, tx, d); err != nil {
			return err
		}
		_, err := r.Points.UpdateIn(ctx, tx, p)
		return err
	})
}

// stopApproval is the record of the stop, decided by policy when the
// backup was asked for (constitution 5).
func stopApproval(p resource.RecoveryPoint, d resource.Deployment, env resource.Environment, now time.Time) resource.Approval {
	by := resource.ApprovalActor{Actor: ActorName}
	if p.Status.RequestedBy != nil {
		by = *p.Status.RequestedBy
	}
	a := resource.Approval{
		Metadata: resource.Metadata{ID: id.New(), Kind: resource.KindApproval, Name: "stop Deployment/" + d.Metadata.Name + " for a backup"},
		Spec: resource.ApprovalSpec{
			Action: resource.ApprovalAction{Verb: resource.ApprovalVerbStop, Target: resource.Scope{Kind: resource.KindDeployment, ID: d.Metadata.ID}},
			Reason: stopReason(p),
		},
		Status: resource.ApprovalStatus{
			Phase: resource.ApprovalExecuted, RequestedBy: by, RequestedAt: now, RequestDecision: p.Status.StopDecision,
			TargetName: d.Metadata.Name, TargetVersion: d.Metadata.ResourceVersion,
			OwnerChain: []resource.Scope{{Kind: resource.KindEnvironment, ID: env.Metadata.ID}},
			Decision:   &resource.ApprovalDecision{ByPolicy: true, At: now, Evidence: p.Status.StopDecision},
			ExecutedAt: now, Settled: true,
		},
	}
	if project := ownerOf(env.Metadata, resource.KindProject); project != "" {
		a.Status.OwnerChain = append(a.Status.OwnerChain, resource.Scope{Kind: resource.KindProject, ID: project})
	}
	for _, c := range []resource.Condition{
		{Type: resource.ApprovalConditionDecided, Reason: "ApprovedByPolicy", Message: "the backup's requester may stop the app"},
		{Type: resource.ApprovalConditionExecuted, Reason: ReasonDesiredStateWritten, Message: "the app is stopped next, and starts again by itself when the backup ends"},
	} {
		c.Status, c.LastTransitionTime = resource.ConditionTrue, now
		a.Status.Conditions = append(a.Status.Conditions, c)
	}
	return a
}

func stopReason(p resource.RecoveryPoint) string {
	s := "backup " + p.Metadata.Name + " stops the app while its files are copied"
	if p.Spec.Policy != "" {
		s += "; BackupPolicy " + p.Spec.Policy + " made it"
	}
	return s
}

// owners are the backup's Component and Environment; IDs alone when they're
// gone.
func (b *backup) owners(ctx context.Context) (resource.Component, resource.Environment, error) {
	comp, env := b.app()
	if c, err := b.r.Components.Get(ctx, comp.Metadata.ID); err == nil {
		comp = c
	} else if !errors.Is(err, store.ErrNotFound) {
		return comp, env, err
	}
	if e, err := b.r.Environments.Get(ctx, env.Metadata.ID); err == nil {
		env = e
	} else if !errors.Is(err, store.ErrNotFound) {
		return comp, env, err
	}
	return comp, env, nil
}

// run is where the Volume's storage is now. Claim is empty when there's
// nothing to copy.
func (b *backup) run(ctx context.Context) (BackupRun, resource.Volume, error) {
	run := BackupRun{ID: b.p.Metadata.ID, VolumeID: b.p.Spec.Volume}
	vol, err := b.r.Volumes.Get(ctx, b.p.Spec.Volume)
	if errors.Is(err, store.ErrNotFound) {
		return run, vol, nil
	}
	if err != nil {
		return run, vol, err
	}
	if c := findCondition(vol.Status.Conditions, conditionBound); vol.Status.Claim == "" || c == nil ||
		c.Reason == ReasonDataMissing || c.Reason == ReasonWaitingForFirstUse {
		return run, vol, nil
	}
	comp, env, err := b.owners(ctx)
	if err != nil {
		return run, vol, err
	}
	if len(comp.Metadata.OwnerRefs) == 0 {
		return run, vol, nil // its Component is gone, and the Volume is going
	}
	if run.Place, err = b.placer.VolumePlace(ctx, comp, env); err != nil || run.Place == "" {
		return run, vol, err
	}
	run.Claim = vol.Status.Claim
	return run, vol, nil
}

// VaultAccess reads what reaching a vault takes.
type VaultAccess struct {
	Vaults  store.Store[resource.BackupVaultSpec, resource.BackupVaultStatus]
	Secrets store.Store[resource.SecretSpec, resource.SecretStatus]
	Read    SecretStrings
}

func (r *RecoveryPointReconciler) access() VaultAccess {
	return VaultAccess{Vaults: r.Vaults, Secrets: r.Secrets, Read: r.read}
}

// read answers the access to one vault. reason says why it can't be used.
func (r VaultAccess) read(ctx context.Context, vaultID string) (a BackupAccess, reason, message string, err error) {
	v, err := r.Vaults.Get(ctx, vaultID)
	if errors.Is(err, store.ErrNotFound) {
		return a, ReasonVaultNotReady, "the backup vault is gone", nil
	}
	if err != nil {
		return a, "", "", err
	}
	if !v.Status.KeyConfirmed || v.Spec.EncryptionKeySecretID == "" {
		return a, ReasonVaultNotReady, "nobody has confirmed they saved the vault's encryption key, and without it a backup can't be restored", nil
	}
	s := v.Spec
	a = BackupAccess{VaultID: v.Metadata.ID, Endpoint: s.Endpoint, Bucket: s.Bucket, Prefix: s.Prefix, Region: s.Region, CACertificate: s.CACertificate}
	for _, f := range []struct {
		field, id string
		to        *string
	}{{"accessKeySecretId", s.AccessKeySecretID, &a.AccessKey}, {"secretKeySecretId", s.SecretKeySecretID, &a.SecretKey}, {"encryptionKeySecretId", s.EncryptionKeySecretID, &a.EncryptionKey}} {
		value, rerr := r.Read(ctx, f.id)
		if errors.Is(rerr, ErrProviderNotReady) {
			return a, "", "", rerr
		}
		if rerr != nil || value == "" {
			log.Printf("reconcile: backup vault %s: read its %s: %v", vaultID, f.field, rerr)
			return a, ReasonSecretUnreadable, "the vault's " + f.field + ": the Secret has no value that can be read", nil
		}
		*f.to = value
	}
	// A value changed moments ago, before the vault's own reconcile noticed.
	key, err := r.keyWritten(ctx, s.EncryptionKeySecretID)
	if err != nil {
		return a, "", "", err
	}
	if c := v.Status.KeyConfirmation; c == nil || writtenAt(c.ValueWrittenAt) != key {
		return a, ReasonVaultNotReady, "the vault's encryption key changed since it was confirmed; confirm it again", nil
	}
	return a, "", "", nil
}

// start starts the copy and records that it runs. The run is found by the
// backup's ID, so a pass that's cut short before the write starts no second
// one.
func (b *backup) start(ctx context.Context, p resource.RecoveryPoint, run BackupRun, limit time.Duration) error {
	access, reason, message, err := b.r.access().read(ctx, p.Spec.Vault)
	if err != nil {
		return err
	}
	if reason != "" {
		return b.r.fail(ctx, p, reason, message)
	}
	if run.About, err = b.about(ctx); err != nil {
		return err
	}
	run.Limit = limit
	if err := b.runner.StartBackup(ctx, access, run); errors.Is(err, ErrVolumeBusy) {
		return RequeueAfter{}
	} else if errors.Is(err, ErrBackupRefused) {
		log.Printf("reconcile: backup %s: %v", p.Metadata.ID, err)
		return b.r.fail(ctx, p, ReasonBackupNotStarted, "the platform refused to run the backup")
	} else if err != nil {
		return err
	}
	now := b.r.now().UTC()
	p.Status.Phase, p.Status.Place, p.Status.StartedAt = resource.RecoveryPointRunning, run.Place, &now
	p.Status.Source = &run.About.BackupSource
	_, err = b.r.Points.Update(ctx, p)
	return err
}

// about is what the vault keeps with the backup, so it still says what it's
// of when this Serendip is gone. A name that can't be found is left out.
func (b *backup) about(ctx context.Context) (resource.BackupAbout, error) {
	s := b.p.Spec
	a := resource.BackupAbout{Name: b.p.Metadata.Name, Consistency: s.Consistency, ComponentID: s.Component, EnvironmentID: s.Environment,
		BackupSource: resource.BackupSource{Volume: s.VolumeName}}
	comp, env, err := b.owners(ctx)
	if err != nil {
		return a, err
	}
	a.Component, a.Environment = comp.Metadata.Name, env.Metadata.Name
	for _, v := range comp.Spec.Volumes {
		if v.Name == s.VolumeName {
			a.MountPath = v.MountPath
		}
	}
	app, err := b.r.Applications.Get(ctx, ownerOf(comp.Metadata, resource.KindApplication))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return a, err
	}
	a.Application = app.Metadata.Name
	project, err := b.r.Projects.Get(ctx, ownerOf(b.p.Metadata, resource.KindProject))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return a, err
	}
	a.Project = project.Metadata.Name
	vol, err := b.r.Volumes.Get(ctx, s.Volume)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return a, err
	}
	a.VolumeSizeBytes = vol.Spec.SizeBytes
	return a, nil
}

// stopped is the Deployment this backup may keep stopped, if it still may.
func (b *backup) stopped(ctx context.Context) (resource.Deployment, bool, error) {
	d, err := b.r.Deployments.Get(ctx, b.p.Status.StoppedDeployment)
	if errors.Is(err, store.ErrNotFound) {
		return d, false, nil
	}
	if err != nil {
		return d, false, err
	}
	s := d.Status.Stop
	return d, s != nil && s.RecoveryPoint == b.p.Metadata.ID && s.Holds(b.p.Status.Phase, b.r.now()), nil
}

func (b *backup) stopping(ctx context.Context) error {
	d, may, err := b.stopped(ctx)
	if err != nil {
		return err
	}
	if !may {
		return b.r.fail(ctx, b.p, ReasonStopTimedOut, "the app was undeployed, or didn't stop in time, so nothing was copied")
	}
	comp, env, err := b.owners(ctx)
	if err != nil {
		return err
	}
	if err := b.stopper.StopApp(ctx, comp, env); err != nil {
		return err
	}
	st, err := b.stopper.AppState(ctx, comp, env)
	if err != nil {
		return err
	}
	if !st.Stopped {
		return RequeueAfter{}
	}
	run, _, err := b.run(ctx)
	if err != nil {
		return err
	}
	if run.Claim == "" {
		return b.r.fail(ctx, b.p, ReasonNothingToBackUp, "the volume was deleted, or its data is missing")
	}
	return b.start(ctx, b.p, run, d.Status.Stop.Deadline.Sub(b.r.now()))
}

// quiet reports whether nothing could write during the copy: asked when
// it's over, since a person can undeploy or deploy meanwhile.
func (b *backup) quiet(ctx context.Context) (bool, error) {
	if b.p.Spec.Consistency != resource.BackupStop {
		return false, nil
	}
	if b.p.Status.Consistent != nil {
		return false, nil // the app was seen running during the copy
	}
	if b.p.Status.StoppedDeployment != "" {
		if _, may, err := b.stopped(ctx); err != nil || !may {
			return false, err
		}
	}
	comp, env, err := b.owners(ctx)
	if err != nil {
		return false, err
	}
	st, err := b.stopper.AppState(ctx, comp, env)
	return st.Stopped, err
}

func (b *backup) running(ctx context.Context) error {
	r, p := b.r, b.p
	obs, err := b.runner.ObserveBackup(ctx, BackupRun{ID: p.Metadata.ID, VolumeID: p.Spec.Volume, Place: p.Status.Place})
	if err != nil {
		return err
	}
	if !obs.Found {
		return r.fail(ctx, p, ReasonBackupLost, "the backup's run is gone from the cluster, so how it ended isn't known")
	}
	if !obs.Done {
		if p.Status.StoppedDeployment != "" {
			if _, may, err := b.stopped(ctx); err != nil {
				return err
			} else if !may {
				return r.fail(ctx, p, ReasonBackupTimedOut, "the app was started again before the copy ended, so the backup was abandoned")
			}
		}
		if !obs.Begun && r.now().Sub(*p.Status.StartedAt) > beginWait {
			return r.fail(ctx, p, ReasonBackupNotStarted, "the platform didn't get the backup running in time")
		}
		// An app a person had stopped isn't held, so they may start it, and
		// even stop it again, during the copy.
		if p.Spec.Consistency == resource.BackupStop && p.Status.StoppedDeployment == "" && p.Status.Consistent == nil {
			if quiet, err := b.quiet(ctx); err != nil {
				return err
			} else if !quiet {
				p.Status.Consistent = &quiet
				if _, err := r.Points.Update(ctx, p); err != nil {
					return err
				}
			}
		}
		return RequeueAfter{}
	}
	if obs.Reason != "" {
		return r.fail(ctx, p, obs.Reason, obs.Message)
	}
	quiet, err := b.quiet(ctx)
	if err != nil {
		return err
	}
	p.Status.Consistent = &quiet
	p.Status.Snapshot, p.Status.SizeBytes, p.Status.Files, p.Status.AddedBytes = obs.Snapshot, obs.SizeBytes, obs.Files, obs.AddedBytes
	if err := r.noteBackup(ctx, p); err != nil {
		return err
	}
	message := "nothing wrote to the volume during the copy"
	if !quiet {
		message = "the app could write during the copy, so the backup may be inconsistent"
	}
	return r.end(ctx, p, resource.RecoveryPointSucceeded, ReasonBackedUp, message)
}

// noteBackup puts a good backup on its Volume: when the copy began, and the
// space the files took.
func (r *RecoveryPointReconciler) noteBackup(ctx context.Context, p resource.RecoveryPoint) error {
	vol, err := r.Volumes.Get(ctx, p.Spec.Volume)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	next := vol.Status
	if next.LastBackup == nil || next.LastBackup.Before(*p.Status.StartedAt) {
		next.LastBackup = p.Status.StartedAt
		next.Usage = &resource.VolumeUsage{Bytes: p.Status.SizeBytes, MeasuredAt: *p.Status.StartedAt}
	}
	if reflect.DeepEqual(next, vol.Status) {
		return nil
	}
	vol.Status = next
	_, err = r.Volumes.Update(ctx, vol)
	return err
}

// settle removes what an ended backup left on the platform, and records
// when the app it stopped served again.
func (b *backup) settle(ctx context.Context) error {
	gone, err := b.runner.RemoveBackup(ctx, b.p.Metadata.ID)
	if err != nil {
		return err
	}
	p := b.p
	if p.Status.StoppedAt != nil && p.Status.StartedAgainAt == nil {
		d, err := b.r.Deployments.Get(ctx, p.Status.StoppedDeployment)
		switch {
		case errors.Is(err, store.ErrNotFound): // undeployed: it stays down
		case err != nil:
			return err
		case d.Status.Stop != nil && d.Status.Stop.RecoveryPoint == p.Metadata.ID:
			return RequeueAfter{} // the Deployment's reconciler starts it
		default:
			comp, env, err := b.owners(ctx)
			if err != nil {
				return err
			}
			st, err := b.stopper.AppState(ctx, comp, env)
			if err != nil {
				return err
			}
			now := b.r.now().UTC()
			if st.Ready {
				p.Status.StartedAgainAt = &now
			} else if now.Sub(*p.Status.FinishedAt) < startAgainWait {
				return RequeueAfter{}
			}
		}
	}
	if !gone {
		return RequeueAfter{}
	}
	p.Status.Settled = true
	_, err = b.r.Points.Update(ctx, p)
	return err
}

// BackupCleanup removes what a deleted RecoveryPoint's run left on the
// platform.
func BackupCleanup(provider BackupProvider) CleanupFunc {
	return func(ctx context.Context, ref resource.ApprovalRef) error {
		runner, ok := provider.(BackupRunner)
		if !ok {
			return nil
		}
		gone, err := runner.RemoveBackup(ctx, ref.ID)
		if err == nil && !gone {
			err = fmt.Errorf("backup %s is still being stopped", ref.ID)
		}
		return err
	}
}

// BackupForget deletes a backup from its vault once its record was deleted
// on purpose: by a person, or by retention. A record that went with its
// Project is BackupCleanup's, and leaves the backup in the vault (spec 032
// item 12).
func BackupForget(access VaultAccess, points store.Store[resource.RecoveryPointSpec, resource.RecoveryPointStatus], provider BackupProvider) CleanupFunc {
	stop := BackupCleanup(provider)
	return func(ctx context.Context, ref resource.ApprovalRef) error {
		runner, ok := provider.(BackupRunner)
		if !ok {
			return nil // it never made one
		}
		if err := stop(ctx, ref); err != nil {
			return err
		}
		var spec resource.RecoveryPointSpec
		if err := json.Unmarshal(ref.LastSpec, &spec); err != nil {
			return fmt.Errorf("read where backup %s is: %w", ref.ID, err)
		}
		// One that's under way may have stopped its app already, and would
		// wait for this with the app down.
		others, err := volumePoints(ctx, points, spec.Volume)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(others, underWay) {
			return RequeueAfter{}
		}
		if _, err := access.Vaults.Get(ctx, spec.Vault); errors.Is(err, store.ErrNotFound) {
			// The vault's delete waits a day for this one.
			log.Printf("reconcile: backup %s: its vault is gone, so nothing was deleted there", ref.ID)
			return nil
		}
		a, reason, message, err := access.read(ctx, spec.Vault)
		if err != nil {
			return err
		}
		if reason != "" {
			return fmt.Errorf("delete backup %s from its vault: %s: %s", ref.ID, reason, message)
		}
		done, err := runner.ForgetBackup(ctx, a, spec.Volume, ref.ID)
		if err == nil && !done {
			return RequeueAfter{}
		}
		return err
	}
}

// keyWritten is when the encryption key's Secret was last written.
func (r VaultAccess) keyWritten(ctx context.Context, secretID string) (string, error) {
	sec, err := r.Secrets.Get(ctx, secretID)
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	return writtenAt(sec.Status.LastSyncedAt), err
}
