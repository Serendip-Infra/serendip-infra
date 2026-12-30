package openchoreo

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// Environments, pipelines, releases and Deployments (spec 020 plan
// decision 2, T001 spike findings 1-5, T005).
//
// Serendip owns every release and every binding: Components are created
// with autoDeploy off, so the platform neither makes releases nor binds
// them itself, and a Serendip Deployment is the only thing that runs a
// Component anywhere. A release is the platform's own snapshot shape,
// {componentType, owner, workload}, named after its content.

var _ reconcile.DeploymentProvider = (*Provider)(nil)

// EnsureEnvironment makes env exist on the default data plane.
func (p *Provider) EnsureEnvironment(ctx context.Context, env resource.Environment) error {
	if err := p.giveEnvironment(ctx, env.Metadata.ID); err != nil {
		return err
	}
	_, err := apply(ctx, p.client, namespacedPath("environments"), kubernetes.Object{
		APIVersion: apiVersion, Kind: "Environment",
		Metadata: kubernetes.ObjectMeta{Name: p.environmentObjectName(env.Metadata.ID), Namespace: ControlPlaneNamespace,
			Labels: serendipLabels(env.Metadata.ID, env.Metadata.Name)},
		Spec: mustJSON(map[string]any{
			"dataPlaneRef": map[string]string{"kind": "DataPlane", "name": DefaultDataPlaneName},
			"isProduction": false,
		}),
	})
	return err
}

// DeleteEnvironment removes env's platform Environment.
func (p *Provider) DeleteEnvironment(ctx context.Context, env resource.Environment) error {
	return p.deleteIgnoringNotFound(ctx, namespacedPath("environments")+"/"+p.environmentObjectName(env.Metadata.ID))
}

// EnsurePipeline writes project's promotion order as its DeploymentPipeline.
// The platform doesn't enforce it (T001 finding 2); Serendip does. An empty
// pipeline is accepted (verified on 1.3.1).
func (p *Provider) EnsurePipeline(ctx context.Context, project resource.Project) error {
	for _, path := range project.Spec.Pipeline.Paths {
		for _, env := range append([]string{path.From}, path.To...) {
			if err := p.giveEnvironment(ctx, env); err != nil {
				return err
			}
		}
	}
	_, err := apply(ctx, p.client, namespacedPath("deploymentpipelines"), p.pipelineObject(project.Metadata.ID, project.Metadata.Name, project.Spec.Pipeline))
	return err
}

func (p *Provider) pipelineObject(projectID, name string, pl resource.Pipeline) kubernetes.Object {
	paths := make([]any, 0, len(pl.Paths))
	for _, path := range pl.Paths {
		targets := make([]any, 0, len(path.To))
		for _, t := range path.To {
			targets = append(targets, map[string]string{"kind": "Environment", "name": p.environmentObjectName(t)})
		}
		paths = append(paths, map[string]any{
			"sourceEnvironmentRef":  map[string]string{"kind": "Environment", "name": p.environmentObjectName(path.From)},
			"targetEnvironmentRefs": targets,
		})
	}
	return kubernetes.Object{
		APIVersion: apiVersion, Kind: "DeploymentPipeline",
		Metadata: kubernetes.ObjectMeta{Name: pipelineName(projectID), Namespace: ControlPlaneNamespace,
			Labels: serendipLabels(projectID, name)},
		Spec: mustJSON(map[string]any{"promotionPaths": paths}),
	}
}

// releaseSpec is a ComponentRelease's spec. The workload carries no owner
// (the CRD refuses one; T005 spike).
type releaseSpec struct {
	ComponentType releaseComponentType `json:"componentType"`
	Owner         ownerRef             `json:"owner"`
	Workload      releaseWorkload      `json:"workload"`
}

type releaseComponentType struct {
	Kind string          `json:"kind"`
	Name string          `json:"name"`
	Spec json.RawMessage `json:"spec"`
}

type releaseWorkload struct {
	Container    workloadContainer           `json:"container"`
	Endpoints    map[string]workloadEndpoint `json:"endpoints,omitempty"`
	Dependencies *workloadDependencies       `json:"dependencies,omitempty"`
}

// componentProject is the platform project of a Component's Application,
// named by now.
func (p *Provider) componentProject(ctx context.Context, comp resource.Component) (string, error) {
	for _, o := range comp.Metadata.OwnerRefs {
		if o.Kind == resource.KindApplication {
			if err := p.giveProject(ctx, o.ID); err != nil {
				return "", err
			}
			return p.projectName(o.ID), nil
		}
	}
	return "", fmt.Errorf("component %s has no Application owner", comp.Metadata.ID)
}

// CreateRelease snapshots comp's current spec, with the component type as
// it is now, as a release. The same content gives the same name, so this
// is idempotent.
func (p *Provider) CreateRelease(ctx context.Context, comp resource.Component) (reconcile.Release, error) {
	project, err := p.componentProject(ctx, comp)
	if err != nil {
		return reconcile.Release{}, err
	}
	obj, err := p.createRelease(ctx, project, comp)
	if err != nil {
		return reconcile.Release{}, err
	}
	return releaseOf(obj), nil
}

// createRelease returns the release object, existing or applied.
func (p *Provider) createRelease(ctx context.Context, project string, comp resource.Component) (kubernetes.Object, error) {
	if err := p.giveComponent(ctx, comp); err != nil {
		return kubernetes.Object{}, err
	}
	typeName := componentTypeWorkload + "/" + componentTypeName
	ct, err := p.client.Get(ctx, clusterPath("clustercomponenttypes")+"/"+componentTypeName)
	if err != nil {
		return kubernetes.Object{}, fmt.Errorf("get the component type %s: %w", componentTypeName, err)
	}
	name := p.componentName(comp.Metadata.ID)
	w := p.desiredWorkload(project, name, comp.Spec)
	spec := releaseSpec{
		ComponentType: releaseComponentType{Kind: "ClusterComponentType", Name: typeName, Spec: ct.Spec},
		Owner:         ownerRef{ProjectName: project, ComponentName: name},
		Workload:      releaseWorkload{Container: w.Container, Endpoints: w.Endpoints, Dependencies: w.Dependencies},
	}
	content, err := json.Marshal(spec)
	if err != nil {
		return kubernetes.Object{}, fmt.Errorf("encode the release of %s: %w", name, err)
	}
	if traced, ok := withTraceEnv(spec.Workload.Container, p.TraceEndpoint(), comp); ok {
		// A release that already exists without the variables is kept:
		// they join the Component's next new release, so tracing's install
		// doesn't roll every running Component (specs/025-networking plan
		// decision 11).
		existing, err := p.client.Get(ctx, namespacedPath("componentreleases")+"/"+p.releaseObjectName(comp.Metadata.ID, content))
		if err == nil {
			return existing, nil
		}
		if !errors.Is(err, kubernetes.ErrNotFound) {
			return kubernetes.Object{}, fmt.Errorf("get the release of %s: %w", name, err)
		}
		spec.Workload.Container = traced
		if content, err = json.Marshal(spec); err != nil {
			return kubernetes.Object{}, fmt.Errorf("encode the release of %s: %w", name, err)
		}
	}
	relName := p.releaseObjectName(comp.Metadata.ID, content)
	obj, err := apply(ctx, p.client, namespacedPath("componentreleases"), kubernetes.Object{
		APIVersion: apiVersion, Kind: "ComponentRelease",
		Metadata: kubernetes.ObjectMeta{Name: relName, Namespace: ControlPlaneNamespace,
			Labels: serendipLabels(comp.Metadata.ID, comp.Metadata.Name)},
		Spec: content,
	})
	if err != nil {
		return kubernetes.Object{}, err
	}
	return obj, nil
}

func releaseOf(obj kubernetes.Object) reconcile.Release {
	r := reconcile.Release{Name: obj.Metadata.Name, Created: releaseCreated(obj)}
	var s struct {
		Workload struct {
			Container struct {
				Image string `json:"image"`
			} `json:"container"`
		} `json:"workload"`
	}
	if json.Unmarshal(obj.Spec, &s) == nil {
		r.Image = s.Workload.Container.Image
	}
	return r
}

// Releases lists comp's releases, newest first: Serendip's, and any the
// platform made before Serendip took them over (those carry no labels, so
// the list is the namespace's, filtered here; RP-029). Creation times have
// one-second resolution: releases made within the same second come in name
// order.
func (p *Provider) Releases(ctx context.Context, comp resource.Component) ([]reconcile.Release, error) {
	name := p.componentName(comp.Metadata.ID)
	all, err := p.client.List(ctx, namespacedPath("componentreleases"))
	if err != nil {
		return nil, fmt.Errorf("list releases: %w", err)
	}
	var out []reconcile.Release
	for _, obj := range all {
		var s struct {
			Owner ownerRef `json:"owner"`
		}
		if json.Unmarshal(obj.Spec, &s) != nil || s.Owner.ComponentName != name {
			continue
		}
		out = append(out, releaseOf(obj))
	}
	slices.SortFunc(out, func(a, b reconcile.Release) int {
		if c := b.Created.Compare(a.Created); c != 0 {
			return c
		}
		return cmp.Compare(b.Name, a.Name)
	})
	return out, nil
}

// annotationCreated keeps, on a release put back after a restore, when the
// platform first made it, so the Component's releases keep their order
// (spec 038 plan decision 13). RFC 3339 with nanoseconds.
const annotationCreated = "serendip.dev/created"

// releaseCreated is when obj was first made: its annotation when a restore
// put it back, else its creation time.
func releaseCreated(obj kubernetes.Object) time.Time {
	if t, err := time.Parse(time.RFC3339Nano, obj.Metadata.Annotations[annotationCreated]); err == nil && !t.IsZero() {
		return t
	}
	t, _ := time.Parse(time.RFC3339, obj.Metadata.CreationTimestamp)
	return t
}

var _ reconcile.ReleaseKeeper = (*Provider)(nil)

// SaveReleases answers every release of comps, for a platform backup:
// Serendip's and any the platform made before (as Releases lists them).
func (p *Provider) SaveReleases(ctx context.Context, comps []resource.Component) ([]resource.SavedRelease, error) {
	byName := make(map[string]string, len(comps))
	for _, c := range comps {
		byName[p.componentName(c.Metadata.ID)] = c.Metadata.ID
	}
	all, err := p.client.List(ctx, namespacedPath("componentreleases"))
	if err != nil {
		return nil, fmt.Errorf("list releases: %w", err)
	}
	var out []resource.SavedRelease
	for _, obj := range all {
		var s struct {
			Owner ownerRef `json:"owner"`
		}
		if json.Unmarshal(obj.Spec, &s) != nil {
			continue
		}
		id, ok := byName[s.Owner.ComponentName]
		if !ok || len(obj.Spec) == 0 {
			continue
		}
		out = append(out, resource.SavedRelease{Component: id, Name: obj.Metadata.Name, Created: releaseCreated(obj).UTC(), Image: releaseOf(obj).Image, Content: obj.Spec})
	}
	return out, nil
}

// PutReleases applies comp's saved releases with their names and content
// unchanged. One there already is left as it is: a release is named after
// its content, and the platform may have status on it.
func (p *Provider) PutReleases(ctx context.Context, comp resource.Component, rs []resource.SavedRelease) error {
	name := p.componentName(comp.Metadata.ID)
	// All are checked before any is written.
	for _, r := range rs {
		var s struct {
			Owner ownerRef `json:"owner"`
		}
		if err := json.Unmarshal(r.Content, &s); err != nil || s.Owner.ComponentName != name {
			return fmt.Errorf("release %s from the backup isn't one of component %s's", r.Name, comp.Metadata.ID)
		}
	}
	for _, r := range rs {
		_, err := p.client.Get(ctx, namespacedPath("componentreleases")+"/"+r.Name)
		if err == nil {
			continue
		}
		if !errors.Is(err, kubernetes.ErrNotFound) {
			return fmt.Errorf("get release %s: %w", r.Name, err)
		}
		meta := kubernetes.ObjectMeta{Name: r.Name, Namespace: ControlPlaneNamespace, Labels: serendipLabels(comp.Metadata.ID, comp.Metadata.Name)}
		if !r.Created.IsZero() {
			meta.Annotations = map[string]string{annotationCreated: r.Created.UTC().Format(time.RFC3339Nano)}
		}
		if _, err := apply(ctx, p.client, namespacedPath("componentreleases"), kubernetes.Object{
			APIVersion: apiVersion, Kind: "ComponentRelease", Metadata: meta, Spec: r.Content,
		}); err != nil {
			return err
		}
	}
	return nil
}

// bindingSpec is a ReleaseBinding's spec, as Serendip writes it.
type bindingSpec struct {
	Environment                     string                    `json:"environment"`
	Owner                           ownerRef                  `json:"owner"`
	ReleaseName                     string                    `json:"releaseName"`
	State                           string                    `json:"state"`
	ComponentTypeEnvironmentConfigs map[string]any            `json:"componentTypeEnvironmentConfigs,omitempty"`
	TraitEnvironmentConfigs         map[string]map[string]any `json:"traitEnvironmentConfigs,omitempty"`
	WorkloadOverrides               *workloadOverrides        `json:"workloadOverrides,omitempty"`
}

type workloadOverrides struct {
	Container struct {
		Env []envVar `json:"env"`
	} `json:"container"`
}

// Deploy runs comp, of app, in env, as d says: its release (the
// Component's current one when empty) with d's overrides. A first deploy, a
// promotion and a rollback are the same call. When the Deployment is
// Ready, the Component's legacy binding from before spec 020 is removed:
// the Deployment has taken over what it ran.
func (p *Provider) Deploy(ctx context.Context, app resource.Application, comp resource.Component, env resource.Environment, d resource.Deployment, extras reconcile.DeployExtras) (reconcile.DeploymentObservation, error) {
	if err := errors.Join(p.giveProject(ctx, app.Metadata.ID), p.giveComponent(ctx, comp), p.giveEnvironment(ctx, env.Metadata.ID)); err != nil {
		return reconcile.DeploymentObservation{}, err
	}
	secretEnvVersion := extras.SecretEnvVersion
	project := p.projectName(app.Metadata.ID)
	name := p.componentName(comp.Metadata.ID)
	// A pinned release must exist and be this Component's: checked before
	// anything is written.
	release := d.Spec.Release
	var releaseObj kubernetes.Object
	if release != "" {
		obj, err := p.client.Get(ctx, namespacedPath("componentreleases")+"/"+release)
		if errors.Is(err, kubernetes.ErrNotFound) {
			return reconcile.DeploymentObservation{Reason: reconcile.ReasonUnsupported, ReleaseMissing: true,
				Message: fmt.Sprintf("release %q doesn't exist", release)}, nil
		}
		if err != nil {
			return reconcile.DeploymentObservation{}, fmt.Errorf("get release %s: %w", release, err)
		}
		var s struct {
			Owner ownerRef `json:"owner"`
		}
		if json.Unmarshal(obj.Spec, &s) != nil || s.Owner.ComponentName != name {
			return reconcile.DeploymentObservation{Reason: reconcile.ReasonUnsupported,
				Message: fmt.Sprintf("release %q isn't a release of this Component", release)}, nil
		}
		releaseObj = obj
	}

	if err := p.EnsureEnvironment(ctx, env); err != nil {
		return reconcile.DeploymentObservation{}, err
	}
	envName := p.environmentObjectName(env.Metadata.ID)
	prbName := p.projectEnvBindingName(project, env.Metadata.ID)
	if _, err := apply(ctx, p.client, namespacedPath("projectreleasebindings"), kubernetes.Object{
		APIVersion: apiVersion, Kind: "ProjectReleaseBinding",
		Metadata: kubernetes.ObjectMeta{Name: prbName, Namespace: ControlPlaneNamespace,
			Labels: serendipLabels(app.Metadata.ID, app.Metadata.Name)},
		Spec: mustJSON(map[string]any{"owner": ownerRef{ProjectName: project}, "environment": envName}),
	}); err != nil {
		return reconcile.DeploymentObservation{}, err
	}
	if release == "" {
		obj, err := p.createRelease(ctx, project, comp)
		if err != nil {
			return reconcile.DeploymentObservation{}, err
		}
		release, releaseObj = obj.Metadata.Name, obj
	}
	// A release cut before secret variables, or before identities, would
	// accept them and ignore them; the binding keeps what it runs instead
	// (spec 026 decision 12, spec 036 decision 3).
	if obs, old := releaseTooOld(releaseObj, d, secretEnvVersion != "", extras.Identity != nil, extras.Volumes); old {
		return obs, nil
	}
	if len(extras.Volumes) > 0 {
		// Before the binding: the platform can't switch a running workload
		// itself (spec 032 plan decision 5).
		if err := p.stopBeforeStart(ctx, project, envName, name); err != nil {
			return reconcile.DeploymentObservation{}, err
		}
	}

	spec := bindingSpec{
		Environment: envName,
		Owner:       ownerRef{ProjectName: project, ComponentName: name},
		ReleaseName: release,
		State:       "Active",
	}
	o := d.Spec.Overrides
	spec.ComponentTypeEnvironmentConfigs = bindingConfig(o.Config, name, secretEnvVersion, extras.Identity, extras.Volumes)
	if len(o.Traits) > 0 {
		spec.TraitEnvironmentConfigs = o.Traits
	}
	if len(o.Env) > 0 {
		wo := &workloadOverrides{}
		for _, k := range sortedKeys(o.Env) {
			wo.Container.Env = append(wo.Container.Env, envVar{Key: k, Value: o.Env[k]})
		}
		spec.WorkloadOverrides = wo
	}
	binding, err := apply(ctx, p.client, namespacedPath("releasebindings"), kubernetes.Object{
		APIVersion: apiVersion, Kind: "ReleaseBinding",
		Metadata: kubernetes.ObjectMeta{Name: p.deploymentBindingName(comp.Metadata.ID, env.Metadata.ID), Namespace: ControlPlaneNamespace,
			Labels: serendipLabels(d.Metadata.ID, d.Metadata.Name)},
		Spec: mustJSON(spec),
	})
	if err != nil {
		return reconcile.DeploymentObservation{}, err
	}
	ready, reason, message := mapReady(binding)
	unreachable := reason == reconcile.ReasonDeployFailed && clusterUnreachable(message)
	if unreachable {
		if err := p.applyAgain(ctx, binding.Metadata.Name); err != nil {
			log.Printf("openchoreo: Deployment %s: ask for another try at applying it: %v", d.Metadata.ID, err)
		}
	}
	if p.settling(d.Metadata.ID, unreachable) {
		reason, message = reconcile.ReasonProgressing, "the platform couldn't reach the cluster to apply it, and is trying again ("+message+")"
	}
	// The binding's UID too: one deleted and created again starts its
	// generations over.
	stamp := fmt.Sprintf("%s/%s/%d", release, binding.Metadata.UID, binding.Metadata.Generation)
	obs := reconcile.DeploymentObservation{Release: release, Image: releaseOf(releaseObj).Image, Ready: ready, Reason: reason, Message: message}
	if len(extras.DetachClaims) > 0 {
		if obs.DetachedClaims, err = p.detached(ctx, project, envName, name, extras.DetachClaims, len(extras.Volumes) == 0); err != nil {
			return reconcile.DeploymentObservation{}, err
		}
	}
	if ready {
		p.forgetFailure(d.Metadata.ID)
		// Whether this Ready is the current rollout's, for the delivery
		// tracker only: it never changes Ready, Reason or Message.
		obs.RolloutPending = p.rolloutPending(ctx, d, env, binding, release, stamp)
	}
	if !ready {
		// Why the rollout is failing, for the delivery tracker only (spec
		// 030 decision 14): it never changes Ready, Reason or Message.
		obs.Failure = p.cachedFailure(ctx, d, env, binding, release, reason, stamp)
		// A pod stuck on its secret files is also the files' condition's
		// news (spec 036 plan decision 5).
		obs.SecretFilesMountFailed = obs.Failure == failedMount
		// Only a binding still on its way is explained as waiting: a real
		// failure keeps its own reason.
		if reason == reconcile.ReasonProgressing {
			if waiting := p.waitingForCalls(ctx, binding, comp, env); waiting != "" {
				obs.Reason, obs.Message = reconcile.ReasonWaitingForComponent, waiting
			}
		}
		return obs, nil
	}
	if exposed := exposedPorts(comp.Spec); len(exposed) > 0 {
		reach, err := p.observeReachability(ctx, prbName, comp, binding, exposed, extras.Addresses)
		switch {
		case err != nil:
			obs.Message = "running; its endpoints couldn't be read: " + err.Error()
		case reach.Reachable:
			obs.Endpoints = reach.Endpoints
			if reach.Message != "" {
				obs.Message, obs.EndpointsPending = "running; "+reach.Message, reach.Unsettled
			}
		default:
			obs.Message = "running; endpoints not reachable yet: " + reach.Message
			obs.EndpointsPending = reach.Reason == reconcile.ReasonPending
		}
	}
	var again bool
	obs.SilentPort, obs.AnswerKnown, again = p.silentPort(ctx, d, project, spec, openPorts(releaseObj), stamp)
	obs.EndpointsPending = obs.EndpointsPending || again
	// Running here now: the binding auto-deploy made before spec 020 can go.
	// Best effort: a failure leaves it for the next pass, and must not make
	// a running Deployment look failed.
	_ = p.deleteIgnoringNotFound(ctx, namespacedPath("releasebindings")+"/"+releaseBindingName(comp.Metadata.ID))
	return obs, nil
}

// releaseTooOld is the observation for a release that can't take what d
// needs, and whether it can't: secret variables (spec 026), whose
// property an identity's type has too, an identity (spec 036), or volumes
// (spec 032). A
// Deployment that follows the Component's current release waits for the
// platform defaults to update the type; a pinned one needs a newer one.
func releaseTooOld(release kubernetes.Object, d resource.Deployment, secretEnv, identity bool, volumes []reconcile.PodVolume) (reconcile.DeploymentObservation, bool) {
	pinned := d.Spec.Release != ""
	if secretEnv && !releaseTakesSecretEnv(release) {
		msg := typeNeedsUpdateMessage
		if pinned {
			msg = releaseNeedsNewMessage
		}
		return reconcile.DeploymentObservation{Reason: reconcile.ReasonNeedsNewRelease, Message: msg}, true
	}
	if identity && !releaseTakesIdentity(release) {
		msg := typeNeedsUpdateIdentityMessage
		if pinned {
			msg = releaseNeedsNewIdentityMessage
		}
		return reconcile.DeploymentObservation{Reason: reconcile.ReasonNeedsNewRelease, Message: msg,
			ReleaseLacksOnlyIdentity: releaseTakesSecretEnv(release)}, true
	}
	if len(volumes) > 0 && !releaseTakesVolumes(release, volumes) {
		msg := typeNeedsUpdateVolumesMessage
		if pinned {
			msg = releaseNeedsNewVolumesMessage
		}
		return reconcile.DeploymentObservation{Reason: reconcile.ReasonNeedsNewRelease, Message: msg,
			ReleaseLacksOnlyIdentity: releaseTakesSecretEnv(release)}, true
	}
	return reconcile.DeploymentObservation{}, false
}

// waitingForCalls explains a binding held back because the Components it
// calls aren't running in its Environment: the platform syncs a release
// only once every connection resolves, and says so only as "connections
// pending". It names the Components called that have no Deployment here,
// or answers "" when that isn't why (T015 finding F1). It only improves a
// not-ready observation's wording, so a failed lookup leaves the plain
// observation rather than failing the Deploy.
func (p *Provider) waitingForCalls(ctx context.Context, binding kubernetes.Object, comp resource.Component, env resource.Environment) string {
	var st objectStatus
	if len(binding.Status) == 0 || json.Unmarshal(binding.Status, &st) != nil {
		return ""
	}
	pending := false
	for _, c := range st.Conditions {
		if c.Type == "ConnectionsResolved" && c.Status == "False" {
			pending = true
		}
	}
	if !pending {
		return ""
	}
	var missing []string
	for _, d := range comp.Spec.Dependencies {
		_, err := p.client.Get(ctx, namespacedPath("releasebindings")+"/"+p.deploymentBindingName(d.Component, env.Metadata.ID))
		switch {
		case errors.Is(err, kubernetes.ErrNotFound):
			if !slices.Contains(missing, d.Component) {
				missing = append(missing, d.Component)
			}
		case err != nil:
			log.Printf("openchoreo: explain a waiting Deployment: get the binding of Component %s: %v", d.Component, err)
			return ""
		}
	}
	if len(missing) == 0 {
		return "waiting for the Components it calls to be ready in this Environment"
	}
	return "waiting for the Components it calls to be deployed in this Environment: Component " + strings.Join(missing, ", Component ")
}

// DeletePipeline removes a deleted Project's pipeline.
func (p *Provider) DeletePipeline(ctx context.Context, projectID string) error {
	return p.deleteIgnoringNotFound(ctx, namespacedPath("deploymentpipelines")+"/"+pipelineName(projectID))
}

// Undeploy stops d running. Its binding is found by the Deployment's ID
// label (Deploy sets it), so neither the Serendip record nor its
// Environment's is needed. When it was the last of its Application's
// deployments in that Environment, the Application's binding to the
// Environment goes too, removing the data-plane namespace, unless that still
// holds volumes (ReleaseVolumePlaces removes it later). That's decided,
// and done, before the Deployment's own binding is deleted, so a retry
// after a failure still finds the binding it needs. Reconciles and
// clean-ups run one at a time (core/reconcile's engine), so a Deploy into
// the same Environment can't interleave.
func (p *Provider) Undeploy(ctx context.Context, d resource.Deployment) error {
	p.forgetFailure(d.Metadata.ID)
	p.forgetRollout(d.Metadata.ID)
	all, err := p.client.List(ctx, namespacedPath("releasebindings"))
	if err != nil {
		return fmt.Errorf("list bindings: %w", err)
	}
	var binding kubernetes.Object
	var spec bindingSpec
	found := false
	for _, b := range all {
		if b.Metadata.Labels[labelSerendipID] == d.Metadata.ID {
			if err := json.Unmarshal(b.Spec, &spec); err != nil {
				return fmt.Errorf("decode the binding of Deployment %s: %w", d.Metadata.ID, err)
			}
			binding, found = b, true
			break
		}
	}
	if !found {
		// Never deployed, or already undeployed: what's left of its
		// identity, if a retry got this far.
		return p.deleteIdentityObjects(ctx, d.Metadata.ID)
	}
	// The secret variables go first, while the project binding still names
	// their namespace (spec 026 decision 8).
	ns, err := p.dataPlaneNamespace(ctx, spec.Owner.ProjectName, spec.Environment)
	if err != nil {
		return fmt.Errorf("find the namespace of Deployment %s's secret variables: %w", d.Metadata.ID, err)
	}
	if ns != "" {
		if err := p.deleteSecretEnv(ctx, ns, secretEnvNameOf(spec.Owner.ComponentName)); err != nil {
			return err
		}
	}
	shared, err := boundIn(all, spec.Owner.ProjectName, spec.Environment, binding.Metadata.Name)
	if err != nil {
		return err
	}
	kept := shared
	if !kept {
		if kept, err = p.holdsClaims(ctx, ns); err != nil {
			return err
		}
	}
	if !kept {
		if err := p.deleteIgnoringNotFound(ctx, namespacedPath("projectreleasebindings")+"/"+spec.Owner.ProjectName+"-"+spec.Environment); err != nil {
			return err
		}
	}
	if err := p.deleteIgnoringNotFound(ctx, namespacedPath("releasebindings")+"/"+binding.Metadata.Name); err != nil {
		return err
	}
	// Its identity's ServiceAccount and SecretProviderClass go once its pods
	// are on their way out (spec 036 decision 8), so a failure above never
	// leaves running pods without their identity. They're found by label,
	// so the retry (with the binding gone) finds what's left.
	return p.deleteIdentityObjects(ctx, d.Metadata.ID)
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
