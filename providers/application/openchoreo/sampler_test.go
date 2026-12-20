package openchoreo

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

const mi = 1 << 20

func ctr(cpu, mem string) sampledContainer {
	return sampledContainer{Resources: resourceRequirements{Requests: resourceList{"cpu": cpu, "memory": mem}}}
}

func sidecar(cpu, mem string) sampledContainer {
	c := ctr(cpu, mem)
	c.RestartPolicy = "Always"
	return c
}

func TestEffectiveRequest(t *testing.T) {
	cases := []struct {
		name string
		spec sampledPodSpec
		want cost.Quantities
	}{
		{"empty pod", sampledPodSpec{}, cost.Quantities{}},
		{"plain containers add up",
			sampledPodSpec{Containers: []sampledContainer{ctr("100m", "64Mi"), ctr("250m", "128Mi")}},
			cost.Quantities{CPUMilli: 350, MemoryBytes: 192 * mi}},
		{"a limit without a request counts as the request",
			sampledPodSpec{Containers: []sampledContainer{{Resources: resourceRequirements{Limits: resourceList{"cpu": "500m", "memory": "1Gi"}}}}},
			cost.Quantities{CPUMilli: 500, MemoryBytes: 1024 * mi}},
		{"a request wins over its limit",
			sampledPodSpec{Containers: []sampledContainer{{Resources: resourceRequirements{
				Requests: resourceList{"cpu": "100m"}, Limits: resourceList{"cpu": "2", "memory": "256Mi"}}}}},
			cost.Quantities{CPUMilli: 100, MemoryBytes: 256 * mi}},
		{"a large regular init container sets the peak",
			sampledPodSpec{InitContainers: []sampledContainer{ctr("2", "1Gi")}, Containers: []sampledContainer{ctr("100m", "64Mi")}},
			cost.Quantities{CPUMilli: 2000, MemoryBytes: 1024 * mi}},
		{"a small init container doesn't",
			sampledPodSpec{InitContainers: []sampledContainer{ctr("50m", "16Mi")}, Containers: []sampledContainer{ctr("100m", "64Mi")}},
			cost.Quantities{CPUMilli: 100, MemoryBytes: 64 * mi}},
		{"a sidecar before an init container adds to its peak",
			// peak = 1000 + 300 = 1300; running = 100 + 300 = 400.
			sampledPodSpec{InitContainers: []sampledContainer{sidecar("300m", "100Mi"), ctr("1", "200Mi")},
				Containers: []sampledContainer{ctr("100m", "50Mi")}},
			cost.Quantities{CPUMilli: 1300, MemoryBytes: 300 * mi}},
		{"a sidecar after an init container doesn't",
			// peak = 1000; running = 100 + 300 = 400.
			sampledPodSpec{InitContainers: []sampledContainer{ctr("1", "200Mi"), sidecar("300m", "100Mi")},
				Containers: []sampledContainer{ctr("100m", "50Mi")}},
			cost.Quantities{CPUMilli: 1000, MemoryBytes: 200 * mi}},
		{"sidecars run beside the app",
			sampledPodSpec{InitContainers: []sampledContainer{sidecar("300m", "100Mi")},
				Containers: []sampledContainer{ctr("100m", "50Mi")}},
			cost.Quantities{CPUMilli: 400, MemoryBytes: 150 * mi}},
		{"overhead is added",
			sampledPodSpec{Containers: []sampledContainer{ctr("100m", "64Mi")}, Overhead: resourceList{"cpu": "250m", "memory": "120Mi"}},
			cost.Quantities{CPUMilli: 350, MemoryBytes: 184 * mi}},
		{"pod-level requests win, plus overhead",
			sampledPodSpec{Containers: []sampledContainer{ctr("100m", "64Mi"), ctr("100m", "64Mi")},
				Resources: resourceRequirements{Requests: resourceList{"cpu": "1", "memory": "512Mi"}},
				Overhead:  resourceList{"cpu": "10m"}},
			cost.Quantities{CPUMilli: 1010, MemoryBytes: 512 * mi}},
		{"a pod-level limit stands in for its request; other resources come from the containers",
			sampledPodSpec{Containers: []sampledContainer{ctr("100m", "64Mi")},
				Resources: resourceRequirements{Limits: resourceList{"cpu": "2"}}},
			cost.Quantities{CPUMilli: 2000, MemoryBytes: 64 * mi}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := effectiveRequest(tc.spec)
			if err != nil {
				t.Fatalf("effectiveRequest() = %v", err)
			}
			if got != tc.want {
				t.Errorf("effectiveRequest() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestEffectiveRequest_BadQuantity(t *testing.T) {
	if _, err := effectiveRequest(sampledPodSpec{Containers: []sampledContainer{ctr("lots", "1Mi")}}); err == nil {
		t.Error("effectiveRequest() with a bad quantity = nil error")
	}
}

func TestParseQuantity(t *testing.T) {
	cases := []struct {
		in    string
		scale int64
		want  int64
	}{
		{"", 1000, 0},
		{"4", 1000, 4000},
		{"250m", 1000, 250},
		{"0.5", 1000, 500},
		{"1500000n", 1000, 2}, // 1.5m rounds up
		{"100u", 1000, 1},
		{"1Ki", 1, 1024},
		{"16323600Ki", 1, 16323600 * 1024},
		{"1.5Gi", 1, 1536 * mi},
		{"1k", 1, 1000},
		{"2M", 1, 2_000_000},
		{"1G", 1, 1_000_000_000},
		{"1E", 1, 1_000_000_000_000_000_000},
		{"1e3", 1, 1000},
		{"12E-1", 1000, 1200},
		{"1e+2", 1, 100},
		{"-1", 1000, 0},
		{"+5", 1, 5},
	}
	for _, tc := range cases {
		got, err := parseQuantity(tc.in, tc.scale)
		if err != nil {
			t.Errorf("parseQuantity(%q) = %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("parseQuantity(%q, %d) = %d, want %d", tc.in, tc.scale, got, tc.want)
		}
	}
	for _, bad := range []string{"m", "1.5e", "abc", "1x", "1/2", "0x10", "1e99", "9Ei"} {
		if got, err := parseQuantity(bad, 1000); err == nil {
			t.Errorf("parseQuantity(%q) = %d, want an error", bad, got)
		}
	}
}

// Fixture objects for Sample.

func obj(meta kubernetes.ObjectMeta, spec, status any) kubernetes.Object {
	o := kubernetes.Object{Metadata: meta}
	if spec != nil {
		o.Spec, _ = json.Marshal(spec)
	}
	if status != nil {
		o.Status, _ = json.Marshal(status)
	}
	return o
}

func node(name, uid, cpu, mem string) kubernetes.Object {
	return obj(kubernetes.ObjectMeta{Name: name, UID: uid, Labels: map[string]string{labelHostname: name}}, nil,
		map[string]any{"capacity": resourceList{"cpu": cpu, "memory": mem},
			"allocatable": resourceList{"cpu": cpu, "memory": mem}})
}

func pod(ns, name, nodeName, phase string, labels map[string]string, cpu, mem string) kubernetes.Object {
	return obj(kubernetes.ObjectMeta{Name: name, Namespace: ns, Labels: labels},
		map[string]any{"nodeName": nodeName, "containers": []sampledContainer{ctr(cpu, mem)}},
		map[string]any{"phase": phase})
}

func platformLabels(compID, envID string) map[string]string {
	return map[string]string{labelPlatformComponent: componentName(compID), labelPlatformEnvironment: environmentObjectName(envID)}
}

func claim(ns, name, uid, volume, size string, labels map[string]string) kubernetes.Object {
	return obj(kubernetes.ObjectMeta{Name: name, Namespace: ns, UID: uid, Labels: labels},
		map[string]any{"volumeName": volume, "resources": map[string]any{"requests": resourceList{"storage": size}}}, nil)
}

func localVolume(name, host string) kubernetes.Object {
	return obj(kubernetes.ObjectMeta{Name: name}, map[string]any{"nodeAffinity": map[string]any{"required": map[string]any{
		"nodeSelectorTerms": []any{map[string]any{"matchExpressions": []any{
			map[string]any{"key": labelHostname, "operator": "In", "values": []string{host}}}}}}}}, nil)
}

func deployment(id, compID, envID string) resource.Deployment {
	return resource.Deployment{
		Metadata: resource.Metadata{ID: id, OwnerRefs: []resource.OwnerRef{{Kind: resource.KindEnvironment, ID: envID}}},
		Spec:     resource.DeploymentSpec{Component: compID},
	}
}

func listHandler(t *testing.T, lists map[string][]kubernetes.Object) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		items, ok := lists[r.URL.Path]
		if !ok {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		// Every list is served from the watch cache (spec 030 T025).
		if q := r.URL.RawQuery; q != "resourceVersion=0" {
			t.Errorf("list %s asked %q, want resourceVersion=0", r.URL.Path, q)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
	}
}

func TestSample(t *testing.T) {
	const dp = "dp-app-env"
	lists := map[string][]kubernetes.Object{
		"/api/v1/nodes": {node("n1", "uid-n1", "4", "8Gi"), node("n2", "uid-n2", "2", "4Gi")},
		"/api/v1/pods": {
			pod(dp, "web-1", "n1", "Running", platformLabels("comp-web", "env-dev"), "100m", "64Mi"),
			pod(dp, "web-2", "n2", "Running", platformLabels("comp-web", "env-dev"), "100m", "64Mi"),
			pod(dp, "web-3", "n1", "Pending", platformLabels("comp-web", "env-dev"), "100m", "64Mi"),
			pod(dp, "api-1", "n1", "Running", platformLabels("comp-api", "env-dev"), "200m", "128Mi"),
			// Labels naming no Deployment: never guessed.
			pod(dp, "gone-1", "n1", "Running", platformLabels("comp-gone", "env-dev"), "50m", "16Mi"),
			pod("kube-system", "coredns", "n1", "Running", nil, "100m", "70Mi"),
			pod("serendip-system", "openbao-0", "n2", "Running", nil, "250m", "256Mi"),
			pod("default", "stray", "n2", "Running", nil, "10m", "8Mi"),
			// Hold nothing: finished, unscheduled, or on an unknown node.
			pod(dp, "web-old", "n1", "Succeeded", platformLabels("comp-web", "env-dev"), "1", "1Gi"),
			pod(dp, "web-failed", "n1", "Failed", platformLabels("comp-web", "env-dev"), "1", "1Gi"),
			pod(dp, "web-new", "", "Pending", platformLabels("comp-web", "env-dev"), "1", "1Gi"),
			pod(dp, "web-elsewhere", "n9", "Running", platformLabels("comp-web", "env-dev"), "1", "1Gi"),
		},
		"/api/v1/persistentvolumeclaims": {
			claim(dp, "web-data", "uid-c1", "pv-1", "5Gi", platformLabels("comp-web", "env-dev")),
			claim("serendip-system", "openbao-data", "uid-c2", "pv-2", "1Gi", nil),
			claim("default", "loose", "uid-c3", "", "2Gi", nil),
		},
		"/api/v1/persistentvolumes": {localVolume("pv-1", "n2"), obj(kubernetes.ObjectMeta{Name: "pv-2"}, map[string]any{}, nil)},
	}
	deps := []resource.Deployment{
		deployment("dep-web", "comp-web", "env-dev"),
		deployment("dep-api", "comp-api", "env-dev"),
		deployment("dep-orphan", "comp-x", ""), // no Environment: not indexed
	}
	s := NewSampler(newTestKubeClient(t, listHandler(t, lists)),
		func(context.Context) ([]resource.Deployment, error) { return deps, nil },
		[]string{"kube-system", "serendip-system"})
	at := time.Date(2026, 12, 5, 10, 5, 0, 0, time.FixedZone("x", 3600))
	s.now = func() time.Time { return at }

	got, err := s.Sample(context.Background())
	if err != nil {
		t.Fatalf("Sample() = %v", err)
	}
	q := func(cpu, memMi int64) cost.Quantities { return cost.Quantities{CPUMilli: cpu, MemoryBytes: memMi * mi} }
	want := reconcile.ClusterSample{
		At: at.UTC(),
		Nodes: []reconcile.NodeSample{
			{Name: "n1", UID: "uid-n1", Capacity: q(4000, 8192), Allocatable: q(4000, 8192), Holders: []reconcile.HolderSample{
				{Holder: "dep-api", Requests: q(200, 128)},
				{Holder: "dep-web", Requests: q(200, 128)},
				{Holder: cost.HolderPlatform, Requests: q(100, 70)},
				{Holder: cost.HolderUnattributed, Requests: q(50, 16)},
			}},
			{Name: "n2", UID: "uid-n2", Capacity: q(2000, 4096), Allocatable: q(2000, 4096), Holders: []reconcile.HolderSample{
				{Holder: "dep-web", Requests: q(100, 64)},
				{Holder: cost.HolderPlatform, Requests: q(250, 256)},
				{Holder: cost.HolderUnattributed, Requests: q(10, 8)},
			}},
		},
		Claims: []reconcile.ClaimSample{
			{UID: "uid-c1", NodeUID: "uid-n2", Holder: "dep-web", Bytes: 5 << 30},
			{UID: "uid-c2", Holder: cost.HolderPlatform, Bytes: 1 << 30},
			{UID: "uid-c3", Holder: cost.HolderUnattributed, Bytes: 2 << 30},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Sample() =\n%+v\nwant\n%+v", got, want)
	}
}

// A claim mounted by three pods of two Deployments counts once, by its
// owner (spec criterion 13).
func TestSample_SharedClaimCountsOnce(t *testing.T) {
	const dp = "dp-app-env"
	mounting := func(name string, labels map[string]string) kubernetes.Object {
		return obj(kubernetes.ObjectMeta{Name: name, Namespace: dp, Labels: labels},
			map[string]any{"nodeName": "n1", "containers": []sampledContainer{ctr("100m", "64Mi")},
				"volumes": []any{map[string]any{"name": "data", "persistentVolumeClaim": map[string]any{"claimName": "shared"}}}},
			map[string]any{"phase": "Running"})
	}
	lists := map[string][]kubernetes.Object{
		"/api/v1/nodes": {node("n1", "uid-n1", "4", "8Gi")},
		"/api/v1/pods": {
			mounting("web-1", platformLabels("comp-web", "env-dev")),
			mounting("web-2", platformLabels("comp-web", "env-dev")),
			mounting("api-1", platformLabels("comp-api", "env-dev")),
		},
		"/api/v1/persistentvolumeclaims": {claim(dp, "shared", "uid-shared", "pv-1", "5Gi", platformLabels("comp-web", "env-dev"))},
		"/api/v1/persistentvolumes":      {localVolume("pv-1", "n1")},
	}
	deps := []resource.Deployment{deployment("dep-web", "comp-web", "env-dev"), deployment("dep-api", "comp-api", "env-dev")}
	s := NewSampler(newTestKubeClient(t, listHandler(t, lists)),
		func(context.Context) ([]resource.Deployment, error) { return deps, nil }, nil)

	got, err := s.Sample(context.Background())
	if err != nil {
		t.Fatalf("Sample() = %v", err)
	}
	want := []reconcile.ClaimSample{{UID: "uid-shared", NodeUID: "uid-n1", Holder: "dep-web", Bytes: 5 << 30}}
	if !reflect.DeepEqual(got.Claims, want) {
		t.Errorf("Claims = %+v, want %+v", got.Claims, want)
	}
}

func TestSample_ListErrorFails(t *testing.T) {
	s := NewSampler(newTestKubeClient(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}), func(context.Context) ([]resource.Deployment, error) { return nil, nil }, nil)
	if _, err := s.Sample(context.Background()); err == nil {
		t.Error("Sample() with a failing API = nil error")
	}
}

// One object the sampler can't read is skipped; the rest of the sample
// still counts (T017).
func TestSample_SkipsUnreadableObjects(t *testing.T) {
	const dp = "dp-app-env"
	lists := map[string][]kubernetes.Object{
		"/api/v1/nodes": {node("n1", "uid-n1", "4", "8Gi"), node("bad", "uid-bad", "lots", "8Gi")},
		"/api/v1/pods": {
			pod(dp, "web-1", "n1", "Running", platformLabels("comp-web", "env-dev"), "100m", "64Mi"),
			pod(dp, "web-odd", "n1", "Running", platformLabels("comp-web", "env-dev"), "lots", "64Mi"),
			pod(dp, "web-on-bad", "bad", "Running", platformLabels("comp-web", "env-dev"), "100m", "64Mi"),
		},
		"/api/v1/persistentvolumeclaims": {
			claim(dp, "odd", "uid-odd", "", "lots", nil),
			claim("default", "loose", "uid-c3", "", "2Gi", nil),
		},
		"/api/v1/persistentvolumes": {},
	}
	deps := []resource.Deployment{deployment("dep-web", "comp-web", "env-dev")}
	s := NewSampler(newTestKubeClient(t, listHandler(t, lists)),
		func(context.Context) ([]resource.Deployment, error) { return deps, nil }, nil)

	got, err := s.Sample(context.Background())
	if err != nil {
		t.Fatalf("Sample() = %v", err)
	}
	if len(got.Nodes) != 1 || got.Nodes[0].UID != "uid-n1" {
		t.Fatalf("Nodes = %+v, want only uid-n1", got.Nodes)
	}
	wantHolders := []reconcile.HolderSample{{Holder: "dep-web", Requests: cost.Quantities{CPUMilli: 100, MemoryBytes: 64 * mi}}}
	if !reflect.DeepEqual(got.Nodes[0].Holders, wantHolders) {
		t.Errorf("Holders = %+v, want %+v", got.Nodes[0].Holders, wantHolders)
	}
	wantClaims := []reconcile.ClaimSample{{UID: "uid-c3", Holder: cost.HolderUnattributed, Bytes: 2 << 30}}
	if !reflect.DeepEqual(got.Claims, wantClaims) {
		t.Errorf("Claims = %+v, want %+v", got.Claims, wantClaims)
	}
}

// An app's volume has a claim without the platform's labels (spec 032), so
// it's the Deployment's whose pods mount it.
func TestSample_AppVolumeIsItsMountersDeployment(t *testing.T) {
	const dp = "dp-app-env"
	mounting := func(name, node, phase string, labels map[string]string, claim string) kubernetes.Object {
		return obj(kubernetes.ObjectMeta{Name: name, Namespace: dp, Labels: labels},
			map[string]any{"nodeName": node, "containers": []sampledContainer{ctr("100m", "64Mi")},
				"volumes": []any{map[string]any{"name": "cfg"},
					map[string]any{"name": "vol-data", "persistentVolumeClaim": map[string]any{"claimName": claim}}}},
			map[string]any{"phase": phase})
	}
	web, api := platformLabels("comp-web", "env-dev"), platformLabels("comp-api", "env-dev")
	volume := map[string]string{"serendip.dev/volume-id": "v"}
	lists := map[string][]kubernetes.Object{
		"/api/v1/nodes": {node("n1", "uid-n1", "4", "8Gi")},
		"/api/v1/pods": {
			mounting("web-1", "n1", "Running", web, "data"),
			mounting("backup-1", "n1", "Running", nil, "data"), // a backup's Job
			mounting("web-2", "", "Pending", web, "waiting"),
			mounting("web-old", "n1", "Succeeded", web, "finished"),
			mounting("web-3", "n1", "Running", web, "both"),
			mounting("api-1", "n1", "Running", api, "both"),
			mounting("web-4", "n1", "Running", web, "both"),
		},
		"/api/v1/persistentvolumeclaims": {
			claim(dp, "data", "uid-1-mounted", "", "1Gi", volume),
			claim("dp-other", "data", "uid-2-same-name", "", "1Gi", volume),
			claim(dp, "waiting", "uid-3-pending", "", "1Gi", volume),
			claim(dp, "finished", "uid-4-finished", "", "1Gi", volume),
			claim(dp, "both", "uid-5-both", "", "1Gi", volume),
			claim(dp, "kept", "uid-6-unattached", "", "1Gi", volume),
		},
		"/api/v1/persistentvolumes": {},
	}
	deps := []resource.Deployment{deployment("dep-web", "comp-web", "env-dev"), deployment("dep-api", "comp-api", "env-dev")}
	s := NewSampler(newTestKubeClient(t, listHandler(t, lists)),
		func(context.Context) ([]resource.Deployment, error) { return deps, nil }, nil)

	got, err := s.Sample(context.Background())
	if err != nil {
		t.Fatalf("Sample() = %v", err)
	}
	want := map[string]string{
		"uid-1-mounted": "dep-web", "uid-2-same-name": cost.HolderUnattributed, "uid-3-pending": "dep-web",
		"uid-4-finished": cost.HolderUnattributed, "uid-5-both": cost.HolderUnattributed, "uid-6-unattached": cost.HolderUnattributed,
	}
	holders := map[string]string{}
	for _, c := range got.Claims {
		holders[c.UID] = c.Holder
	}
	if !reflect.DeepEqual(holders, want) {
		t.Errorf("holders = %v, want %v", holders, want)
	}
}
