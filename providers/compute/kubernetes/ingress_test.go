package kubernetes

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
)

// released is metadata for an object the bundled controller's chart
// release installed.
const released = `"annotations":{"meta.helm.sh/release-name":"traefik"}`

func TestBundledIngress(t *testing.T) {
	const ks = "/namespaces/kube-system"
	for _, tc := range []struct {
		name  string
		lists map[string]string
		want  []string
		defs  int
	}{
		{"running", map[string]string{
			"/apis/helm.cattle.io/v1" + ks + "/helmcharts": `{"metadata":{"name":"traefik"}},{"metadata":{"name":"traefik-crd"}},{"metadata":{"name":"cilium"}}`,
			"/apis/apps/v1" + ks + "/deployments":          `{"metadata":{"name":"traefik",` + released + `}},{"metadata":{"name":"coredns"}}`,
			"/api/v1" + ks + "/services":                   `{"metadata":{"name":"traefik",` + released + `}},{"metadata":{"name":"kube-dns"}}`,
			crdPath:                                        gatewayCRD("gateways", "Gateway", "g1", true) + "," + gatewayCRD("httproutes", "HTTPRoute", "h1", false),
			"/api/v1" + ks + "/pods":                       `{"metadata":{"name":"helm-install-traefik-crd-x"}},{"metadata":{"name":"coredns-1"}}`,
			"/apis/apps/v1" + ks + "/daemonsets": svclbDaemonSet("svclb-traefik-0ee6", "traefik") + "," +
				svclbDaemonSet("svclb-other-1", "other") + `,{"metadata":{"name":"cilium"}}`,
		}, []string{"DaemonSet kube-system/svclb-traefik-0ee6", "Deployment kube-system/traefik", "HelmChart kube-system/traefik",
			"HelmChart kube-system/traefik-crd", "Pod kube-system/helm-install-traefik-crd-x", "Service kube-system/traefik"}, 2},
		{"someone else's traefik Deployment (no release mark)", map[string]string{
			"/apis/helm.cattle.io/v1" + ks + "/helmcharts": `{"metadata":{"name":"cilium"}}`,
			"/apis/apps/v1" + ks + "/deployments":          `{"metadata":{"name":"traefik"}}`,
		}, nil, 0},
		{"installers only (Serendip went first)", map[string]string{
			"/apis/helm.cattle.io/v1" + ks + "/helmcharts": `{"metadata":{"name":"traefik"}},{"metadata":{"name":"traefik-crd"}}`,
			"/api/v1" + ks + "/pods":                       `{"metadata":{"name":"helm-install-traefik-a"}}`,
		}, []string{"HelmChart kube-system/traefik", "HelmChart kube-system/traefik-crd", "Pod kube-system/helm-install-traefik-a"}, 0},
		{"gone", map[string]string{
			"/apis/helm.cattle.io/v1" + ks + "/helmcharts": `{"metadata":{"name":"cilium"}}`,
		}, nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newRefreshFake(t, &refreshAPI{lists: tc.lists})
			got, err := p.BundledIngress(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got.Parts, tc.want) || got.Present != (len(tc.want) > 0) || got.Definitions != tc.defs {
				t.Errorf("got %+v, want %v", got, tc.want)
			}
		})
	}
}

// svclbDaemonSet is K3s's ServiceLB DaemonSet for the kube-system
// Service svc, as T008 found it beside the bundled controller.
func svclbDaemonSet(name, svc string) string {
	return `{"metadata":{"name":"` + name + `","namespace":"kube-system","uid":"` + name + `-uid","labels":{` +
		`"svccontroller.k3s.cattle.io/svcname":"` + svc + `","svccontroller.k3s.cattle.io/svcnamespace":"kube-system"}}}`
}

// The bundled controller's own objects aren't Serendip's: the snapshot
// leaves them out, so the removal plan's comparison doesn't count their
// deletion as a lost object (T008, live: it did). Another kube-system
// Deployment, Service and ServiceLB DaemonSet still count.
func TestManagedObjects_LeavesOutBundledIngress(t *testing.T) {
	f := &refreshAPI{lists: map[string]string{
		"/apis/apps/v1/deployments": `{"metadata":{"name":"traefik","namespace":"kube-system","uid":"d1",` + released + `}},` +
			`{"metadata":{"name":"coredns","namespace":"kube-system","uid":"d2"}}`,
		"/api/v1/services": `{"metadata":{"name":"traefik","namespace":"kube-system","uid":"s1",` + released + `}},` +
			`{"metadata":{"name":"kube-dns","namespace":"kube-system","uid":"s2"}}`,
		"/apis/apps/v1/daemonsets": svclbDaemonSet("svclb-traefik-0ee6", "traefik") + "," + svclbDaemonSet("svclb-other-1", "other"),
	}}
	p := newRefreshFake(t, f)
	p.cfg.PlatformNamespaces = map[string][]string{"kube-system": nil}
	snap, err := p.ManagedObjects(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, o := range snap.Objects {
		got = append(got, o.Kind+" "+o.Namespace+"/"+o.Name)
	}
	want := []string{"DaemonSet kube-system/svclb-other-1", "Deployment kube-system/coredns", "Service kube-system/kube-dns"}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("snapshot %v, want %v", got, want)
	}
}

// gatewayCRD is a Gateway API definition as K3s's chart leaves it, or
// as Serendip installs it (owned false).
func gatewayCRD(plural, kind, uid string, owned bool) string {
	meta := `"name":"` + plural + `.gateway.networking.k8s.io","uid":"` + uid + `"`
	if owned {
		meta += `,"annotations":{"helm.sh/resource-policy":"keep","meta.helm.sh/release-name":"traefik-crd","meta.helm.sh/release-namespace":"kube-system"},` +
			`"labels":{"app.kubernetes.io/managed-by":"Helm"}`
	} else {
		meta += `,"annotations":{"helm.sh/resource-policy":"keep"}`
	}
	return `{"metadata":{` + meta + `},"spec":{"group":"gateway.networking.k8s.io","scope":"Namespaced","names":{"plural":"` + plural +
		`","kind":"` + kind + `"},"versions":[{"name":"v1beta1","served":true},{"name":"v1","served":true,"storage":true}]}}`
}

// Spec 037 decision 4, step 2: the claim marks each definition kept and
// takes Helm's ownership off, once; others' definitions are untouched.
func TestClaimGatewayDefinitions(t *testing.T) {
	other := `{"metadata":{"name":"ingressroutes.traefik.io","annotations":{"meta.helm.sh/release-name":"traefik-crd"}},"spec":{"group":"traefik.io"}}`
	// Another chart's definition is left alone; one marked keep but still
	// in K3s's release is claimed.
	theirs := `{"metadata":{"name":"tlsroutes.gateway.networking.k8s.io","annotations":{"meta.helm.sh/release-name":"my-gateway-api",` +
		`"meta.helm.sh/release-namespace":"infra"}},"spec":{"group":"gateway.networking.k8s.io"}}`
	broken := `{"metadata":{"name":"widgets.example.com"},"spec":"not an object"}` // another group's, undecodable: skipped
	f := &refreshAPI{lists: map[string]string{crdPath: gatewayCRD("gateways", "Gateway", "g1", true) + "," +
		gatewayCRD("httproutes", "HTTPRoute", "h1", false) + "," + other + "," + theirs + "," + broken}}
	p := newRefreshFake(t, f)
	n, err := p.ClaimGatewayDefinitions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	w := f.took()
	if n != 1 || len(w) != 1 || !strings.HasPrefix(w[0], "PATCH "+crdPath+"/gateways.gateway.networking.k8s.io ") {
		t.Fatalf("claimed %d: %q", n, w)
	}
	for _, s := range []string{`"helm.sh/resource-policy":"keep"`, `"meta.helm.sh/release-name":null`, `"meta.helm.sh/release-namespace":null`,
		`"app.kubernetes.io/managed-by":null`} {
		if !strings.Contains(w[0], s) {
			t.Errorf("patch %s lacks %s", w[0], s)
		}
	}
	// Once claimed, nothing to change.
	f.set(crdPath, gatewayCRD("gateways", "Gateway", "g1", false)+","+gatewayCRD("httproutes", "HTTPRoute", "h1", false))
	if n, err = p.ClaimGatewayDefinitions(context.Background()); err != nil || n != 0 || len(f.took()) != 0 {
		t.Errorf("second claim: %d, %v", n, err)
	}
}

// Spec 037 decision 7: the snapshot counts the definitions by UID, not
// the routes (T003's review: people re-create routes, which would fail
// the HA plan's comparison).
func TestManagedObjects_GatewayAPI(t *testing.T) {
	f := &refreshAPI{lists: map[string]string{
		crdPath: gatewayCRD("gateways", "Gateway", "g1", true) + "," + gatewayCRD("httproutes", "HTTPRoute", "h1", false),
	}}
	snap, err := newRefreshFake(t, f).ManagedObjects(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []reconcile.ObjectRef{
		{Kind: "CustomResourceDefinition", Name: "gateways.gateway.networking.k8s.io", UID: "g1"},
		{Kind: "CustomResourceDefinition", Name: "httproutes.gateway.networking.k8s.io", UID: "h1"},
	}
	slices.SortFunc(want, reconcile.CompareObjectRef)
	if !slices.Equal(snap.Objects, want) {
		t.Errorf("snapshot\n%+v\nwant\n%+v", snap.Objects, want)
	}
}

// A cluster that doesn't serve the HelmChart kind (kind, another
// distribution) bundles nothing; that's not an error.
func TestBundledIngress_NoHelmCharts(t *testing.T) {
	f := &fakeAPI{lists: map[string]string{ // the HelmChart list answers 404
		"/apis/apps/v1/namespaces/kube-system/deployments": `{"metadata":{"name":"coredns"}}`,
		"/api/v1/namespaces/kube-system/services":          ``,
		"/api/v1/namespaces/kube-system/pods":              ``,
		"/apis/apps/v1/namespaces/kube-system/daemonsets":  ``,
		crdPath: ``,
	}}
	got, err := newFake(t, f, Config{}).BundledIngress(context.Background())
	if err != nil || got.Present || len(got.Parts) != 0 {
		t.Fatalf("got %+v, %v", got, err)
	}
}
