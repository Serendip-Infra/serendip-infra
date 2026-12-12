package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	kube "github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// K3s's bundled ingress controller is Traefik, a packaged addon that
// Serendip doesn't use (spec 037): its CRD chart also claims the Gateway
// API definitions Serendip installs itself. These read and settle that.
const (
	bundledIngressNamespace = "kube-system"
	bundledIngressName      = "traefik"
	// bundledIngressInstaller prefixes the HelmChart installers' pods
	// (helm-install-traefik-…, helm-install-traefik-crd-…).
	bundledIngressInstaller = "helm-install-" + bundledIngressName
	// K3s's ServiceLB runs a DaemonSet (svclb-traefik-…) for each
	// LoadBalancer Service, labelled with the Service it serves.
	serviceLBNameLabel      = "svccontroller.k3s.cattle.io/svcname"
	serviceLBNamespaceLabel = "svccontroller.k3s.cattle.io/svcnamespace"

	gatewayGroup = "gateway.networking.k8s.io"
	crdPath      = "/apis/apiextensions.k8s.io/v1/customresourcedefinitions"

	// Helm's ownership marks (an object a release owns), and its keep
	// policy: an object so annotated outlives its release's uninstall.
	helmReleaseName      = "meta.helm.sh/release-name"
	helmReleaseNamespace = "meta.helm.sh/release-namespace"
	helmManagedBy        = "app.kubernetes.io/managed-by"
	helmResourcePolicy   = "helm.sh/resource-policy"
)

// BundledIngress reports what's left of the bundled ingress controller
// (reconcile.NodeCluster): its HelmCharts, Deployment, Service, its
// Service's ServiceLB DaemonSet and installer pods. A cluster without the
// HelmChart kind has none.
func (p *Provider) BundledIngress(ctx context.Context) (reconcile.BundledIngress, error) {
	var out reconcile.BundledIngress
	ns := "/namespaces/" + bundledIngressNamespace
	for _, c := range []struct{ kind, path string }{
		{"HelmChart", "/apis/helm.cattle.io/v1" + ns + "/helmcharts"},
		{"Deployment", "/apis/apps/v1" + ns + "/deployments"},
		{"Service", "/api/v1" + ns + "/services"},
		{"DaemonSet", "/apis/apps/v1" + ns + "/daemonsets"},
	} {
		items, err := p.client.List(ctx, c.path)
		if err != nil {
			if c.kind == "HelmChart" && notServed(err) {
				continue // not a K3s cluster: nothing bundled
			}
			return out, fmt.Errorf("list %s: %w", c.kind, err)
		}
		for _, o := range items {
			if bundledIngressObject(c.kind, o.Metadata) {
				out.Parts = append(out.Parts, c.kind+" "+bundledIngressNamespace+"/"+o.Metadata.Name)
			}
		}
	}
	pods, err := p.client.List(ctx, "/api/v1"+ns+"/pods")
	if err != nil {
		return out, fmt.Errorf("list pods: %w", err)
	}
	for _, o := range pods {
		if strings.HasPrefix(o.Metadata.Name, bundledIngressInstaller+"-") {
			out.Parts = append(out.Parts, "Pod "+bundledIngressNamespace+"/"+o.Metadata.Name)
		}
	}
	slices.Sort(out.Parts)
	out.Present = len(out.Parts) > 0
	// The count is only for the removal's preview: a definitions list
	// that fails leaves it 0 (uncounted), never hides the controller.
	if out.Present {
		if defs, err := p.gatewayDefinitions(ctx); err == nil {
			out.Definitions = len(defs)
		}
	}
	return out, nil
}

// bundledIngressObject reports whether an object of kind is one of the
// bundled controller's own: its two HelmCharts, the Deployment and
// Service its chart's release installed (by Helm's release mark, so
// another object of the same name isn't taken for it), or that
// Service's ServiceLB DaemonSet. They aren't Serendip's: the snapshot
// leaves them out, so their removal isn't a lost object (spec 037 T008).
func bundledIngressObject(kind string, m kube.ObjectMeta) bool {
	if m.Namespace != "" && m.Namespace != bundledIngressNamespace {
		return false
	}
	switch kind {
	case "HelmChart":
		return m.Name == bundledIngressName || m.Name == bundledIngressName+"-crd"
	case "Deployment", "Service":
		return m.Name == bundledIngressName && m.Annotations[helmReleaseName] == bundledIngressName
	case "DaemonSet":
		return m.Labels[serviceLBNameLabel] == bundledIngressName && m.Labels[serviceLBNamespaceLabel] == bundledIngressNamespace
	}
	return false
}

// notServed is a list of a kind the cluster doesn't serve (404).
func notServed(err error) bool {
	var se *kube.StatusError
	return errors.Is(err, kube.ErrNotFound) || (errors.As(err, &se) && se.Code == 404)
}

type crdSpec struct {
	Group string `json:"group"`
}

// gatewayDefinitions are the cluster's Gateway API CRDs. A definition
// of another group that doesn't decode is skipped, not an error.
func (p *Provider) gatewayDefinitions(ctx context.Context) ([]kube.Object, error) {
	items, err := p.client.List(ctx, crdPath)
	if err != nil {
		return nil, fmt.Errorf("list definitions: %w", err)
	}
	var objs []kube.Object
	for _, o := range items {
		var s crdSpec
		if err := decode(o.Spec, &s); err != nil {
			if strings.HasSuffix(o.Metadata.Name, "."+gatewayGroup) {
				return nil, fmt.Errorf("decode definition %s: %w", o.Metadata.Name, err)
			}
			continue
		}
		if s.Group == gatewayGroup {
			objs = append(objs, o)
		}
	}
	return objs, nil
}

// ClaimGatewayDefinitions makes Serendip the Gateway API definitions'
// only owner (reconcile.NodeCluster): each is marked to be kept when the
// release that installed it is uninstalled (the mark is what protects
// it: Helm uninstalls by its manifest, not by labels), and loses Helm's
// ownership. Only K3s's bundled chart's claim is taken over: a
// definition another release owns is left as it is. Returns how many it
// changed; a second call changes none.
func (p *Provider) ClaimGatewayDefinitions(ctx context.Context) (int, error) {
	objs, err := p.gatewayDefinitions(ctx)
	if err != nil {
		return 0, err
	}
	changed := 0
	for _, o := range objs {
		m := o.Metadata
		rel, owned := m.Annotations[helmReleaseName]
		if owned && (rel != bundledIngressName+"-crd" || m.Annotations[helmReleaseNamespace] != bundledIngressNamespace) {
			continue // another release's: not Serendip's to take
		}
		_, relNS := m.Annotations[helmReleaseNamespace]
		helm := m.Labels[helmManagedBy] == "Helm"
		if m.Annotations[helmResourcePolicy] == "keep" && !owned && !relNS && !helm {
			continue
		}
		annotations := map[string]any{helmResourcePolicy: "keep", helmReleaseName: nil, helmReleaseNamespace: nil}
		meta := map[string]any{"annotations": annotations}
		if helm {
			meta["labels"] = map[string]any{helmManagedBy: nil}
		}
		if _, err := p.client.Patch(ctx, crdPath+"/"+m.Name, map[string]any{"metadata": meta}); err != nil {
			if errors.Is(err, kube.ErrNotFound) {
				continue
			}
			return changed, fmt.Errorf("claim %s: %w", m.Name, err)
		}
		changed++
	}
	return changed, nil
}

// gatewayObjects are the Gateway API definitions, for a snapshot (spec
// 037 plan decision 7): an uninstall can lose a route only by deleting
// its definition, so the definitions' IDs are what's compared. The
// routes themselves aren't counted: people and their tools delete and
// re-create them, which would fail an unrelated plan's comparison.
func (p *Provider) gatewayObjects(ctx context.Context) ([]reconcile.ObjectRef, error) {
	objs, err := p.gatewayDefinitions(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]reconcile.ObjectRef, 0, len(objs))
	for _, o := range objs {
		out = append(out, reconcile.ObjectRef{Kind: "CustomResourceDefinition", Name: o.Metadata.Name, UID: o.Metadata.UID})
	}
	return out, nil
}
