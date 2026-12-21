package reconcile

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

const (
	// platformBackupLimit ends a platform backup, from its first Job to its
	// last upload.
	platformBackupLimit = 2 * time.Hour
	// platformPoll is how often a backup looks at what it waits for. The
	// services are down meanwhile, so it's short.
	platformPoll = 250 * time.Millisecond
	// platformErrorsFor is how long a look may keep failing before the
	// backup gives up.
	platformErrorsFor = 2 * time.Minute
	// startLimit bounds the request that starts the services again.
	startLimit = 10 * time.Second
	// forgetFor is how long Serendip tries to delete what a failed backup
	// left in the vault. It's never listed, so what stays costs only space.
	forgetFor = 7 * 24 * time.Hour

	// StoreFile and ManifestFile are the host part's store and manifest.
	StoreFile    = "store.db"
	ManifestFile = "manifest.json"
	// ReleasesFile holds the apps' releases, a JSON list of
	// resource.SavedRelease, from format 2.
	ReleasesFile = "releases.json"
)

// servingWait is how long a backup waits for the services before it
// uploads anyway. What it copied is good either way.
var servingWait = 2 * time.Minute

const (
	// ReasonKitNotSaved: nobody confirmed a recovery kit for the vault.
	ReasonKitNotSaved = "RecoveryKitNotSaved"
	// ReasonVaultHeldByAnother: another install makes its platform backups
	// in the vault, and this one never did.
	ReasonVaultHeldByAnother = "VaultHeldByAnother"
	// ReasonTakenOver: an install restored from this one's backup has the
	// vault now.
	ReasonTakenOver = "TakenOver"
	// ReasonServicesNotStarted: the cluster didn't take the request to start
	// the services again.
	ReasonServicesNotStarted = "ServicesNotStarted"
	// ReasonInterrupted: Serendip stopped during the backup.
	ReasonInterrupted = "Interrupted"
)

// PlatformManifest says what a platform backup holds. It's a file of the
// host part, so a restore can check every file it brings back.
type PlatformManifest struct {
	RecoveryPoint string                    `json:"recoveryPoint"`
	Install       string                    `json:"install"`
	CopiedAt      time.Time                 `json:"copiedAt"`
	Versions      resource.PlatformVersions `json:"versions"`
	// Snapshots and Files are the services' parts. Host are the host
	// part's own files, without the manifest.
	Snapshots map[resource.PlatformPart]string        `json:"snapshots"`
	Files     map[resource.PlatformPart]PlatformFiles `json:"files"`
	Host      PlatformFiles                           `json:"host"`
}

// StoreCopy is a copy of the store on this machine.
type StoreCopy struct {
	File   PlatformFile
	Schema int
	// Counts are how many of each kind of resource the store holds.
	Counts map[string]int
}

// PlatformHost is what a platform backup takes from the machine Serendip
// runs on.
type PlatformHost interface {
	// PrivateFiles are the keys, passwords and settings a restore needs, by
	// file name.
	PrivateFiles(ctx context.Context) (map[string][]byte, error)
	// CopyStore copies the store for the backup id.
	CopyStore(ctx context.Context, id string) (StoreCopy, error)
	RemoveStoreCopy(id string) error
}

// VaultMarks is what this install knows of its vaults' owner marks, and its
// own ID. SaveMark records the change in the audit log.
type VaultMarks interface {
	Install(ctx context.Context) (string, error)
	Mark(ctx context.Context, vaultID, location string) (*resource.VaultMark, error)
	SaveMark(ctx context.Context, vaultID string, m resource.VaultMark) error
}

// PlatformBackupDeps are what a platform backup reads and writes.
type PlatformBackupDeps struct {
	Points    TxStore[resource.PlatformRecoveryPointSpec, resource.PlatformRecoveryPointStatus]
	Policies  store.Store[resource.PlatformBackupPolicySpec, resource.PlatformBackupPolicyStatus]
	Approvals store.TxCreator[resource.ApprovalSpec, resource.ApprovalStatus]
	Atomic    store.Atomic
	Vaults    VaultAccess
	Marks     VaultMarks
	Provider  BackupProvider
	// Keepers answers the services to copy, by part. One whose provider
	// isn't a StateKeeper is left out. ErrProviderNotReady while one is
	// still being set up.
	Keepers func() (map[resource.PlatformPart]StateKeeper, error)
	Host    PlatformHost
	// Releases answers every Component's releases on the application
	// platform (spec 038 plan decision 13). Nil saves none.
	Releases func(context.Context) ([]resource.SavedRelease, error)
	// Unsettled answers the Approvals whose clean-up isn't done. A backup
	// doesn't start while one deletes a platform backup from a vault. Nil
	// is none.
	Unsettled func(context.Context) ([]resource.Approval, error)
	Enqueue   func(graph.ResourceRef)
	Now       func() time.Time
}

// PlatformRecoveryPointReconciler makes each platform backup once (spec 038
// plan decisions 1, 2 and 4).
//
// From the stop to the last upload the work is one goroutine, not a
// reconcile: a reconcile ends after 10 s, and waiting for the next one
// would lengthen the outage. A backup found in those phases with no
// goroutine was cut short by a restart, and fails. settle then starts the
// services, whatever became of the backup.
type PlatformRecoveryPointReconciler struct {
	PlatformBackupDeps

	mu     sync.Mutex
	closed bool
	stop   context.CancelFunc // ends the running work
	doing  string             // its backup's ID, "" for none
	work   sync.WaitGroup
}

func NewPlatformRecoveryPointReconciler(d PlatformBackupDeps) *PlatformRecoveryPointReconciler {
	return &PlatformRecoveryPointReconciler{PlatformBackupDeps: d}
}

var _ Reconciler = (*PlatformRecoveryPointReconciler)(nil)

func (r *PlatformRecoveryPointReconciler) Reconcile(ctx context.Context, ref graph.ResourceRef) error {
	// Asked before the read: work that ended has written its result.
	if r.working() == ref.ID {
		return RequeueAfter{}
	}
	p, err := r.Points.Get(ctx, ref.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil || p.Status.Settled {
		return err
	}
	b := platformBackup{r: r, p: p}
	var ok bool
	if b.runner, ok = r.Provider.(PlatformBackupRunner); !ok {
		p.Status.Settled = true
		b.p = p
		return b.fail(ctx, ReasonPartUnsupported, "this install's backup provider can't back the platform up")
	}
	switch p.Status.Phase {
	case resource.PlatformBackupPreparing:
		err = b.preparing(ctx)
	case resource.PlatformBackupCopying, resource.PlatformBackupUploading:
		if p.Status.Whole() == nil { // only its end wasn't written
			err = b.succeed(ctx)
		} else {
			err = b.fail(ctx, ReasonInterrupted, "the backup was cut short: Serendip stopped, or its log says why")
		}
	case resource.PlatformBackupSucceeded, resource.PlatformBackupFailed:
		err = b.settle(ctx)
	default:
		err = b.queued(ctx)
	}
	if errors.Is(err, ErrProviderNotReady) {
		return RequeueAfter{}
	}
	return err
}

func (r *PlatformRecoveryPointReconciler) working() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.doing
}

// Close ends the work under way, starting the services again, and waits for
// it. The backup fails at the next start.
func (r *PlatformRecoveryPointReconciler) Close() {
	r.mu.Lock()
	r.closed = true
	if r.stop != nil {
		r.stop()
	}
	r.mu.Unlock()
	r.work.Wait()
}

// begin runs do for the backup id, unless something runs already. do gets
// ctx's values, such as who is acting, and not its deadline.
func (r *PlatformRecoveryPointReconciler) begin(ctx context.Context, id string, do func(context.Context)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.doing != "" {
		return
	}
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), platformBackupLimit)
	r.doing, r.stop = id, cancel
	r.work.Go(func() {
		defer func() {
			cancel()
			r.mu.Lock()
			r.doing, r.stop = "", nil
			r.mu.Unlock()
			r.Enqueue(graph.ResourceRef{Kind: resource.KindPlatformRecoveryPoint, ID: id})
		}()
		do(wctx)
	})
}

// platformBackup is one pass, or the work, over one PlatformRecoveryPoint.
type platformBackup struct {
	r      *PlatformRecoveryPointReconciler
	p      resource.PlatformRecoveryPoint
	runner PlatformBackupRunner
}

func (b *platformBackup) save(ctx context.Context) error {
	p, err := b.r.Points.Update(ctx, b.p)
	if err == nil {
		b.p = p
	}
	return err
}

func (b *platformBackup) waiting(ctx context.Context, message string) error {
	c := resource.Condition{Type: conditionReady, Status: resource.ConditionFalse, Reason: ReasonWaitingForBackup, Message: message, LastTransitionTime: b.r.Now()}
	if !conditionUnchanged(b.p.Status.Conditions, c) {
		b.p.Status.Conditions = upsertCondition(slices.Clone(b.p.Status.Conditions), c)
		if err := b.save(ctx); err != nil {
			return err
		}
	}
	return RequeueAfter{}
}

func (b *platformBackup) fail(ctx context.Context, reason, message string) error {
	return b.end(ctx, resource.PlatformBackupFailed, reason, message)
}

func (b *platformBackup) succeed(ctx context.Context) error {
	return b.end(ctx, resource.PlatformBackupSucceeded, ReasonBackedUp, "every part is in the vault")
}

func (b *platformBackup) end(ctx context.Context, phase resource.PlatformBackupPhase, reason, message string) error {
	now := b.r.Now().UTC()
	b.p.Status.Phase, b.p.Status.FinishedAt = phase, &now
	b.p.Status.Conditions = upsertCondition(slices.Clone(b.p.Status.Conditions), resource.Condition{Type: conditionReady,
		Status: readyStatus(phase == resource.PlatformBackupSucceeded), Reason: reason, Message: message, LastTransitionTime: now})
	if err := b.save(ctx); err != nil {
		return err
	}
	return RequeueAfter{}
}

// inTheWay reports whether o keeps another backup from starting. One that
// failed and only has to be deleted from the vault doesn't.
func inTheWay(o resource.PlatformRecoveryPoint) bool {
	started := o.Status.Stop == nil || o.Status.Stop.StartedAgainAt != nil
	return !o.Status.Settled && (o.Status.Phase != resource.PlatformBackupFailed || !started)
}

// queued checks everything that can be checked while the services run.
func (b *platformBackup) queued(ctx context.Context) error {
	r := b.r
	all, err := r.Points.List(ctx, store.ListOptions{Kind: resource.KindPlatformRecoveryPoint})
	if err != nil {
		return err
	}
	for _, o := range all {
		if o.Metadata.ID == b.p.Metadata.ID || !inTheWay(o) {
			continue
		}
		begun := o.Status.Phase != "" && o.Status.Phase != resource.PlatformBackupQueued
		if begun || o.Metadata.ID < b.p.Metadata.ID { // IDs sort by time
			return b.waiting(ctx, "waiting for another platform backup to end")
		}
	}
	if r.Unsettled != nil {
		pending, err := r.Unsettled(ctx)
		if err != nil {
			return err
		}
		if forgetting(pending) {
			return b.waiting(ctx, "waiting for an older platform backup to be deleted from the vault")
		}
	}
	if saved, err := r.kitSaved(ctx, b.p.Spec.Vault); err != nil {
		return err
	} else if !saved {
		return b.fail(ctx, ReasonKitNotSaved, "nobody has confirmed they saved the recovery kit for this vault, and without it a backup can't be restored")
	}
	if b.p.Status.Install, err = r.Marks.Install(ctx); err != nil {
		return err
	}
	a, reason, message, err := r.Vaults.read(ctx, b.p.Spec.Vault)
	if err != nil {
		return err
	}
	if reason == "" {
		reason, message, err = r.holdVault(ctx, a, b.p.Status.Install)
		if err != nil {
			return err
		}
	}
	if reason != "" {
		return b.fail(ctx, reason, message)
	}
	run, _, missing, err := b.run()
	if err != nil {
		return err
	}
	if missing != "" {
		return b.fail(ctx, ReasonPartUnsupported, "this install can't back up its part "+string(missing))
	}
	if err := b.prepare(ctx, a, run); err != nil || b.p.Status.Phase.Done() {
		return err
	}
	now := r.Now().UTC()
	b.p.Status.Phase, b.p.Status.StartedAt = resource.PlatformBackupPreparing, &now
	if err := b.save(ctx); err != nil {
		return err
	}
	return RequeueAfter{}
}

// kitSaved reports whether a person confirmed a recovery kit for the vault.
// One that's out of date is reported elsewhere and stops no backup.
func (r *PlatformRecoveryPointReconciler) kitSaved(ctx context.Context, vaultID string) (bool, error) {
	policies, err := r.Policies.List(ctx, store.ListOptions{Kind: resource.KindPlatformBackupPolicy})
	return slices.ContainsFunc(policies, func(p resource.PlatformBackupPolicy) bool {
		return p.Status.Kit != nil && p.Status.Kit.From.Vault == vaultID
	}), err
}

// holdVault checks the vault now, not by its last check, and that this
// install may make platform backups in it, taking its mark if nobody has
// it. reason says why not.
func (r *PlatformRecoveryPointReconciler) holdVault(ctx context.Context, a BackupAccess, install string) (reason, message string, err error) {
	marker, ok := r.Provider.(VaultMarker)
	if !ok {
		return ReasonPartUnsupported, "this install's backup provider can't mark a vault", nil
	}
	// Before the check, which writes a test object (decision 7).
	guard := r.Vaults.Guard
	if guard == nil {
		guard = &VaultGuard{Marks: r.Marks, Marker: marker, Now: r.Now}
	}
	if reason, message, err = guard.Check(ctx, a); err != nil || reason != "" {
		return reason, message, err
	}
	location := resource.BackupVaultSpec{Endpoint: a.Endpoint, Bucket: a.Bucket, Prefix: a.Prefix}.Location()
	known, err := r.Marks.Mark(ctx, a.VaultID, location)
	if err != nil {
		return "", "", err
	}
	cctx, cancel := context.WithTimeout(ctx, vaultCheckTimeout)
	defer cancel()
	var holder string
	err = r.Provider.CheckVault(cctx, a)
	if err == nil {
		holder, err = marker.ReadVaultMark(cctx, a)
	}
	if err == nil && holder == "" {
		if err = marker.WriteVaultMark(cctx, a, install); err == nil {
			holder, err = marker.ReadVaultMark(cctx, a) // another may have been quicker
		}
	}
	if ctx.Err() != nil {
		return "", "", ctx.Err()
	}
	if ve, ok := errors.AsType[*VaultError](err); ok {
		return ve.Reason, ve.Message, nil
	}
	if err != nil {
		return "", "", fmt.Errorf("check the vault before a platform backup: %w", err)
	}
	now := r.Now().UTC()
	switch {
	case holder == install && known != nil && known.TakenBy == "":
		return "", "", nil
	case holder == install:
		return "", "", r.Marks.SaveMark(ctx, a.VaultID, resource.VaultMark{Location: location, HeldSince: now})
	case known == nil:
		return ReasonVaultHeldByAnother, "another Serendip makes its platform backups in this vault; use a vault with another prefix", nil
	}
	// Taken over since the guard's look: noted, and told, as the guard does.
	if err := guard.noteTaken(ctx, a, holder); err != nil {
		return "", "", err
	}
	return ReasonTakenOver, takenOverMessage, nil
}

// run is the backup's work on the platform, and the keepers of its parts.
// missing is a part that no provider can give.
func (b *platformBackup) run() (run PlatformRun, keepers map[resource.PlatformPart]StateKeeper, missing resource.PlatformPart, err error) {
	if keepers, err = b.r.Keepers(); err != nil {
		return run, nil, "", err
	}
	run = PlatformRun{ID: b.p.Metadata.ID, Install: b.p.Status.Install, Limit: platformBackupLimit}
	for _, part := range resource.PlatformParts() {
		if part == resource.PartHost {
			continue
		}
		k, ok := keepers[part]
		if !ok {
			return run, nil, part, nil
		}
		run.Services = append(run.Services, PlatformService{Part: part, Volumes: k.StateVolumes()})
	}
	return run, keepers, "", nil
}

// prepare starts the Jobs that aren't there yet. A refusal ends the backup.
func (b *platformBackup) prepare(ctx context.Context, a BackupAccess, run PlatformRun) error {
	err := b.runner.PreparePlatform(ctx, a, run)
	switch {
	case errors.Is(err, ErrVolumeBusy):
		return b.waiting(ctx, "waiting for an old platform backup to be deleted from the vault")
	case errors.Is(err, ErrBackupRefused):
		log.Printf("reconcile: platform backup %s: %v", run.ID, err)
		return b.fail(ctx, ReasonBackupNotStarted, "the platform refused to run the backup")
	}
	return err
}

// preparing waits for every part to be ready, then hands over to work.
func (b *platformBackup) preparing(ctx context.Context) error {
	a, reason, message, err := b.r.Vaults.write(ctx, b.p.Spec.Vault)
	if err != nil {
		return err
	}
	if reason != "" {
		return b.fail(ctx, reason, message)
	}
	run, keepers, missing, err := b.run()
	if err != nil {
		return err
	}
	if missing != "" {
		return b.fail(ctx, ReasonPartUnsupported, "this install can't back up its part "+string(missing))
	}
	if err := b.prepare(ctx, a, run); err != nil || b.p.Status.Phase.Done() {
		return err
	}
	ready := true
	for _, part := range resource.PlatformParts() {
		o, err := b.runner.ObservePlatformPart(ctx, run, part)
		if err != nil {
			return err
		}
		if o.Done {
			return b.failPart(ctx, part, o.Reason, o.Message)
		}
		ready = ready && o.Ready
	}
	if ready {
		b.r.begin(ctx, run.ID, func(ctx context.Context) {
			if err := b.work(ctx, run, keepers); err != nil && !errors.As(err, &RequeueAfter{}) {
				log.Printf("reconcile: platform backup %s: %v", run.ID, err)
			}
		})
	} else if b.r.Now().Sub(*b.p.Status.StartedAt) > beginWait {
		return b.fail(ctx, ReasonBackupNotStarted, "the platform didn't get the backup ready in time; nothing was stopped")
	}
	return RequeueAfter{}
}

// failPart ends the backup and names the part that failed.
func (b *platformBackup) failPart(ctx context.Context, part resource.PlatformPart, reason, message string) error {
	if reason == "" { // it ended well before it was asked to upload
		reason, message = ReasonBackupFailed, "it ended before it was done"
	}
	b.p.Status.Parts = append(b.p.Status.Parts, resource.PlatformPartResult{Part: part, Error: message})
	return b.fail(ctx, reason, "the part "+string(part)+": "+message)
}

// partError is an error of one part. what is said to people, err only in
// the log.
type partError struct {
	part resource.PlatformPart
	what string
	err  error
}

func (e *partError) Error() string { return string(e.part) + ": " + e.what + ": " + e.err.Error() }
func (e *partError) Unwrap() error { return e.err }

// copied is what was copied while the services were stopped.
type copied struct {
	at    time.Time
	files map[resource.PlatformPart]PlatformFiles
	store StoreCopy
	// failed are the parts that couldn't be copied.
	failed []*partError
}

// work is the backup from the stop to its last upload. When it returns
// without writing a final phase, the next reconcile fails the backup.
func (b *platformBackup) work(ctx context.Context, run PlatformRun, keepers map[resource.PlatformPart]StateKeeper) error {
	// Read first: if it fails, nothing is stopped for it.
	private, err := b.r.Host.PrivateFiles(ctx)
	if err != nil {
		log.Printf("reconcile: platform backup %s: %v", run.ID, err)
		return b.failPart(ctx, resource.PartHost, ReasonBackupFailed, "its keys and settings can't be read; serendipd's log says which")
	}
	// The releases are read before the stop too: they're named by their
	// content and never change, so only one made in the seconds between
	// is missed, and its Deployment then says so after a restore.
	releases, err := b.releases(ctx)
	if err != nil {
		log.Printf("reconcile: platform backup %s: %v", run.ID, err)
		return b.failPart(ctx, resource.PartHost, ReasonBackupFailed, "the apps' releases can't be read; serendipd's log says why")
	}
	if private == nil {
		private = map[string][]byte{}
	}
	private[ReleasesFile] = releases
	if err := b.recordStop(ctx); err != nil {
		return err
	}
	c, err := b.copyStopped(ctx, run, keepers)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		log.Printf("reconcile: platform backup %s: %v", run.ID, err)
		if errors.Is(err, context.DeadlineExceeded) {
			return b.fail(ctx, ReasonStopTimedOut, fmt.Sprintf("the copy wasn't done %s after the services were stopped, so they were started again", resource.MaxPlatformStop))
		}
		if len(c.failed) > 0 {
			for _, f := range c.failed[1:] {
				b.p.Status.Parts = append(b.p.Status.Parts, resource.PlatformPartResult{Part: f.part, Error: f.what})
			}
			return b.failPart(ctx, c.failed[0].part, ReasonBackupFailed, c.failed[0].what+"; serendipd's log says why")
		}
		return b.fail(ctx, ReasonBackupFailed, "the services' data couldn't be copied; serendipd's log says why")
	}
	started, serving := b.servesAgain(ctx, keepers)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !started {
		// The upload can take hours. Once the backup has failed, settle asks
		// for the start until it's accepted.
		return b.fail(ctx, ReasonServicesNotStarted, "the Secrets and sign-in services couldn't be started again, so nothing was uploaded; Serendip keeps trying to start them")
	}
	if serving {
		now := b.r.Now().UTC()
		b.p.Status.Stop.StartedAgainAt = &now
	}
	b.p.Status.Phase = resource.PlatformBackupUploading
	b.p.Status.Versions = &resource.PlatformVersions{Format: PlatformFormat, StoreSchema: c.store.Schema,
		Secrets: keepers[resource.PartSecrets].StateVersion(), Identity: keepers[resource.PartIdentity].StateVersion()}
	if err := b.save(ctx); err != nil {
		return err
	}
	return b.upload(ctx, run, c, private)
}

// releases reads the apps' releases as the host part's file.
func (b *platformBackup) releases(ctx context.Context) ([]byte, error) {
	rs := []resource.SavedRelease{}
	if b.r.Releases != nil {
		got, err := b.r.Releases(ctx)
		if err != nil {
			return nil, fmt.Errorf("read the apps' releases: %w", err)
		}
		rs = append(rs, got...)
	}
	slices.SortFunc(rs, func(x, y resource.SavedRelease) int {
		return cmp.Or(cmp.Compare(x.Component, y.Component), cmp.Compare(x.Name, y.Name))
	})
	data, err := json.Marshal(rs)
	if err != nil {
		return nil, fmt.Errorf("encode the apps' releases: %w", err)
	}
	return data, nil
}

// recordStop writes the stop, the Approval it's made under and the phase
// together, before anything is stopped.
func (b *platformBackup) recordStop(ctx context.Context) error {
	now := b.r.Now().UTC()
	by := resource.ApprovalActor{Actor: ActorName}
	if b.p.Status.RequestedBy != nil {
		by = *b.p.Status.RequestedBy
	}
	a := approvedByPolicy(by, b.p.Status.StopDecision, now, "the backup's requester may stop the services", "the services are stopped next, and start again by themselves once they're copied")
	a.Metadata.Name = "stop the Secrets and sign-in services for a platform backup"
	a.Spec = resource.ApprovalSpec{Action: resource.ApprovalAction{Verb: resource.ApprovalVerbStop,
		Target: resource.Scope{Kind: resource.KindPlatformRecoveryPoint, ID: b.p.Metadata.ID}},
		Reason: "platform backup " + b.p.Metadata.Name + " stops the Secrets and sign-in services while their data is copied"}
	a.Status.TargetName, a.Status.TargetVersion = b.p.Metadata.Name, b.p.Metadata.ResourceVersion
	next := b.p
	next.Status.Phase = resource.PlatformBackupCopying
	next.Status.Stop = &resource.PlatformStop{Approval: a.Metadata.ID, Since: now, Deadline: now.Add(resource.MaxPlatformStop)}
	return b.r.Atomic.Atomically(ctx, func(tx store.Tx) error {
		if _, err := b.r.Approvals.CreateIn(ctx, tx, a); err != nil {
			return err
		}
		p, err := b.r.Points.UpdateIn(ctx, tx, next)
		if err == nil {
			b.p = p
		}
		return err
	})
}

// copyStopped stops the services, copies them and the store, and starts the
// services again whatever happened.
func (b *platformBackup) copyStopped(ctx context.Context, run PlatformRun, keepers map[resource.PlatformPart]StateKeeper) (c copied, err error) {
	defer func() {
		// Also when ctx is over: that's Serendip stopping. The next start
		// does it if this can't.
		if serr := startServices(context.WithoutCancel(ctx), keepers); serr != nil {
			log.Printf("reconcile: platform backup %s: start the services again: %v", run.ID, serr)
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, resource.MaxPlatformStop)
	defer cancel()
	for part, k := range keepers {
		if err := k.StopState(ctx); err != nil {
			return c, fmt.Errorf("stop %s: %w", part, err)
		}
	}
	if err := b.until(ctx, func() (bool, error) { return all(ctx, keepers, func(s StateService) bool { return s.Stopped }) }); err != nil {
		return c, fmt.Errorf("wait for the services to stop: %w", err)
	}
	c.at, c.files = b.r.Now().UTC(), map[resource.PlatformPart]PlatformFiles{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	var errs []error
	note := func(part resource.PlatformPart, what string, err error) {
		if err != nil {
			e := &partError{part: part, what: what, err: err}
			errs, c.failed = append(errs, e), append(c.failed, e)
		}
	}
	for _, s := range run.Services {
		wg.Go(func() {
			files, err := b.runner.CopyPlatformPart(ctx, run, s.Part)
			mu.Lock()
			defer mu.Unlock()
			c.files[s.Part] = files
			note(s.Part, "its data couldn't be copied", err)
		})
	}
	wg.Go(func() {
		copy, err := b.r.Host.CopyStore(ctx, run.ID)
		mu.Lock()
		defer mu.Unlock()
		c.store = copy
		note(resource.PartHost, "the store couldn't be copied", err)
	})
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return c, err
	}
	// Setting a capability up again starts its service. Then it may have
	// written during the copy.
	still, err := all(ctx, keepers, func(s StateService) bool { return s.Stopped })
	if err == nil && !still {
		err = errors.New("a service was started during the copy")
	}
	return c, err
}

func startServices(ctx context.Context, keepers map[resource.PlatformPart]StateKeeper) error {
	ctx, cancel := context.WithTimeout(ctx, startLimit)
	defer cancel()
	var errs []error
	for part, k := range keepers {
		if err := k.StartState(ctx); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", part, err))
		}
	}
	return errors.Join(errs...)
}

func all(ctx context.Context, keepers map[resource.PlatformPart]StateKeeper, ok func(StateService) bool) (bool, error) {
	for part, k := range keepers {
		if s, err := k.State(ctx); err != nil || !ok(s) {
			if err != nil {
				err = fmt.Errorf("%s: %w", part, err)
			}
			return false, err
		}
	}
	return true, nil
}

// servesAgain waits for the services, for up to servingWait. It asks for
// the start itself until that's accepted: the first request may have
// failed, and the upload can take long. started is whether it was accepted.
func (b *platformBackup) servesAgain(ctx context.Context, keepers map[resource.PlatformPart]StateKeeper) (started, serving bool) {
	ctx, cancel := context.WithTimeout(ctx, servingWait)
	defer cancel()
	err := b.until(ctx, func() (bool, error) {
		if !started {
			if err := startServices(ctx, keepers); err != nil {
				return false, err
			}
			started = true
		}
		return all(ctx, keepers, func(s StateService) bool { return s.Serving })
	})
	return started, err == nil
}

// until asks done until it's true. An error is asked about again, for up to
// platformErrorsFor.
func (b *platformBackup) until(ctx context.Context, done func() (bool, error)) error {
	var since time.Time
	for {
		ok, err := done()
		switch {
		case ctx.Err() != nil:
			return errors.Join(ctx.Err(), err)
		case ok && err == nil:
			return nil
		case err == nil:
			since = time.Time{}
		case since.IsZero():
			since = time.Now()
		case time.Since(since) > platformErrorsFor:
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(platformPoll):
		}
	}
}

// upload sends the parts one at a time, the host part last.
func (b *platformBackup) upload(ctx context.Context, run PlatformRun, c copied, private map[string][]byte) error {
	snapshots := map[resource.PlatformPart]string{}
	for _, s := range run.Services {
		if ok, err := b.uploadPart(ctx, run, s.Part); err != nil || !ok {
			return err
		}
		snapshots[s.Part] = b.p.Status.Parts[len(b.p.Status.Parts)-1].Snapshot
	}
	c.store.File.Name = StoreFile
	files, host := []PlatformFile{c.store.File}, PlatformFiles{StoreFile: c.store.File.SHA256}
	for name, data := range private {
		f := memoryFile(name, data)
		files, host[name] = append(files, f), f.SHA256
	}
	manifest, err := json.Marshal(PlatformManifest{RecoveryPoint: run.ID, Install: run.Install, CopiedAt: c.at, Versions: *b.p.Status.Versions,
		Snapshots: snapshots, Files: c.files, Host: maps.Clone(host)})
	if err != nil {
		return fmt.Errorf("encode the manifest: %w", err)
	}
	about := PlatformAbout{Versions: *b.p.Status.Versions, CopiedAt: c.at, Parts: snapshots, Counts: c.store.Counts}
	if err := b.runner.SendPlatformHost(ctx, run, about, append(files, memoryFile(ManifestFile, manifest))); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		log.Printf("reconcile: platform backup %s: %v", run.ID, err)
		return b.failPart(ctx, resource.PartHost, ReasonBackupFailed, "its files couldn't be sent; serendipd's log says why")
	}
	if ok, err := b.uploadPart(ctx, run, resource.PartHost); err != nil || !ok {
		return err
	}
	if err := b.p.Status.Whole(); err != nil {
		return b.fail(ctx, ReasonBackupFailed, err.Error())
	}
	return b.succeed(ctx)
}

// uploadPart uploads one part and records its result. ok is false once the
// backup failed for it.
func (b *platformBackup) uploadPart(ctx context.Context, run PlatformRun, part resource.PlatformPart) (ok bool, err error) {
	var o PlatformObservation
	asked := false
	err = b.until(ctx, func() (bool, error) {
		if !asked {
			if err := b.runner.UploadPlatformPart(ctx, run, part); err != nil {
				return false, err
			}
			asked = true
		}
		var err error
		o, err = b.runner.ObservePlatformPart(ctx, run, part)
		return o.Done || !o.Found, err
	})
	switch {
	case ctx.Err() != nil:
		return false, ctx.Err()
	case err != nil:
		log.Printf("reconcile: platform backup %s: upload %s: %v", run.ID, part, err)
		return false, b.failPart(ctx, part, ReasonBackupFailed, "its upload couldn't be started or followed; serendipd's log says why")
	case !o.Found:
		return false, b.failPart(ctx, part, ReasonBackupLost, "its run is gone from the cluster, so how it ended isn't known")
	case o.Reason != "" || o.Snapshot == "":
		return false, b.failPart(ctx, part, o.Reason, o.Message)
	}
	b.p.Status.Parts = append(b.p.Status.Parts, resource.PlatformPartResult{Part: part, Snapshot: o.Snapshot, SizeBytes: o.SizeBytes, Files: o.Files})
	b.p.Status.AddedBytes += o.AddedBytes
	return true, b.save(ctx)
}

// settle starts the services if the backup didn't see them serve again, and
// removes what it left: its Jobs, the copy of the store, and whatever a
// failed one has in the vault.
func (b *platformBackup) settle(ctx context.Context) error {
	r := b.r
	if err := r.Host.RemoveStoreCopy(b.p.Metadata.ID); err != nil {
		return fmt.Errorf("remove the copy of the store: %w", err)
	}
	if s := b.p.Status.Stop; s != nil && s.StartedAgainAt == nil {
		keepers, err := r.Keepers()
		if err != nil {
			return err // setting them up starts them
		}
		if err := startServices(ctx, keepers); err != nil {
			return err
		}
		up, err := all(ctx, keepers, func(s StateService) bool { return s.Serving })
		now := r.Now().UTC()
		if up && err == nil {
			s.StartedAgainAt = &now
			if err := b.save(ctx); err != nil {
				return err
			}
		} else if now.Sub(*b.p.Status.FinishedAt) < startAgainWait {
			return RequeueAfter{}
		} else if i := slices.IndexFunc(b.p.Status.Conditions, func(c resource.Condition) bool { return c.Type == conditionReady }); i >= 0 {
			log.Printf("reconcile: platform backup %s: the Secrets or sign-in service doesn't serve %s after its start: %v", b.p.Metadata.ID, startAgainWait, err)
			b.p.Status.Conditions = slices.Clone(b.p.Status.Conditions)
			b.p.Status.Conditions[i].Message += fmt.Sprintf(". The Secrets or sign-in service was started again, but didn't serve within %s", startAgainWait)
		}
	}
	if gone, err := b.runner.RemovePlatform(ctx, b.p.Metadata.ID); err != nil {
		return err
	} else if !gone {
		return RequeueAfter{}
	}
	// Nothing is uploaded before the stop.
	if b.p.Status.Phase == resource.PlatformBackupFailed && b.p.Status.Stop != nil {
		if r.Now().Sub(*b.p.Status.FinishedAt) > forgetFor {
			log.Printf("reconcile: platform backup %s failed, and what it left in the vault couldn't be deleted; it's never listed", b.p.Metadata.ID)
		} else if done, err := b.forget(ctx); err != nil {
			return err
		} else if !done {
			return RequeueAfter{}
		}
	}
	b.p.Status.Settled = true
	return b.save(ctx)
}

// forget deletes the backup from its vault. done is also true when there's
// no vault to delete it from any more.
func (b *platformBackup) forget(ctx context.Context) (done bool, err error) {
	if _, err := b.r.Vaults.Vaults.Get(ctx, b.p.Spec.Vault); errors.Is(err, store.ErrNotFound) {
		return true, nil
	}
	a, reason, message, err := b.r.Vaults.write(ctx, b.p.Spec.Vault)
	if err != nil {
		return false, err
	}
	if reason == ReasonTakenOver {
		log.Printf("reconcile: platform backup %s: what it wrote is left in its vault, which another Serendip restored from this one's backup has now", b.p.Metadata.ID)
		return true, nil
	}
	if reason != "" {
		return false, fmt.Errorf("delete platform backup %s from its vault: %s: %s", b.p.Metadata.ID, reason, message)
	}
	return b.runner.ForgetPlatform(ctx, a, b.p.Status.Install, b.p.Metadata.ID)
}

// approvedByPolicy is an Approval that's decided and carried out at once,
// for something its requester may do (constitution 5).
func approvedByPolicy(by resource.ApprovalActor, decision string, now time.Time, decided, executed string) resource.Approval {
	a := resource.Approval{Metadata: resource.Metadata{ID: id.New(), Kind: resource.KindApproval},
		Status: resource.ApprovalStatus{
			Phase: resource.ApprovalExecuted, RequestedBy: by, RequestedAt: now, RequestDecision: decision,
			Decision:   &resource.ApprovalDecision{ByPolicy: true, At: now, Evidence: decision},
			ExecutedAt: now, Settled: true,
		}}
	for _, c := range []resource.Condition{
		{Type: resource.ApprovalConditionDecided, Reason: "ApprovedByPolicy", Message: decided},
		{Type: resource.ApprovalConditionExecuted, Reason: ReasonDesiredStateWritten, Message: executed},
	} {
		c.Status, c.LastTransitionTime = resource.ConditionTrue, now
		a.Status.Conditions = append(a.Status.Conditions, c)
	}
	return a
}

// memoryFile is a host file that's kept off every disk.
func memoryFile(name string, data []byte) PlatformFile {
	sum := sha256.Sum256(data)
	return PlatformFile{Name: name, Private: true, SizeBytes: int64(len(data)), SHA256: hex.EncodeToString(sum[:]),
		Open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(data)), nil }}
}
