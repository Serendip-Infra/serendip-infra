package reconcile

import (
	"context"
	"errors"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// conditionBound is the one Condition.Type this spec's VolumeReconciler
// sets.
const conditionBound = "Bound"

// VolumeReconciler drives a StorageProvider to make a Volume's desired
// storage exist, writing a "Bound" Condition back. The provider is
// injected as a concrete value, not looked up from core/provider.Registry
// inside Reconcile -- the Lookup + type-assert happens once, in
// cmd/serendipd's composition root, mirroring ClusterReconciler's own
// constructor-injected HealthChecker exactly (no runtime registry
// dependency inside core/reconcile at all).
type VolumeReconciler struct {
	volumes  store.Store[resource.VolumeSpec, resource.VolumeStatus]
	provider StorageProvider
	// For apps' Volumes (UseApps, spec 032).
	comps  store.Store[resource.ComponentSpec, resource.ComponentStatus]
	envs   store.Store[resource.EnvironmentSpec, resource.EnvironmentStatus]
	placer VolumePlacer
	// For their backups (UseBackups).
	points   store.Store[resource.RecoveryPointSpec, resource.RecoveryPointStatus]
	policies store.Store[resource.BackupPolicySpec, resource.BackupPolicyStatus]
	now      func() time.Time
	// For restores into them (UseRestores).
	restores *restoring
}

func NewVolumeReconciler(
	volumes store.Store[resource.VolumeSpec, resource.VolumeStatus],
	provider StorageProvider,
) *VolumeReconciler {
	return &VolumeReconciler{volumes: volumes, provider: provider}
}

var _ Reconciler = (*VolumeReconciler)(nil)

func (r *VolumeReconciler) Reconcile(ctx context.Context, ref graph.ResourceRef) error {
	vol, err := r.volumes.Get(ctx, ref.ID)
	if errors.Is(err, store.ErrNotFound) {
		// Deleted since the event/resync fired -- unlike ClusterReconciler
		// (a passive observer with nothing to clean up), this Reconciler's
		// provider actually provisioned real external storage, so "the
		// Serendip-side record is gone" must still trigger Delete on the
		// backing PV/PVC. pvcName/pvName only ever read Metadata.ID, so a
		// minimal Volume carrying just the ref's ID is sufficient --
		// nothing else about the deleted Volume's Spec/Status is needed
		// or available anymore. An app's storage (spec 032) is removed by
		// its Approval's clean-up instead (VolumeCleanup).
		return r.provider.Delete(ctx, resource.Volume{Metadata: resource.Metadata{ID: ref.ID}})
	}
	if err != nil {
		return err
	}

	if vol.Spec.ForComponent() {
		return r.reconcileApp(ctx, vol)
	}

	bound, reason, message, err := r.provider.Ensure(ctx, vol)
	if errors.Is(err, ErrProviderNotReady) {
		return requeueWhen(r.setCondition(ctx, vol, resource.ConditionFalse, ReasonProviderNotReady,
			providerNotReadyMessage("storage")), true)
	}
	if err != nil {
		return r.setCondition(ctx, vol, resource.ConditionFalse, "EnsureFailed", err.Error())
	}

	status := resource.ConditionFalse
	if bound {
		status = resource.ConditionTrue
	}
	// Not bound yet but on its way: re-check early rather than at resync.
	return requeueWhen(r.setCondition(ctx, vol, status, reason, message), !bound && reason == ReasonPending)
}

// setCondition upserts the "Bound" Condition on vol and writes it back
// via Update -- but only if the computed {Status, Reason} actually
// differs from what's already stored. Same idempotency guarantee as
// ClusterReconciler.setCondition (constitution rule 3, acceptance
// criterion 3): a no-drift reconcile makes zero store calls, zero audit
// rows, no ResourceVersion bump.
func (r *VolumeReconciler) setCondition(ctx context.Context, vol resource.Volume, status resource.ConditionStatus, reason, message string) error {
	if existing := findCondition(vol.Status.Conditions, conditionBound); existing != nil &&
		existing.Status == status && existing.Reason == reason {
		return nil
	}

	vol.Status.Conditions = upsertCondition(vol.Status.Conditions, resource.Condition{
		Type:               conditionBound,
		Status:             status,
		Reason:             reason,
		Message:            message,
		LastTransitionTime: time.Now(),
	})

	_, err := r.volumes.Update(ctx, vol)
	if errors.Is(err, store.ErrConflict) {
		// A concurrent human/API edit raced this reconcile pass. No
		// retry here -- the next resync tick (or the racing edit's own
		// event, if it published one) reconciles again from fresh state,
		// same reasoning as ClusterReconciler.setCondition.
		return err
	}
	return err
}
