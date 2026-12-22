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

// A Deployment's volumes (spec 032 plan decisions 2 and 5): the reconciler
// makes the Volume each declaration needs in the Environment, keeps it
// attached while the Deployment uses it, and tells the platform what to
// mount. Making the storage behind it is the VolumeReconciler's.

// conditionVolumesReady reports whether a Deployment's volumes are
// mounted. It's present while its Component declares any, or one is still
// being detached.
const conditionVolumesReady = "VolumesReady"

// Reasons of VolumesReady, beside the Volume's own (DataMissing,
// Unsupported), ReasonNeedsNewRelease and ReasonProviderNotReady.
const (
	ReasonVolumesMounted = "Mounted"
	// ReasonVolumesPending: the storage isn't made yet, or another
	// Deployment still holds it; retried.
	ReasonVolumesPending = "VolumesPending"
	// ReasonVolumesDetaching: a removed volume is still in a pod; retried.
	ReasonVolumesDetaching = "Detaching"
)

// PodVolume is one volume a Deployment's pods mount.
type PodVolume struct {
	Name      string
	Claim     string
	MountPath string
	// OwnFilesystem: the storage is a filesystem of its own, whose top
	// directory is root's. The platform has to let the app write there.
	OwnFilesystem bool
}

// volumesResult is what one pass decided about a Deployment's volumes:
//   - resolved: whether it decided anything (when not, status keeps the
//     condition it had);
//   - cond: the VolumesReady condition, nil for none;
//   - mounts: what Deploy gives the pods;
//   - detaching: attached Volumes the Component no longer declares;
//   - deploy: whether Deploy may run (false keeps the pods as they are).
type volumesResult struct {
	resolved  bool
	cond      *resource.Condition
	mounts    []PodVolume
	detaching []resource.Volume
	deploy    bool
	// restored are attached Volumes whose app hasn't been seen serving with
	// what was restored into them.
	restored []resource.Volume
	// problem is the first Volume's that can't work, as a condition.
	problem *resource.Condition
}

func volumesCond(status resource.ConditionStatus, reason, msg string) *resource.Condition {
	return &resource.Condition{Type: conditionVolumesReady, Status: status, Reason: reason, Message: msg, LastTransitionTime: time.Now()}
}

func (v volumesResult) hold(reason, msg string) volumesResult {
	v.deploy, v.cond = false, volumesCond(resource.ConditionFalse, reason, msg)
	return v
}

// claims are the detaching Volumes' claims, and those a restore replaced,
// for DeployExtras.
func (v volumesResult) claims() []string {
	var out []string
	for _, vol := range v.detaching {
		out = append(out, claimOf(vol))
	}
	for _, vol := range v.restored {
		out = append(out, claimsBefore(vol)...)
	}
	return out
}

// claimOf is the claim a Volume's pods mount: its current one, or the first
// one the VolumeReconciler will make.
func claimOf(v resource.Volume) string {
	if v.Status.Claim != "" {
		return v.Status.Claim
	}
	return ClaimName(v.Metadata.ID, 0)
}

// UseVolumes wires apps' volumes into the Deployment reconciler. Without
// it, a Deployment whose Component declares one reports Unsupported.
func (r *DeploymentReconciler) UseVolumes(volumes store.Store[resource.VolumeSpec, resource.VolumeStatus]) *DeploymentReconciler {
	r.volumes = volumes
	return r
}

// resolveVolumes makes and attaches the Volumes d mounts. They're attached
// before the platform is told, so none can be deleted from under a pod.
func (r *DeploymentReconciler) resolveVolumes(ctx context.Context, comp resource.Component, env resource.Environment, d resource.Deployment) (volumesResult, error) {
	res := volumesResult{resolved: true, deploy: true}
	want := resource.MergeVolumes(comp.Spec.Volumes, d.Spec.Overrides.Volumes)
	if r.volumes == nil {
		if len(want) > 0 {
			return res.hold(ReasonVolumesUnsupported, ErrClaimsUnsupported.Error()), nil
		}
		return res, nil
	}
	inEnv, err := r.volumes.List(ctx, store.ListOptions{Kind: resource.KindVolume, OwnerID: env.Metadata.ID})
	if err != nil {
		return res, fmt.Errorf("list the Environment's Volumes: %w", err)
	}
	byName := map[string]resource.Volume{}
	for _, v := range inEnv {
		if v.Spec.Component != comp.Metadata.ID {
			continue
		}
		byName[v.Spec.Name] = v
		if v.Status.AttachedTo == d.Metadata.ID && !slices.ContainsFunc(want, func(w resource.ComponentVolume) bool { return w.Name == v.Spec.Name }) {
			res.detaching = append(res.detaching, v)
		}
	}
	if len(want) == 0 {
		return res, nil
	}
	unmade, why := "", ""
	for _, w := range want {
		v, ok := byName[w.Name]
		if !ok {
			v, err = r.volumes.Create(ctx, resource.NewComponentVolume(comp.Metadata, env.Metadata.ID, w))
			if errors.Is(err, store.ErrDuplicate) {
				return res.hold(ReasonVolumesPending, fmt.Sprintf("volume %s is being made", w.Name)), nil
			}
			if err != nil {
				return res, fmt.Errorf("make volume %s: %w", w.Name, err)
			}
		}
		if v.Status.AttachedTo != d.Metadata.ID {
			if other := v.Status.AttachedTo; other != "" {
				// A Deployment that's gone holds nothing.
				if _, err := r.deployments.Get(ctx, other); err == nil {
					return res.hold(ReasonVolumesPending, fmt.Sprintf("volume %s is still used by Deployment %s", w.Name, other)), nil
				} else if !errors.Is(err, store.ErrNotFound) {
					return res, err
				}
			}
			v.Status.AttachedTo = d.Metadata.ID
			v, err = r.volumes.Update(ctx, v)
			if errors.Is(err, store.ErrConflict) || errors.Is(err, store.ErrNotFound) {
				return res.hold(ReasonVolumesPending, fmt.Sprintf("volume %s changed meanwhile", w.Name)), nil
			}
			if err != nil {
				return res, fmt.Errorf("attach volume %s: %w", w.Name, err)
			}
		}
		if v.Status.Resume != nil && res.problem == nil {
			// Deployed now, it would start on what the choice replaces.
			res.problem = volumesCond(resource.ConditionFalse, ReasonVolumesPending, fmt.Sprintf("volume %s: carrying out the choice made at the resume after the restore", w.Name))
		}
		if v.Status.Claim == "" && unmade == "" {
			unmade = w.Name
			if c := findCondition(v.Status.Conditions, conditionBound); c != nil && c.Reason != ReasonPending {
				why = ": " + c.Message
			}
		}
		if c := findCondition(v.Status.Conditions, conditionBound); c != nil && c.Status != resource.ConditionTrue && res.problem == nil &&
			(c.Reason == ReasonDataMissing || c.Reason == ReasonVolumesUnsupported || c.Reason == ReasonRestoreFailed) {
			res.problem = volumesCond(resource.ConditionFalse, c.Reason, fmt.Sprintf("volume %s: %s", w.Name, c.Message))
		}
		if s := v.Status.Restore; s != nil && s.AppReadyAt == nil && (s.SwitchedAt != nil || (s.Phase.Done() && len(s.Replaced) > 0)) {
			res.restored = append(res.restored, v)
		}
		res.mounts = append(res.mounts, PodVolume{Name: w.Name, Claim: claimOf(v), MountPath: w.MountPath, OwnFilesystem: v.Spec.Storage.Replicated()})
	}
	if res.problem != nil {
		// A pod started now couldn't mount it, and giving a running app the
		// change would stop the one it has.
		return res.hold(res.problem.Reason, res.problem.Message), nil
	}
	if unmade != "" {
		// Nor before the storage is made, when there's somewhere to make it.
		// On a first deploy there isn't until Deploy has run.
		placer, ok := r.provider.(VolumePlacer)
		if !ok {
			return res.hold(ReasonVolumesUnsupported, ErrClaimsUnsupported.Error()), nil
		}
		place, err := placer.VolumePlace(ctx, comp, env)
		switch {
		case errors.Is(err, ErrProviderNotReady):
			return res.hold(ReasonProviderNotReady, providerNotReadyMessage(applicationPlatformCapability)), nil
		case errors.Is(err, ErrClaimsUnsupported):
			return res.hold(ReasonVolumesUnsupported, err.Error()), nil
		case err != nil:
			return res, err
		case place != "":
			return res.hold(ReasonVolumesPending, fmt.Sprintf("waiting for volume %s's storage%s", unmade, why)), nil
		}
	}
	return res, nil
}

// settleVolumes settles the volumes once Deploy ran without an error: it
// lets go of the removed ones no pod mounts any more, and says whether the
// rest are mounted.
func (r *DeploymentReconciler) settleVolumes(ctx context.Context, d resource.Deployment, v volumesResult, obs DeploymentObservation) volumesResult {
	var left []resource.Volume
	for _, vol := range v.detaching {
		if slices.Contains(obs.DetachedClaims, claimOf(vol)) {
			vol.Status.AttachedTo = ""
			if _, err := r.volumes.Update(ctx, vol); err == nil || errors.Is(err, store.ErrNotFound) {
				continue
			}
			// Written by someone else meanwhile: the next pass does it.
		}
		left = append(left, vol)
	}
	v.detaching = left
	r.noteRestored(ctx, v.restored, obs)
	prev := findCondition(d.Status.Conditions, conditionVolumesReady)
	switch {
	case len(v.mounts) > 0 && obs.Reason == ReasonNeedsNewRelease:
		v.cond = volumesCond(resource.ConditionFalse, ReasonNeedsNewRelease, obs.Message)
	case len(left) > 0:
		v.cond = volumesCond(resource.ConditionFalse, ReasonVolumesDetaching, fmt.Sprintf("volume %s is still in a running copy of the app", left[0].Spec.Name))
	case len(v.mounts) == 0:
		v.cond = nil
	case obs.Ready && !obs.RolloutPending:
		v.cond = volumesCond(resource.ConditionTrue, ReasonVolumesMounted, "every volume is mounted")
	case prev != nil && prev.Status == resource.ConditionTrue:
		v.cond = prev // a rollout doesn't unmount them
	default:
		v.cond = volumesCond(resource.ConditionFalse, ReasonVolumesPending, "waiting for the app to start with its volumes")
	}
	return v
}

// releaseVolumes lets go of every Volume a deleted Deployment held. Its
// data stays until the Volume is deleted. Its pod may still be stopping:
// a new Deployment of the Component here takes over the same workload,
// which stops the old pod first, and storage in use isn't removed until
// its pod is gone.
func (r *DeploymentReconciler) releaseVolumes(ctx context.Context, deploymentID string) error {
	if r.volumes == nil {
		return nil
	}
	all, err := r.volumes.List(ctx, store.ListOptions{Kind: resource.KindVolume})
	if err != nil {
		return fmt.Errorf("list Volumes: %w", err)
	}
	var errs []error
	for _, v := range all {
		if v.Status.AttachedTo != deploymentID {
			continue
		}
		v.Status.AttachedTo = ""
		if _, err := r.volumes.Update(ctx, v); err != nil && !errors.Is(err, store.ErrNotFound) {
			errs = append(errs, fmt.Errorf("detach Volume %s: %w", v.Metadata.ID, err))
		}
	}
	return errors.Join(errs...)
}
