package openchoreo

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// An app's own address (spec 035 T040): https://development-web-shop.D/, so a
// web app that asks for its files from the root finds them. OpenChoreo
// publishes every app of an Environment on one host, told apart by a path
// it strips, and a ComponentRelease keeps its type's template, so a changed
// template wouldn't reach the apps already running. Serendip adds one
// HTTPRoute beside OpenChoreo's instead. OpenChoreo's route stays, and with
// it every address given out before.

// platformLabel is the form of OpenChoreo's own host names, one per
// Environment (environmentObjectName), which every install from before
// Serendip's own addresses has in use.
var platformLabel = regexp.MustCompile(`^env-[0-9a-f]{10}-|-` + ControlPlaneNamespace + `$`)

// PlatformLabel reports whether a host's first label has that form, so no
// app is given one.
func PlatformLabel(label string) bool { return platformLabel.MatchString(label) }

func addressRouteName(component, port string) string { return component + "-" + port + "-address" }

// ownAddress applies the route of port at label, beside platform, the
// route OpenChoreo made for it, and answers the URL it serves at, or why
// the shared gateway doesn't serve it (yet). Gateway and backend are copied
// from OpenChoreo's route, and the scheme, domain and port from the URL it
// reports, so a change of the HTTPS domain carries over.
func (p *Provider) ownAddress(ctx context.Context, ns, component string, platform kubernetes.Object, platformURL string, at reconcile.AppAddress) (string, *reconcile.Reachability, error) {
	u, err := url.Parse(platformURL)
	if err != nil {
		return "", nil, fmt.Errorf("the platform's address of port %q: %w", at.Port, err)
	}
	_, domain, ok := strings.Cut(u.Hostname(), ".")
	if !ok || domain == "" {
		return "", nil, fmt.Errorf("the platform's address of port %q has no domain: %s", at.Port, u.Host)
	}
	var spec struct {
		ParentRefs []json.RawMessage `json:"parentRefs"`
		Rules      []struct {
			BackendRefs []json.RawMessage `json:"backendRefs"`
		} `json:"rules"`
	}
	if err := json.Unmarshal(platform.Spec, &spec); err != nil {
		return "", nil, fmt.Errorf("decode HTTPRoute %s: %w", platform.Metadata.Name, err)
	}
	if len(spec.ParentRefs) == 0 || len(spec.Rules) == 0 || len(spec.Rules[0].BackendRefs) == 0 {
		return "", nil, fmt.Errorf("HTTPRoute %s names no gateway or no backend", platform.Metadata.Name)
	}
	host := at.Label + "." + domain
	hosts := []string{host}
	for _, former := range at.Former {
		hosts = append(hosts, former+"."+domain)
	}
	name := addressRouteName(component, at.Port)
	route, err := p.client.Apply(ctx, "/apis/gateway.networking.k8s.io/v1/namespaces/"+url.PathEscape(ns)+"/httproutes/"+name, kubernetes.Object{
		APIVersion: "gateway.networking.k8s.io/v1", Kind: "HTTPRoute",
		Metadata: kubernetes.ObjectMeta{Name: name, Namespace: ns,
			Labels: map[string]string{"serendip.dev/address": at.Label},
			// It goes when OpenChoreo removes its own: an undeploy, a port
			// closed, an app deleted.
			OwnerReferences: []kubernetes.OwnerReference{{APIVersion: "gateway.networking.k8s.io/v1", Kind: "HTTPRoute",
				Name: platform.Metadata.Name, UID: platform.Metadata.UID}}},
		Spec: mustJSON(map[string]any{
			"parentRefs": spec.ParentRefs,
			"hostnames":  hosts,
			"rules":      []any{map[string]any{"backendRefs": spec.Rules[0].BackendRefs}},
		}),
	}, kubernetes.FieldManager)
	if err != nil {
		return "", nil, fmt.Errorf("apply HTTPRoute %s/%s: %w", ns, name, err)
	}
	if not, err := p.routeServes(route, at.Port); err != nil || not != nil {
		return "", not, err
	}
	if port := u.Port(); port != "" {
		host += ":" + port
	}
	return (&url.URL{Scheme: u.Scheme, Host: host, Path: "/"}).String(), nil, nil
}
