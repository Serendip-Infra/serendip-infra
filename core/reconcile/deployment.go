package reconcile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// ReasonWaitingForComponent: a Deployment's Component isn't there, or isn't
// released yet, or a Component it calls isn't running in the same
// Environment (the platform holds the release until its calls resolve).
const ReasonWaitingForComponent = "WaitingForComponent"

// DeploymentReconciler runs Deployments (specs/020 plan decision 2): one
// Component, in the Environment that owns the Deployment, through a
// DeploymentProvider. Removing what ran is the approval reconciler's
// clean-up (UndeployCleanup), since a delete always goes through an
// Approval and the record is gone by the time this runs.
type DeploymentReconciler struct {
	deployments store.Store[resource.DeploymentSpec, resource.DeploymentStatus]
	envs        store.Store[resource.EnvironmentSpec, resource.EnvironmentStatus]
	comps       store.Store[resource.ComponentSpec, resource.ComponentStatus]
	apps        store.Store[resource.ApplicationSpec, resource.ApplicationStatus]
	provider    DeploymentProvider
	// secrets and values resolve secret variables (UseSecrets; spec 026).
	secrets store.Store[resource.SecretSpec, resource.SecretStatus]
	values  SecretsProvider
	// deliveries, when set, advances delivery records after each pass
	// (TrackDeliveries; spec 030).
	deliveries *DeliveryTracker
	// authz and revoke give and take away workload identities' access
	// (UseIdentity; spec 036); identities is who has one (WatchAccess).
	authz      WorkloadAuthorizer
	revoke     RevokeIdentityFunc
	identities identityIndex
	// writers is the Secrets each identity was given write access to
	// (WorkloadMayWrite).
	writers writerIndex
	// filesSupport says whether pods can mount secret files
	// (UseSecretFiles; spec 036), and fileChecks remembers each
	// Deployment's last key check.
	filesSupport SecretFilesSupport
	fileChecks   fileCheckCache
	// volumes are apps' Volumes (UseVolumes; spec 032).
	volumes store.Store[resource.VolumeSpec, resource.VolumeStatus]
	// points are the backups that may have an app stopped (UseBackups).
	points store.Store[resource.RecoveryPointSpec, resource.RecoveryPointStatus]
	// restoredImages holds the app of a source Component whose image may
	// not have come back with a restore (UseRestoredImages; spec 038).
	restoredImages *RestoredImages
	// restoredReleases holds a Deployment until its Component's releases
	// are back from a restore (UseRestoredReleases; spec 038).
	restoredReleases *RestoredReleases
	now              func() time.Time
	// numbers, when set, gives each release that runs its number.
	numbers ReleaseNumberer
	// addresses, when set, gives each open port a name of its own
	// (UseAddresses; spec 035 T040), and projects tells two apart.
	addresses AddressBook
	reserved  func(label string) bool // the platform's own form, never an app's
	projects  store.Store[resource.ProjectSpec, resource.ProjectStatus]
}

// ReleaseNumberer gives a release its number within its Component, once
// (spec 035 T006: "version 14").
type ReleaseNumberer interface {
	Number(ctx context.Context, componentID, release string) error
}

// NumberReleases records each release's number when it first runs.
func (r *DeploymentReconciler) NumberReleases(n ReleaseNumberer) *DeploymentReconciler {
	r.numbers = n
	return r
}

func NewDeploymentReconciler(
	deployments store.Store[resource.DeploymentSpec, resource.DeploymentStatus],
	envs store.Store[resource.EnvironmentSpec, resource.EnvironmentStatus],
	comps store.Store[resource.ComponentSpec, resource.ComponentStatus],
	apps store.Store[resource.ApplicationSpec, resource.ApplicationStatus],
	provider DeploymentProvider,
) *DeploymentReconciler {
	return &DeploymentReconciler{deployments: deployments, envs: envs, comps: comps, apps: apps, provider: provider}
}

var _ Reconciler = (*DeploymentReconciler)(nil)

func (r *DeploymentReconciler) Reconcile(ctx context.Context, ref graph.ResourceRef) error {
	d, err := r.deployments.Get(ctx, ref.ID)
	if errors.Is(err, store.ErrNotFound) {
		r.identities.note(ref.ID, false)
		r.writers.forget(ref.ID)
		r.fileChecks.forget(ref.ID)
		// Undeployed by the approval's clean-up; its Volumes keep their
		// data, attached to nothing.
		return r.releaseVolumes(ctx, ref.ID)
	}
	if err != nil {
		return err
	}
	r.identities.note(d.Metadata.ID, d.Spec.IdentityOn() || heldPrincipal(d) != "")
	d, held, err := r.settleStop(ctx, d)
	if err != nil {
		return err
	}
	if held {
		return RequeueAfter{}
	}
	obs, err := r.observe(ctx, d)
	if err != nil {
		return err
	}
	if !d.Spec.IdentityOn() && heldPrincipal(d) != "" {
		obs.identity = r.removeIdentity(ctx, d, obs.deployed)
	}
	r.noteWriters(d, obs.identity)
	starting, err := r.starting(ctx, d, &obs)
	if err != nil {
		return err
	}
	converging := starting || !obs.Ready && (obs.Reason == ReasonProgressing || obs.Reason == ReasonProviderNotReady || obs.Reason == ReasonWaitingForComponent ||
		obs.Reason == ReasonSecretEnvPending || obs.Reason == ReasonSecretReadFailed || obs.Reason == ReasonIdentityPending ||
		obs.Reason == ReasonVolumesPending)
	converging = converging || len(obs.volumes.detaching) > 0
	// A turned-off identity still being removed is retried early too.
	converging = converging || (obs.identity.resolved && obs.identity.status != nil && !d.Spec.IdentityOn())
	// A Ready whose rollout isn't confirmed yet is still converging: the
	// pass that confirms it records the release and the deploy's readyAt.
	// One that's never confirmed (a rollout stuck with a Pending surge pod)
	// costs only the engine's early re-checks of one resync interval
	// (scheduleEarly's backoff), then rides resync; its record times out
	// at the deploy deadline (RP-159).
	converging = converging || (obs.Ready && (obs.RolloutPending || obs.EndpointsPending))
	err = r.setState(ctx, d, obs)
	r.trackDelivery(ctx, d, obs)
	if err == nil {
		// Written first, so the condition says it failed; returned so the
		// engine logs the cause and retries.
		if failed := errors.Join(obs.identity.err, obs.files.err); failed != nil {
			return failed
		}
	}
	return requeueWhen(err, converging)
}

func (r *DeploymentReconciler) observe(ctx context.Context, d resource.Deployment) (DeploymentObservation, error) {
	if err := resource.ValidateDeploymentSpec(d.Spec); err != nil {
		return DeploymentObservation{Reason: ReasonInvalidSpec, Message: err.Error()}, nil
	}
	envID := ownerOf(d.Metadata, resource.KindEnvironment)
	if envID == "" {
		return DeploymentObservation{Reason: ReasonInvalidSpec, Message: "a Deployment is owned by the Environment it runs in"}, nil
	}
	env, err := r.envs.Get(ctx, envID)
	if errors.Is(err, store.ErrNotFound) {
		return DeploymentObservation{Reason: ReasonInvalidSpec, Message: fmt.Sprintf("Environment %s not found", envID)}, nil
	}
	if err != nil {
		return DeploymentObservation{}, err
	}
	comp, err := r.comps.Get(ctx, d.Spec.Component)
	if errors.Is(err, store.ErrNotFound) {
		return DeploymentObservation{Reason: ReasonWaitingForComponent, Message: fmt.Sprintf("Component %s not found", d.Spec.Component)}, nil
	}
	if err != nil {
		return DeploymentObservation{}, err
	}
	appID := ownerOf(comp.Metadata, resource.KindApplication)
	app, err := r.apps.Get(ctx, appID)
	if errors.Is(err, store.ErrNotFound) {
		return DeploymentObservation{Reason: ReasonWaitingForComponent, Message: fmt.Sprintf("the Component's Application %s not found", appID)}, nil
	}
	if err != nil {
		return DeploymentObservation{}, err
	}
	// Deploying stays inside a subscription: the Component's Application
	// and the Environment belong to the same Project.
	if p, q := ownerOf(app.Metadata, resource.KindProject), ownerOf(env.Metadata, resource.KindProject); p == "" || p != q {
		return DeploymentObservation{Reason: ReasonUnsupported,
			Message: "the Component's Application and the Environment must belong to the same Project"}, nil
	}
	// The identity's access is made current before anything can make the
	// pass wait (spec 036): a removed role assignment mustn't wait for a
	// release.
	id, err := r.resolveIdentity(ctx, comp, env, d)
	if err != nil {
		return DeploymentObservation{}, err
	}
	obs, err := r.run(ctx, app, comp, env, d, &id)
	if err != nil {
		return DeploymentObservation{}, err
	}
	obs.identity = id
	return obs, nil
}

// run deploys d once its Component, secret variables and identity allow
// it. It may change id's condition after Deploy.
func (r *DeploymentReconciler) run(ctx context.Context, app resource.Application, comp resource.Component, env resource.Environment, d resource.Deployment, id *identityResult) (DeploymentObservation, error) {
	if c := findCondition(comp.Status.Conditions, conditionReady); c == nil || c.Status != resource.ConditionTrue {
		// Say why, in the Component's own words: right after a restart it's
		// often only that the platform can't be read yet, not that there's
		// no release.
		why := "it has no release yet"
		if c != nil && c.Reason != "" {
			why = "it isn't ready (" + c.Reason + ")"
		}
		return DeploymentObservation{Reason: ReasonWaitingForComponent, Message: fmt.Sprintf("waiting for Component %s: %s", comp.Metadata.ID, why)}, nil
	}
	// After a restore its image may not be there yet. The Component says
	// so too, once its reconciler has seen it: this holds the app before.
	if comp.Spec.Source != nil {
		why, held, err := r.restoredImages.Held(ctx, comp.Metadata.ID, d.Spec.Release)
		if err != nil {
			return DeploymentObservation{}, err
		}
		if held {
			return DeploymentObservation{Reason: ReasonWaitingForComponent, Message: fmt.Sprintf("waiting for Component %s: %s", comp.Metadata.ID, why)}, nil
		}
	}
	// After a restore its releases come back from the backup first.
	why, held, err := r.restoredReleases.Held(ctx, comp.Metadata.ID)
	if err != nil {
		return DeploymentObservation{}, err
	}
	if held {
		return DeploymentObservation{Reason: ReasonWaitingForComponent, Message: fmt.Sprintf("waiting for Component %s: %s", comp.Metadata.ID, why)}, nil
	}
	// A source Component is released with the image its own reconciler
	// resolved from its builds; it's Ready only once it has one.
	run, ok := runnable(comp, comp.Status.Image, comp.Status.ImagePort)
	if !ok {
		return DeploymentObservation{Reason: ReasonWaitingForComponent,
			Message: fmt.Sprintf("waiting for Component %s: it has no built image yet", comp.Metadata.ID)}, nil
	}
	sec, err := r.resolveSecretEnv(ctx, run, env, d)
	if err != nil {
		return DeploymentObservation{}, err
	}
	files, err := r.checkSecretFiles(ctx, run, d, *id)
	if err != nil {
		return DeploymentObservation{}, err
	}
	var vols volumesResult
	settle := func(obs DeploymentObservation) DeploymentObservation {
		obs.volumes = vols
		obs.secretEnvResolved, obs.secretEnv, obs.secretEnvVersion = true, sec.cond, sec.held
		obs.files = files
		return obs
	}
	if !sec.deploy {
		// The secret variables can't be delivered: nothing changes on the
		// platform, so the workload keeps what it last had.
		files = files.notDeployed()
		return settle(DeploymentObservation{Reason: sec.cond.Reason, Message: sec.cond.Message}), nil
	}
	if !id.deploy {
		// Nor can the identity: the pods keep the identity they have.
		files = files.notDeployed()
		return settle(DeploymentObservation{Reason: id.cond.Reason, Message: id.cond.Message}), nil
	}
	if vols, err = r.resolveVolumes(ctx, comp, env, d); err != nil {
		return DeploymentObservation{}, err
	}
	if !vols.deploy {
		files = files.notDeployed()
		return settle(DeploymentObservation{Reason: vols.cond.Reason, Message: vols.cond.Message}), nil
	}
	// The files' source is given to the platform only now, when Deploy
	// runs: pods held back keep what they mount.
	if files = r.applySecretFiles(ctx, run, env, d, files); !files.deploy {
		return settle(DeploymentObservation{Reason: files.cond.Reason, Message: files.cond.Message}), nil
	}
	pod := id.pod
	if pod != nil && files.pod != nil {
		withFiles := *pod
		withFiles.Files = files.pod
		pod = &withFiles
	}
	addresses, err := r.appAddresses(ctx, run, env, d)
	if err != nil {
		return DeploymentObservation{}, err
	}
	obs, err := r.provider.Deploy(ctx, app, run, env, d, DeployExtras{SecretEnvVersion: sec.deployVersion, Identity: pod,
		Volumes: vols.mounts, DetachClaims: vols.claims(), Addresses: addresses})
	if err != nil {
		vols.resolved = false // what the pods mount isn't known
	}
	if errors.Is(err, ErrProviderNotReady) {
		files = files.notDeployed()
		return settle(DeploymentObservation{Reason: ReasonProviderNotReady, Message: providerNotReadyMessage(applicationPlatformCapability)}), nil
	}
	if err != nil {
		files = files.notDeployed()
		return settle(DeploymentObservation{Reason: ReasonEnsureFailed, Message: err.Error()}), nil
	}
	if obs.Reason == ReasonUnsupported && obs.ReleaseMissing && d.Spec.Release != "" {
		// A pinned release that doesn't exist: after a restore, say when
		// the backup is why.
		missing, err := r.restoredReleases.notInBackup(ctx, comp, d.Spec.Release)
		if err != nil {
			return DeploymentObservation{}, err
		}
		if missing {
			obs.Reason, obs.Message = ReasonReleaseNotRestored, fmt.Sprintf(
				"release %q isn't on the platform, and the platform backup this install was restored from didn't hold it: pin one of the Component's releases, or none to release its current spec", d.Spec.Release)
		}
	}
	files = r.removeSecretFiles(ctx, run, env, d, files.afterDeploy(obs), true)
	vols = r.settleVolumes(ctx, d, vols, obs)
	obs = settle(obs)
	obs.deployed = true
	if obs.Image == comp.Status.Image { // a pinned release may run another
		obs.imagePort = comp.Status.ImagePort
	}
	if obs.Reason == ReasonNeedsNewRelease {
		// Only secret variables this Deploy was giving are held back: an
		// identity alone can make a release too old.
		if sec.deployVersion != "" && !obs.ReleaseLacksOnlyIdentity {
			obs.secretEnv = secretEnvCond(resource.ConditionFalse, ReasonNeedsNewRelease, obs.Message)
		}
		if id.pod != nil {
			// The release predates identities, so the platform applied
			// nothing that depends on one (plan decision 3).
			id.cond = identityCond(resource.ConditionFalse, ReasonNeedsNewRelease, obs.Message)
		}
	} else if sec.cond != nil && sec.cond.Status != resource.ConditionTrue && obs.Ready {
		// Running, but its secret variables aren't in place yet (spec 026
		// item 5: not Ready without them).
		obs.Ready, obs.Reason, obs.Message = false, sec.cond.Reason, sec.cond.Message
	} else if d.Spec.IdentityOn() && id.cond != nil && id.cond.Status != resource.ConditionTrue && obs.Ready {
		// Running, but without its identity yet (plan decision 11).
		obs.Ready, obs.Reason, obs.Message = false, id.cond.Reason, id.cond.Message
	} else if c := files.cond; c != nil && c.Status != resource.ConditionTrue && obs.Ready && !files.remove {
		// Running, but without its secret files (plan decision 5: not
		// Ready unless they're delivered).
		obs.Ready, obs.Reason, obs.Message = false, c.Reason, c.Message
	}
	return obs, nil
}

// setState writes the Ready Condition, the running release, its history
// and the endpoints, only when one of them changes (message churn alone
// isn't a change).
func (r *DeploymentReconciler) setState(ctx context.Context, d resource.Deployment, obs DeploymentObservation) error {
	ready := resource.Condition{Type: conditionReady, Status: readyStatus(obs.Ready), Reason: obs.Reason, Message: obs.Message, LastTransitionTime: time.Now()}
	release, history := d.Status.Release, d.Status.History
	// A release is recorded as running, and the one before it as history
	// (what may be rolled back to), only once its rollout is confirmed:
	// right after a write the platform can report the previous rollout's
	// Ready (seen on kind: a release whose image never pulled was recorded
	// as having run, and offered for rollback).
	if obs.Release != "" && obs.Ready && !obs.RolloutPending {
		release = obs.Release
		history = resource.RecordRelease(d.Status.History, d.Status.Release, obs.Release)
	}
	// Without a release in the observation (waiting for the Component, an
	// invalid spec) nothing is known to have changed, so it's left as it was.
	rollingOut := d.Status.RollingOut
	if obs.Release != "" {
		rollingOut = obs.Release
	}
	if rollingOut == release {
		rollingOut = ""
	}
	releasedAt := d.Status.ReleasedAt
	if release != d.Status.Release {
		// Numbered before it's recorded as running, so it's never shown
		// without its number; a failure is retried with the pass.
		if r.numbers != nil {
			if err := r.numbers.Number(ctx, d.Spec.Component, release); err != nil {
				return err
			}
		}
		now := time.Now().UTC()
		releasedAt = &now
	}
	var endpoints []resource.ComponentEndpointStatus
	if obs.Ready {
		endpoints = obs.Endpoints
	}
	// A pass that never got as far as secret variables (waiting for the
	// Component, an invalid spec) leaves their condition and version as
	// they were: the version is what the platform holds, and removing the
	// last variable relies on it.
	secretCond, secretVersion := findCondition(d.Status.Conditions, conditionSecretEnvDelivered), d.Status.SecretEnvVersion
	if obs.secretEnvResolved {
		secretCond, secretVersion = obs.secretEnv, obs.secretEnvVersion
	}
	// Likewise the identity (spec 036): its principal ID is the API's, and
	// a pass that didn't get as far leaves it, and its condition, alone.
	idCond, idStatus := findCondition(d.Status.Conditions, conditionIdentityReady), d.Status.Identity
	if obs.identity.resolved {
		idCond, idStatus = obs.identity.cond, obs.identity.status
	}
	// And the secret files: a pass that didn't decide them, or whose last
	// file's source isn't removed yet, leaves them as they were.
	fileCond, fileStatus := findCondition(d.Status.Conditions, conditionSecretFilesDelivered), d.Status.SecretFiles
	if obs.files.resolved {
		fileCond, fileStatus = obs.files.cond, obs.files.status
	}
	volCond := findCondition(d.Status.Conditions, conditionVolumesReady)
	if obs.volumes.resolved {
		volCond = obs.volumes.cond
	}
	answerCond := answering(d, obs)
	if !obs.started && optionalCondUnchanged(d.Status.Conditions, conditionAnswering, answerCond) && conditionUnchanged(d.Status.Conditions, ready) && release == d.Status.Release && rollingOut == d.Status.RollingOut &&
		optionalCondUnchanged(d.Status.Conditions, conditionVolumesReady, volCond) &&
		slices.Equal(history, d.Status.History) && endpointsEqual(endpoints, d.Status.Endpoints) &&
		secretEnvUnchanged(d.Status.Conditions, secretCond) && secretVersion == d.Status.SecretEnvVersion &&
		optionalCondUnchanged(d.Status.Conditions, conditionIdentityReady, idCond) && identityStatusEqual(idStatus, d.Status.Identity) &&
		optionalCondUnchanged(d.Status.Conditions, conditionSecretFilesDelivered, fileCond) && secretFilesStatusEqual(fileStatus, d.Status.SecretFiles) {
		return nil
	}
	d.Status.Conditions = upsertCondition(d.Status.Conditions, keepTransitionTime(d.Status.Conditions, ready))
	d.Status.Conditions = setOptionalCond(d.Status.Conditions, conditionSecretEnvDelivered, secretCond)
	d.Status.Conditions = setOptionalCond(d.Status.Conditions, conditionIdentityReady, idCond)
	d.Status.Conditions = setOptionalCond(d.Status.Conditions, conditionSecretFilesDelivered, fileCond)
	d.Status.Conditions = setOptionalCond(d.Status.Conditions, conditionVolumesReady, volCond)
	d.Status.Conditions = setOptionalCond(d.Status.Conditions, conditionAnswering, answerCond)
	d.Status.SecretEnvVersion = secretVersion
	if obs.started {
		d.Status.StartingSince = nil
	}
	d.Status.Identity = idStatus
	d.Status.SecretFiles = fileStatus
	d.Status.Release, d.Status.ReleasedAt, d.Status.History, d.Status.Endpoints = release, releasedAt, history, endpoints
	d.Status.RollingOut = rollingOut
	_, err := r.deployments.Update(ctx, d)
	if errors.Is(err, store.ErrConflict) {
		// Edited while the platform was asked: the edit's own reconcile
		// observes again and writes the state (as setReady does for
		// packages).
		return nil
	}
	return err
}

// conditionAnswering is False on a Deployment that runs with nothing
// listening on an open port, and absent otherwise (spec 035 T041).
const (
	conditionAnswering     = "Answering"
	ReasonNothingListening = "NothingListening"
)

// answering is d's Answering condition after obs: none while it isn't
// Ready, which says more. When obs can't tell, it's as it was for the same
// release, and none for another.
func answering(d resource.Deployment, obs DeploymentObservation) *resource.Condition {
	switch {
	case !obs.Ready:
		return nil
	case !obs.AnswerKnown && obs.Release == d.Status.Release:
		return findCondition(d.Status.Conditions, conditionAnswering)
	case !obs.AnswerKnown || obs.SilentPort == 0:
		return nil
	}
	msg := fmt.Sprintf("Nothing answers on port %d.", obs.SilentPort)
	if obs.imagePort != 0 && obs.imagePort != obs.SilentPort {
		msg += fmt.Sprintf(" The image says it listens on %d.", obs.imagePort)
	}
	return &resource.Condition{Type: conditionAnswering, Status: resource.ConditionFalse, Reason: ReasonNothingListening, Message: msg, LastTransitionTime: time.Now()}
}

func ownerOf(m resource.Metadata, kind resource.Kind) string {
	for _, o := range m.OwnerRefs {
		if o.Kind == kind {
			return o.ID
		}
	}
	return ""
}

// ProjectReconciler writes each Project's pipeline to the platform.
type ProjectReconciler struct {
	projects store.Store[resource.ProjectSpec, resource.ProjectStatus]
	provider DeploymentProvider
	envs     store.Store[resource.EnvironmentSpec, resource.EnvironmentStatus]
}

// DropDeletedStages also repairs a promotion order that names an
// Environment deleted before its clean-up did that (spec 035).
func (r *ProjectReconciler) DropDeletedStages(envs store.Store[resource.EnvironmentSpec, resource.EnvironmentStatus]) *ProjectReconciler {
	r.envs = envs
	return r
}

func NewProjectReconciler(projects store.Store[resource.ProjectSpec, resource.ProjectStatus], provider DeploymentProvider) *ProjectReconciler {
	return &ProjectReconciler{projects: projects, provider: provider}
}

var _ Reconciler = (*ProjectReconciler)(nil)

func (r *ProjectReconciler) Reconcile(ctx context.Context, ref graph.ResourceRef) error {
	p, err := r.projects.Get(ctx, ref.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil // the pipeline goes with the approval's clean-up
	}
	if err != nil {
		return err
	}
	if r.envs != nil {
		if p, err = dropGoneStages(ctx, r.projects, r.envs, p); err != nil {
			return err
		}
	}
	ready := resource.Condition{Type: conditionReady, Status: resource.ConditionTrue, Reason: ReasonDeployed, Message: "pipeline in place", LastTransitionTime: time.Now()}
	if err := resource.ValidatePipeline(p.Spec.Pipeline); err != nil {
		ready = resource.Condition{Type: conditionReady, Status: resource.ConditionFalse, Reason: ReasonInvalidSpec, Message: err.Error(), LastTransitionTime: time.Now()}
	} else if err := r.provider.EnsurePipeline(ctx, p); errors.Is(err, ErrProviderNotReady) {
		ready = resource.Condition{Type: conditionReady, Status: resource.ConditionFalse, Reason: ReasonProviderNotReady, Message: providerNotReadyMessage(applicationPlatformCapability), LastTransitionTime: time.Now()}
	} else if err != nil {
		return err
	}
	if conditionUnchanged(p.Status.Conditions, ready) {
		return nil
	}
	p.Status.Conditions = upsertCondition(p.Status.Conditions, keepTransitionTime(p.Status.Conditions, ready))
	_, err = r.projects.Update(ctx, p)
	return err
}

// Clean-up for the approval reconciler (spec 019), by kind: what each
// removed record ran on the platform.

// UndeployCleanup stops a removed Deployment running and, when it had a
// workload identity (ref.PrincipalID, spec 036), removes the identity's
// access, role assignments and platform identity, as turning it off would
// (plan decision 8). Each step runs even when another fails, and each
// counts missing as done, so the clean-up is retried as a whole. revoke may
// be nil where identities aren't wired.
func UndeployCleanup(provider DeploymentProvider, revoke RevokeIdentityFunc) CleanupFunc {
	return func(ctx context.Context, ref resource.ApprovalRef) error {
		// The provider finds what to remove by the Deployment's ID alone, so
		// a damaged LastSpec can't strand the clean-up.
		d := resource.Deployment{Metadata: resource.Metadata{ID: ref.ID, Name: ref.Name}}
		err := provider.Undeploy(ctx, d)
		if ref.PrincipalID == "" || revoke == nil {
			return err
		}
		errs := []error{err, revoke(ctx, ref.PrincipalID, fmt.Sprintf("Deployment %s was deleted", ref.ID))}
		if ip, ok := provider.(IdentityProvider); ok {
			// Its Component may be gone with it: the identity is found by
			// the Deployment's ID and last spec.
			_ = json.Unmarshal(ref.LastSpec, &d.Spec)
			comp := resource.Component{Metadata: resource.Metadata{ID: d.Spec.Component}}
			if err := ip.DeleteIdentity(ctx, comp, d); err != nil && !errors.Is(err, ErrIdentityUnsupported) {
				errs = append(errs, fmt.Errorf("remove Deployment %s's platform identity: %w", ref.ID, err))
			}
		}
		return errors.Join(errs...)
	}
}

// EnvironmentCleanup removes a removed Environment from its Project's
// promotion order, and from the platform.
func EnvironmentCleanup(provider DeploymentProvider, projects store.Store[resource.ProjectSpec, resource.ProjectStatus], envs store.Store[resource.EnvironmentSpec, resource.EnvironmentStatus]) CleanupFunc {
	return func(ctx context.Context, ref resource.ApprovalRef) error {
		all, err := projects.List(ctx, store.ListOptions{})
		if err != nil {
			return err
		}
		for _, p := range all {
			if !slices.Contains(p.Spec.Pipeline.Environments(), ref.ID) {
				continue
			}
			if _, err := dropGoneStages(ctx, projects, envs, p); err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
		}
		return provider.DeleteEnvironment(ctx, resource.Environment{Metadata: resource.Metadata{ID: ref.ID, Name: ref.Name}})
	}
}

// dropGoneStages takes Environments that no longer exist out of p's
// promotion order: while it names one, the API refuses every change to it.
func dropGoneStages(ctx context.Context, projects store.Store[resource.ProjectSpec, resource.ProjectStatus], envs store.Store[resource.EnvironmentSpec, resource.EnvironmentStatus], p resource.Project) (_ resource.Project, err error) {
	changed := false
	for _, id := range p.Spec.Pipeline.Environments() {
		if _, err := envs.Get(ctx, id); errors.Is(err, store.ErrNotFound) {
			p.Spec.Pipeline, changed = p.Spec.Pipeline.Without(id), true
		} else if err != nil {
			return p, err
		}
	}
	if !changed {
		return p, nil
	}
	if p, err = projects.Update(ctx, p); err != nil {
		return p, fmt.Errorf("take deleted Environments out of the promotion order: %w", err)
	}
	return p, nil
}

// PipelineCleanup removes a removed Project's pipeline.
func PipelineCleanup(provider DeploymentProvider) CleanupFunc {
	return func(ctx context.Context, ref resource.ApprovalRef) error {
		return provider.DeletePipeline(ctx, ref.ID)
	}
}
