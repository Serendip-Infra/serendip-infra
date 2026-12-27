package openchoreo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// Apps' volumes (spec 032 plan decision 5): the component type mounts the
// claims named in a reserved property. Making the claims is the storage
// provider's.

// volumesProperty is the component type's environment-config property
// carrying the volumes, reserved like secretEnvProperty.
const volumesProperty = "serendipVolumes"

// volumeGroupProperty is the group that may write to the app's volumes, 0
// for none. Storage that's a filesystem of its own starts out root's, so an
// app that doesn't run as root could write nothing to it. The kubelet gives
// the volume to the group, and the app's process is put in it.
const volumeGroupProperty = "serendipVolumeGroup"

// volumeGroup is that group. It's no group in an image, so it gives the app
// nothing else.
const volumeGroup = 64032

// labelOCEnvironment is the platform's Environment label on a workload and
// its pods, beside labelOCComponent.
const labelOCEnvironment = "openchoreo.dev/environment"

const (
	releaseNeedsNewVolumesMessage = "this release predates volumes: deploy a newer release"
	typeNeedsUpdateVolumesMessage = "the platform's component type predates volumes: waiting for it to be updated"
)

// The volumes' pod fields, as CEL. With no volumes each renders exactly
// what it did before, so no Deployment without one rolls (T001).
const (
	volConfig = "environmentConfigs." + volumesProperty
	volOn     = "size(" + volConfig + ") > 0"

	// One pod at a time may write to a volume, so the old one stops first.
	volStrategy = `${` + volOn + ` ? dyn({"type": "Recreate"}) : oc_omit()}`

	// Only where the top directory isn't the group's already, so a start
	// doesn't go through every file.
	volGroup    = "environmentConfigs." + volumeGroupProperty
	podSecurity = `${` + volGroup + ` > 0 ? dyn({"fsGroup": ` + volGroup + `, "fsGroupChangePolicy": "OnRootMismatch"}) : oc_omit()}`

	volVolumes = volConfig + `.map(v, dyn({"name": "vol-" + v.name, "persistentVolumeClaim": {"claimName": v.claimName}}))`
	volMounts  = volConfig + `.map(v, dyn({"name": "vol-" + v.name, "mountPath": v.mountPath}))`

	podVolumes      = "${(" + idOn + " || " + volOn + ") ? (" + idOn + " ? (" + idVolumes + ") : dyn([])) + " + volVolumes + " : oc_omit()}"
	podVolumeMounts = "${(" + idOn + " || " + volOn + ") ? (" + idOn + " ? (" + idVolumeMounts + ") : dyn([])) + " + volMounts + " : oc_omit()}"
)

func volumesPropertySchema() map[string]any {
	str := map[string]any{"type": "string"}
	return map[string]any{
		"type":    "array",
		"default": []any{},
		"items": map[string]any{
			"type":       "object",
			"properties": map[string]any{"name": str, "claimName": str, "mountPath": str},
		},
	}
}

// volumeConfig is one volume in a ReleaseBinding.
type volumeConfig struct {
	Name      string `json:"name"`
	ClaimName string `json:"claimName"`
	MountPath string `json:"mountPath"`
}

func volumesBindingConfig(volumes []reconcile.PodVolume) []volumeConfig {
	out := make([]volumeConfig, 0, len(volumes))
	for _, v := range volumes {
		out = append(out, volumeConfig{Name: v.Name, ClaimName: v.Claim, MountPath: v.MountPath})
	}
	return out
}

// needsVolumeGroup reports whether any of volumes is a filesystem of its
// own.
func needsVolumeGroup(volumes []reconcile.PodVolume) bool {
	return slices.ContainsFunc(volumes, func(v reconcile.PodVolume) bool { return v.OwnFilesystem })
}

// releaseTakesVolumes reports whether a release's component type snapshot
// has the properties volumes need; one cut before them ignores them.
func releaseTakesVolumes(release kubernetes.Object, volumes []reconcile.PodVolume) bool {
	return releaseHasProperty(release, volumesProperty) && (!needsVolumeGroup(volumes) || releaseHasProperty(release, volumeGroupProperty))
}

var _ reconcile.VolumePlacer = (*Provider)(nil)

// VolumePlace is where comp's volumes in env are made: the data-plane
// namespace its pods run in.
func (p *Provider) VolumePlace(ctx context.Context, comp resource.Component, env resource.Environment) (string, error) {
	return p.secretEnvNamespace(ctx, comp, env)
}

// ReleaseVolumePlaces deletes the Environment's project bindings, and so
// their data-plane namespaces, that Undeploy kept for their volumes: those
// with no Component bound and no claim left.
func (p *Provider) ReleaseVolumePlaces(ctx context.Context, environmentID string) error {
	envName := p.environmentObjectName(environmentID)
	places, err := p.client.List(ctx, namespacedPath("projectreleasebindings"))
	if err != nil {
		return fmt.Errorf("list project bindings: %w", err)
	}
	bindings, err := p.client.List(ctx, namespacedPath("releasebindings"))
	if err != nil {
		return fmt.Errorf("list bindings: %w", err)
	}
	var errs []error
	for _, place := range places {
		var s struct {
			Owner       ownerRef `json:"owner"`
			Environment string   `json:"environment"`
		}
		if err := json.Unmarshal(place.Spec, &s); err != nil {
			errs = append(errs, fmt.Errorf("decode the project binding %s: %w", place.Metadata.Name, err))
			continue
		}
		if s.Environment != envName || place.Metadata.DeletionTimestamp != "" {
			continue
		}
		used, err := boundIn(bindings, s.Owner.ProjectName, envName, "")
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if used {
			continue
		}
		ns, err := p.dataPlaneNamespace(ctx, s.Owner.ProjectName, envName)
		if err == nil {
			used, err = p.holdsClaims(ctx, ns)
		}
		if err == nil && !used {
			err = p.deleteIgnoringNotFound(ctx, namespacedPath("projectreleasebindings")+"/"+place.Metadata.Name)
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// boundIn reports whether a Component of project is bound to envName,
// besides the binding named except and those already going. One that can't
// be read is an error: a namespace is deleted on the answer.
func boundIn(bindings []kubernetes.Object, project, envName, except string) (bool, error) {
	for _, b := range bindings {
		if b.Metadata.Name == except || b.Metadata.DeletionTimestamp != "" {
			continue
		}
		// Only what's needed, so nothing else in a binding can get in the way.
		var s struct {
			Owner       ownerRef `json:"owner"`
			Environment string   `json:"environment"`
		}
		if err := json.Unmarshal(b.Spec, &s); err != nil {
			return false, fmt.Errorf("decode the binding %s: %w", b.Metadata.Name, err)
		}
		if s.Owner.ProjectName == project && s.Environment == envName {
			return true, nil
		}
	}
	return false, nil
}

// holdsClaims reports whether namespace has any claim, whoever made it:
// deleting the namespace would delete its data. Any doubt is an error.
func (p *Provider) holdsClaims(ctx context.Context, namespace string) (bool, error) {
	if namespace == "" {
		return false, nil
	}
	claims, err := p.client.List(ctx, "/api/v1/namespaces/"+namespace+"/persistentvolumeclaims")
	if err != nil {
		return false, fmt.Errorf("list the claims in %s: %w", namespace, err)
	}
	return len(claims) > 0, nil
}

// liveWorkload is what the volumes need of an apps/v1 Deployment.
type liveWorkload struct {
	path, strategy string
	claims         []string
}

type podClaims struct {
	Volumes []struct {
		PersistentVolumeClaim *struct {
			ClaimName string `json:"claimName"`
		} `json:"persistentVolumeClaim"`
	} `json:"volumes"`
}

func (c podClaims) names() []string {
	var out []string
	for _, v := range c.Volumes {
		if v.PersistentVolumeClaim != nil {
			out = append(out, v.PersistentVolumeClaim.ClaimName)
		}
	}
	return out
}

func workloadSelector(component, envName string) string {
	return "?labelSelector=" + url.QueryEscape(labelOCComponent+"="+component+","+labelOCEnvironment+"="+envName)
}

// liveWorkloads are component's workloads in namespace: one, or none
// before the platform makes it.
func (p *Provider) liveWorkloads(ctx context.Context, namespace, component, envName string) ([]liveWorkload, error) {
	coll := "/apis/apps/v1/namespaces/" + namespace + "/deployments"
	objs, err := p.client.List(ctx, coll+workloadSelector(component, envName))
	if err != nil {
		return nil, fmt.Errorf("list %s's workloads: %w", component, err)
	}
	var out []liveWorkload
	for _, o := range objs {
		var s struct {
			Strategy struct {
				Type string `json:"type"`
			} `json:"strategy"`
			Template struct {
				Spec podClaims `json:"spec"`
			} `json:"template"`
		}
		if err := json.Unmarshal(o.Spec, &s); err != nil {
			return nil, fmt.Errorf("decode the workload %s: %w", o.Metadata.Name, err)
		}
		out = append(out, liveWorkload{path: coll + "/" + o.Metadata.Name, strategy: s.Strategy.Type, claims: s.Template.Spec.names()})
	}
	return out, nil
}

// setStrategy switches a live workload's strategy with a merge patch,
// which clears the rollingUpdate Kubernetes filled in: the platform's own
// apply can't (T001). It starts no rollout.
func (p *Provider) setStrategy(ctx context.Context, w liveWorkload, strategy string) error {
	if w.strategy == strategy {
		return nil
	}
	_, err := p.client.Patch(ctx, w.path, map[string]any{"spec": map[string]any{
		"strategy": map[string]any{"type": strategy, "rollingUpdate": nil}}})
	if err != nil && !errors.Is(err, kubernetes.ErrNotFound) {
		return fmt.Errorf("switch %s to %s: %w", w.path, strategy, err)
	}
	return nil
}

// stopBeforeStart makes component's running workload stop its old pod
// before it starts a new one. A workload not made yet is rendered that way.
func (p *Provider) stopBeforeStart(ctx context.Context, project, envName, component string) error {
	ns, err := p.dataPlaneNamespace(ctx, project, envName)
	if err != nil || ns == "" {
		return err
	}
	live, err := p.liveWorkloads(ctx, ns, component, envName)
	if err != nil {
		return err
	}
	for _, w := range live {
		if err := p.setStrategy(ctx, w, "Recreate"); err != nil {
			return err
		}
	}
	return nil
}

// detached are those of claims that neither component's workload nor any
// of its pods names. When the workload is to have no volume at all, and
// has none, its rolling update is given back first: the patch that took it
// away left Serendip owning the field.
func (p *Provider) detached(ctx context.Context, project, envName, component string, claims []string, none bool) ([]string, error) {
	ns, err := p.dataPlaneNamespace(ctx, project, envName)
	if err != nil {
		return nil, err
	}
	if ns == "" {
		return claims, nil
	}
	live, err := p.liveWorkloads(ctx, ns, component, envName)
	if err != nil {
		return nil, err
	}
	var used []string
	for _, w := range live {
		used = append(used, w.claims...)
	}
	if none && len(used) == 0 {
		for _, w := range live {
			if err := p.setStrategy(ctx, w, "RollingUpdate"); err != nil {
				return nil, err
			}
		}
	}
	pods, err := p.client.List(ctx, "/api/v1/namespaces/"+ns+"/pods"+workloadSelector(component, envName))
	if err != nil {
		return nil, fmt.Errorf("list %s's pods: %w", component, err)
	}
	for _, pod := range pods {
		var s podClaims
		if err := json.Unmarshal(pod.Spec, &s); err != nil {
			return nil, fmt.Errorf("decode the pod %s: %w", pod.Metadata.Name, err)
		}
		used = append(used, s.names()...)
	}
	var free []string
	for _, c := range claims {
		if !slices.Contains(used, c) {
			free = append(free, c)
		}
	}
	return free, nil
}
