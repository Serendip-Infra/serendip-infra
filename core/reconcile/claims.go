package reconcile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"reflect"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Reasons of an app Volume's Bound Condition (spec 032).
const (
	// ReasonWaitingForFirstUse: the storage is made where the app first
	// runs, so it waits for that.
	ReasonWaitingForFirstUse = "WaitingForFirstUse"
	// ReasonDataMissing: the storage was made and is gone.
	ReasonDataMissing        = "DataMissing"
	ReasonVolumesUnsupported = "Unsupported"
	// ReasonStorageNotInstalled: the Volume asks for replicated storage, and
	// its package isn't ready.
	ReasonStorageNotInstalled = "ReplicatedStorageNotReady"
)

// ErrClaimsUnsupported is the answer of a storage provider that can't make
// apps' volumes.
var ErrClaimsUnsupported = errors.New("storage: this provider can't make apps' volumes")

// ErrReplicatedNotReady is the answer for a replicated Volume while the
// replicated storage package isn't installed, or isn't ready.
var ErrReplicatedNotReady = errors.New("replicated storage isn't ready: install its package, or wait for it")

// Claim is the storage an app's Volume asks for. Place is the
// application platform's name for where the app runs, opaque to core, and
// Name is unique in it.
type Claim struct {
	VolumeID  string
	Name      string
	Place     string
	SizeBytes int64
	Storage   resource.VolumeStorage
}

// claimFor is the storage vol asks for, as name in place.
func claimFor(vol resource.Volume, name, place string) Claim {
	return Claim{VolumeID: vol.Metadata.ID, Name: name, Place: place, SizeBytes: vol.Spec.SizeBytes, Storage: vol.Spec.Storage.Or(resource.StorageLocal)}
}

// ClaimState is what the platform reports about a Claim.
type ClaimState struct {
	// Exists is false when there's no such storage.
	Exists bool
	Bound  bool
	// Reason and Message say why it isn't bound.
	Reason, Message string
	// Nodes hold the data; empty until it's on one.
	Nodes []string
	// Copies of the data, on different nodes, and how many there should be
	// (0 when the storage only ever keeps one).
	Copies, Wanted int
	SizeEnforced   bool
	Expandable     bool
}

// ClaimProvider is the optional part of a StorageProvider that makes apps'
// volumes (spec 032 plan decision 4).
type ClaimProvider interface {
	// EnsureClaim reports c's state, making it first if it's missing and
	// create is true. An existing one is never replaced.
	EnsureClaim(ctx context.Context, c Claim, create bool) (ClaimState, error)
	// DeleteClaims removes all storage made for a Volume, wherever it is,
	// and reports whether it's gone: storage still in use goes when its
	// user does.
	DeleteClaims(ctx context.Context, volumeID string) (gone bool, err error)
	// DeleteClaim removes one of a Volume's storages by name, and reports
	// whether the platform has let go of it.
	DeleteClaim(ctx context.Context, volumeID, name string) (gone bool, err error)
}

// VolumePlacer is the optional part of the application platform that says
// where a Component runs in an Environment, "" while that doesn't exist
// yet.
type VolumePlacer interface {
	VolumePlace(ctx context.Context, comp resource.Component, env resource.Environment) (string, error)
	// ReleaseVolumePlaces removes the places in an Environment that nothing
	// runs in and no storage is left in: undeploying keeps a place while it
	// holds any. The Environment's record may be gone.
	ReleaseVolumePlaces(ctx context.Context, environmentID string) error
}

// ClaimName names a Volume's nth storage: 0 is the first, and a restore
// makes the next.
func ClaimName(volumeID string, n int) string {
	return fmt.Sprintf("%s%d", ClaimNamePrefix(volumeID), n)
}

// ClaimNamePrefix starts the name of each of a Volume's storages.
func ClaimNamePrefix(volumeID string) string { return "vol-" + volumeID + "-" }

// UseApps gives the reconciler what apps' Volumes need. Without it they
// report Unsupported.
func (r *VolumeReconciler) UseApps(
	comps store.Store[resource.ComponentSpec, resource.ComponentStatus],
	envs store.Store[resource.EnvironmentSpec, resource.EnvironmentStatus],
	placer VolumePlacer,
) *VolumeReconciler {
	r.comps, r.envs, r.placer = comps, envs, placer
	return r
}

// reconcileApp drives an app's Volume. Its storage is made once: after
// status.claim records it, storage that goes missing is reported and never
// made again, since an empty one in its place would look like the data.
func (r *VolumeReconciler) reconcileApp(ctx context.Context, vol resource.Volume) error {
	vol, err := r.resumeStep(ctx, vol)
	if err != nil {
		return err
	}
	vol, again, err := r.restoreStep(ctx, vol)
	if err != nil {
		return err
	}
	return requeueWhen(r.claimPass(ctx, vol), again)
}

func (r *VolumeReconciler) claimPass(ctx context.Context, vol resource.Volume) error {
	// setClaim writes it. The storage itself doesn't wait for it.
	if err := r.noteBackups(ctx, &vol); err != nil {
		log.Printf("reconcile: volume %s: how its backups are doing: %v", vol.Metadata.ID, err)
	}
	claims, ok := r.provider.(ClaimProvider)
	if !ok || r.placer == nil {
		return r.setClaim(ctx, vol, ClaimState{Reason: ReasonVolumesUnsupported, Message: ErrClaimsUnsupported.Error()})
	}
	if vol.Status.Claim == "" && vol.Status.Restore != nil {
		// Empty storage made now would look like the data.
		return r.setClaim(ctx, vol, unrestored(vol.Status.Restore))
	}
	place, err := r.place(ctx, vol)
	if err != nil {
		return r.claimFailed(ctx, vol, err)
	}
	if place == "" && vol.Status.Claim != "" {
		// Its storage was made there, and a place is kept while it holds
		// any: with the place, the storage is gone (after a platform
		// restore, it stayed with the old cluster).
		return r.setClaim(ctx, vol, ClaimState{Reason: ReasonDataMissing, Message: "the storage is gone from the cluster, with any data in it; restore a backup, or delete the Volume to start empty"})
	}
	if place == "" {
		st := ClaimState{Reason: ReasonPending, Message: "the app's Environment isn't on the platform yet"}
		return requeueWhen(r.setClaim(ctx, vol, st), vol.Status.AttachedTo != "")
	}
	name, create := vol.Status.Claim, vol.Status.Claim == ""
	if create {
		name = ClaimName(vol.Metadata.ID, 0)
	}
	st, err := claims.EnsureClaim(ctx, claimFor(vol, name, place), create)
	if err != nil {
		return r.claimFailed(ctx, vol, err)
	}
	vol.Status.Claim = name
	if !st.Exists {
		st = ClaimState{Reason: ReasonDataMissing, Message: "the storage is gone from the cluster, with any data in it; restore a backup, or delete the Volume to start empty"}
		return r.setClaim(ctx, vol, st)
	}
	// Unattached, nothing is about to use it: resync is soon enough.
	return requeueWhen(r.setClaim(ctx, vol, st), !st.Bound && vol.Status.AttachedTo != "")
}

// claimFailed records why the storage couldn't be read or made, and
// retries.
func (r *VolumeReconciler) claimFailed(ctx context.Context, vol resource.Volume, cause error) error {
	st := ClaimState{Reason: "EnsureFailed", Message: cause.Error()}
	switch {
	case errors.Is(cause, ErrProviderNotReady):
		st.Reason, st.Message = ReasonProviderNotReady, providerNotReadyMessage("storage or application platform")
	case errors.Is(cause, ErrReplicatedNotReady):
		st.Reason, st.Message = ReasonStorageNotInstalled, ErrReplicatedNotReady.Error()
	case errors.Is(cause, ErrClaimsUnsupported):
		st.Reason = ReasonVolumesUnsupported
		return r.setClaim(ctx, vol, st)
	}
	return requeueWhen(r.setClaim(ctx, vol, st), true)
}

func (r *VolumeReconciler) place(ctx context.Context, vol resource.Volume) (string, error) {
	comp, err := r.comps.Get(ctx, vol.Spec.Component)
	if err != nil {
		return "", fmt.Errorf("read its Component: %w", err)
	}
	env, err := r.envs.Get(ctx, vol.Spec.Environment)
	if err != nil {
		return "", fmt.Errorf("read its Environment: %w", err)
	}
	return r.placer.VolumePlace(ctx, comp, env)
}

// setClaim writes st to vol's status, only when something changed. What a
// state doesn't know (where the data is, its copies) is kept, except that
// missing data has no copies.
func (r *VolumeReconciler) setClaim(ctx context.Context, vol resource.Volume, st ClaimState) error {
	stored, err := r.volumes.Get(ctx, vol.Metadata.ID)
	if err != nil {
		return err
	}
	if stored.Metadata.ResourceVersion != vol.Metadata.ResourceVersion {
		return store.ErrConflict
	}
	next := vol.Status
	if st.Exists {
		enforced := st.SizeEnforced
		next.SizeEnforced, next.Expandable = &enforced, st.Expandable
	}
	if len(st.Nodes) > 0 {
		next.Nodes = st.Nodes
	}
	switch {
	case st.Bound:
		next.Protection = &resource.VolumeProtection{Copies: st.Copies, Wanted: st.Wanted}
	case st.Reason == ReasonDataMissing:
		next.Protection = &resource.VolumeProtection{}
	case st.Reason == ReasonStorageNotInstalled:
		// Nothing can count the copies now, so the last count isn't shown.
		next.Protection = nil
	}
	cond := resource.Condition{Type: conditionBound, Status: readyStatus(st.Bound), Reason: st.Reason, Message: st.Message, LastTransitionTime: time.Now()}
	if st.Bound {
		cond.Reason = conditionBound
	}
	if !conditionUnchanged(next.Conditions, cond) {
		next.Conditions = upsertCondition(next.Conditions, keepTransitionTime(next.Conditions, cond))
	}
	if reflect.DeepEqual(stored.Status, next) {
		return nil
	}
	vol.Status = next
	_, err = r.volumes.Update(ctx, vol)
	return err
}

// VolumeCleanup removes a deleted app Volume's storage, and is done once
// it's gone, along with the place kept for it (placer may be nil). Spec
// 007's Volumes have none of it: their reconciler removes
// theirs.
func VolumeCleanup(provider StorageProvider, placer VolumePlacer) CleanupFunc {
	return func(ctx context.Context, ref resource.ApprovalRef) error {
		var spec resource.VolumeSpec
		// One whose spec can't be read is looked up all the same.
		if err := json.Unmarshal(ref.LastSpec, &spec); err == nil && !spec.ForComponent() {
			return nil
		}
		claims, ok := provider.(ClaimProvider)
		if !ok {
			return nil
		}
		gone, err := claims.DeleteClaims(ctx, ref.ID)
		if errors.Is(err, ErrClaimsUnsupported) {
			return nil
		}
		if err == nil && !gone {
			return fmt.Errorf("volume %s's storage is still being removed", ref.ID)
		}
		if err != nil || placer == nil || spec.Environment == "" {
			return err
		}
		if err := placer.ReleaseVolumePlaces(ctx, spec.Environment); err != nil && !errors.Is(err, ErrClaimsUnsupported) {
			return fmt.Errorf("remove the place volume %s was in: %w", ref.ID, err)
		}
		return nil
	}
}
