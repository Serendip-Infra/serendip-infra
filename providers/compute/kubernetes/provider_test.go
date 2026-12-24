package kubernetes

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	kube "github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// fakeAPI is a Kubernetes API server: lists by path (query included),
// node gets, and recorded writes. evictions answers each pod's eviction
// with its next status, then 201.
type fakeAPI struct {
	mu        sync.Mutex
	lists     map[string]string
	nodes     map[string]string
	evictions map[string][]int
	writes    []string
	bodies    []string
	// onEvict runs on each eviction request, after its answer is chosen.
	onEvict func()
}

func (f *fakeAPI) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := r.URL.Path
	if r.URL.RawQuery != "" {
		path += "?" + r.URL.RawQuery
	}
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodGet {
		if l, ok := f.lists[path]; ok {
			_, _ = io.WriteString(w, `{"items":[`+l+`]}`)
			return
		}
		if n, ok := f.nodes[strings.TrimPrefix(r.URL.Path, "/api/v1/nodes/")]; ok {
			_, _ = io.WriteString(w, n)
			return
		}
		http.Error(w, `{"message":"not found"}`, http.StatusNotFound)
		return
	}
	body, _ := io.ReadAll(r.Body)
	f.writes = append(f.writes, r.Method+" "+r.URL.Path)
	f.bodies = append(f.bodies, string(body))
	switch {
	case strings.HasSuffix(r.URL.Path, "/eviction"):
		pod := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/namespaces/"), "/eviction")
		pod = strings.Replace(pod, "/pods/", "/", 1)
		if f.onEvict != nil {
			defer f.onEvict()
		}
		if s := f.evictions[pod]; len(s) > 0 {
			f.evictions[pod] = s[1:]
			w.WriteHeader(s[0])
			_, _ = io.WriteString(w, `{"kind":"Status","message":"Cannot evict pod as it would violate the pod's disruption budget."}`)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"kind":"Status","status":"Success"}`)
	case r.Method == http.MethodPatch || r.Method == http.MethodDelete:
		name := strings.TrimPrefix(r.URL.Path, "/api/v1/nodes/")
		if _, ok := f.nodes[name]; !ok {
			http.Error(w, `{"message":"not found"}`, http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, f.nodes[name])
	default:
		http.Error(w, "unexpected", http.StatusBadRequest)
	}
}

func newFake(t *testing.T, f *fakeAPI, cfg Config) *Provider {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(f.handle))
	t.Cleanup(srv.Close)
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	client, err := kube.NewClient(kube.Config{Host: srv.URL, CAData: caPEM})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	p := NewProvider(client, cfg)
	return p
}

const (
	nodeServer = `{"metadata":{"name":"node-1","uid":"u1","labels":{"kubernetes.io/hostname":"node-1",
		"node-role.kubernetes.io/control-plane":"true","node-role.kubernetes.io/etcd":"true"}},
		"spec":{},
		"status":{"conditions":[{"type":"MemoryPressure","status":"False"},{"type":"Ready","status":"True"}],
		"addresses":[{"type":"Hostname","address":"node-1"},{"type":"ExternalIP","address":"203.0.113.5"},{"type":"InternalIP","address":"10.0.0.1"}],
		"nodeInfo":{"kubeletVersion":"v1.36.4+k3s1","osImage":"Ubuntu 24.04.5 LTS","kernelVersion":"6.8.0-90-generic","architecture":"amd64"},
		"capacity":{"cpu":"8","memory":"7999084Ki","ephemeral-storage":"122570280Ki"},
		"allocatable":{"cpu":"8","memory":"7896684Ki","ephemeral-storage":"119237286388"}}}`
	nodeWorker = `{"metadata":{"name":"node-2","uid":"u2","labels":{"kubernetes.io/hostname":"host-2"}},
		"spec":{"unschedulable":true},
		"status":{"conditions":[{"type":"Ready","status":"Unknown"}],"addresses":[{"type":"InternalIP","address":"10.0.0.2"}],
		"nodeInfo":{"kubeletVersion":"v1.36.4+k3s1"}}}`
)

func TestNodes(t *testing.T) {
	f := &fakeAPI{lists: map[string]string{"/api/v1/nodes": nodeServer + "," + nodeWorker}}
	got, err := newFake(t, f, Config{}).Nodes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []reconcile.ClusterNode{
		{Name: "node-1", UID: "u1", Ready: true, ControlPlane: true, DatastoreMember: true, Version: "v1.36.4+k3s1",
			Addresses:     []string{"10.0.0.1", "203.0.113.5"},
			CPUMillicores: 8000, AllocatableMemory: 7896684 << 10, MemoryCapacity: 7999084 << 10, DiskCapacity: 122570280 << 10,
			OS: "Ubuntu 24.04.5 LTS", Kernel: "6.8.0-90-generic", Arch: "amd64"},
		{Name: "node-2", UID: "u2", Version: "v1.36.4+k3s1", Addresses: []string{"10.0.0.2"}, Unschedulable: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Nodes =\n%+v\nwant\n%+v", got, want)
	}
}

func TestSetSchedulable(t *testing.T) {
	f := &fakeAPI{nodes: map[string]string{"node-2": nodeWorker}}
	p := newFake(t, f, Config{})
	ctx := context.Background()
	if err := p.SetSchedulable(ctx, "node-2", false); err != nil {
		t.Fatal(err)
	}
	if err := p.SetSchedulable(ctx, "node-2", true); err != nil {
		t.Fatal(err)
	}
	wantBodies := []string{`{"spec":{"unschedulable":true}}`, `{"spec":{"unschedulable":false}}`}
	if !reflect.DeepEqual(f.writes, []string{"PATCH /api/v1/nodes/node-2", "PATCH /api/v1/nodes/node-2"}) {
		t.Errorf("writes = %v", f.writes)
	}
	for i, b := range f.bodies {
		if strings.TrimSpace(b) != wantBodies[i] {
			t.Errorf("body %d = %s, want %s", i, b, wantBodies[i])
		}
	}
	if err := p.SetSchedulable(ctx, "gone", false); !errors.Is(err, reconcile.ErrNotInCluster) {
		t.Errorf("SetSchedulable(gone) = %v, want ErrNotInCluster", err)
	}
}

func TestDeleteNode(t *testing.T) {
	f := &fakeAPI{nodes: map[string]string{"node-2": nodeWorker}}
	p := newFake(t, f, Config{})
	for _, name := range []string{"node-2", "gone"} {
		if err := p.DeleteNode(context.Background(), name); err != nil {
			t.Errorf("DeleteNode(%s) = %v", name, err)
		}
	}
	if !reflect.DeepEqual(f.writes, []string{"DELETE /api/v1/nodes/node-2", "DELETE /api/v1/nodes/gone"}) {
		t.Errorf("writes = %v", f.writes)
	}
}

// volumes: pv-a is node-2's by hostname label; pv-b is node-1's; pv-c is
// node-2's but unbound; pv-d has no affinity; pv-e has two terms, one
// elsewhere; pv-f lists another host besides node-2's; pv-g (an
// ephemeral volume's claim) and pv-h (a claim named as pv-a's, in another
// namespace) are node-2's.
const volumes = `
{"metadata":{"name":"pv-a"},"spec":{"claimRef":{"namespace":"app","name":"data"},
  "nodeAffinity":{"required":{"nodeSelectorTerms":[{"matchExpressions":[{"key":"kubernetes.io/hostname","operator":"In","values":["host-2"]}]}]}}},
  "status":{"phase":"Bound"}},
{"metadata":{"name":"pv-b"},"spec":{"claimRef":{"namespace":"app","name":"other"},
  "nodeAffinity":{"required":{"nodeSelectorTerms":[{"matchExpressions":[{"key":"kubernetes.io/hostname","operator":"In","values":["node-1"]}]}]}}},
  "status":{"phase":"Bound"}},
{"metadata":{"name":"pv-c"},"spec":{
  "nodeAffinity":{"required":{"nodeSelectorTerms":[{"matchExpressions":[{"key":"kubernetes.io/hostname","operator":"In","values":["node-2"]}]}]}}},
  "status":{"phase":"Available"}},
{"metadata":{"name":"pv-d"},"spec":{"claimRef":{"namespace":"app","name":"shared"}},"status":{"phase":"Bound"}},
{"metadata":{"name":"pv-e"},"spec":{"claimRef":{"namespace":"app","name":"either"},
  "nodeAffinity":{"required":{"nodeSelectorTerms":[
    {"matchExpressions":[{"key":"kubernetes.io/hostname","operator":"In","values":["node-2"]}]},
    {"matchExpressions":[{"key":"kubernetes.io/hostname","operator":"In","values":["node-1"]}]}]}}},
  "status":{"phase":"Bound"}},
{"metadata":{"name":"pv-f"},"spec":{"claimRef":{"namespace":"app","name":"two"},
  "nodeAffinity":{"required":{"nodeSelectorTerms":[{"matchExpressions":[{"key":"kubernetes.io/hostname","operator":"In","values":["node-2","node-1"]}]}]}}},
  "status":{"phase":"Bound"}},
{"metadata":{"name":"pv-g"},"spec":{"claimRef":{"namespace":"app","name":"eph-scratch"},
  "nodeAffinity":{"required":{"nodeSelectorTerms":[{"matchExpressions":[{"key":"kubernetes.io/hostname","operator":"In","values":["host-2"]}]}]}}},
  "status":{"phase":"Bound"}},
{"metadata":{"name":"pv-h"},"spec":{"claimRef":{"namespace":"other","name":"data"},
  "nodeAffinity":{"required":{"nodeSelectorTerms":[{"matchExpressions":[{"key":"kubernetes.io/hostname","operator":"In","values":["host-2"]}]}]}}},
  "status":{"phase":"Bound"}}`

func TestLocalVolumes(t *testing.T) {
	f := &fakeAPI{
		lists: map[string]string{"/api/v1/persistentvolumes": volumes},
		nodes: map[string]string{"node-2": nodeWorker},
	}
	p := newFake(t, f, Config{})
	got, err := p.LocalVolumes(context.Background(), "node-2")
	if err != nil {
		t.Fatal(err)
	}
	want := []reconcile.VolumeRef{
		{Volume: "pv-a", ClaimNamespace: "app", Claim: "data"},
		{Volume: "pv-g", ClaimNamespace: "app", Claim: "eph-scratch"},
		{Volume: "pv-h", ClaimNamespace: "other", Claim: "data"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("LocalVolumes(node-2) = %+v, want %+v", got, want)
	}
	// A machine the cluster no longer has is matched by its name alone.
	got, err = p.LocalVolumes(context.Background(), "node-1")
	if err != nil {
		t.Fatal(err)
	}
	want = []reconcile.VolumeRef{{Volume: "pv-b", ClaimNamespace: "app", Claim: "other"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("LocalVolumes(node-1) = %+v, want %+v", got, want)
	}
}

func pod(ns, name, extra string) string {
	return `{"metadata":{"namespace":"` + ns + `","name":"` + name + `"` + extra + `}`
}

// owned is a pod's metadata tail with a controlling owner.
func owned(kind, name, more string) string {
	return `,"ownerReferences":[{"kind":"` + kind + `","name":"` + name + `","apiVersion":"apps/v1","uid":"o","controller":true}]` + more + `}`
}

func TestEvict(t *testing.T) {
	const onNode = `,"spec":{"nodeName":"node-2"},"status":{"phase":"Running"}`
	rs := func(more string) string { return owned("ReplicaSet", "rs", more) }
	withVolume := func(vol string) string {
		return `,"spec":{"nodeName":"node-2","volumes":[` + vol + `]},"status":{"phase":"Running"}`
	}
	pods := strings.Join([]string{
		pod("app", "web", rs("")+onNode),
		pod("kube-system", "cilium-x", owned("DaemonSet", "cilium", "")+onNode),
		pod("kube-system", "static", owned("Node", "node-2", `,"annotations":{"kubernetes.io/config.mirror":"abc"}`)+onNode),
		pod("app", "done", rs("")+`,"spec":{"nodeName":"node-2"},"status":{"phase":"Succeeded"}`),
		pod("app", "leaving", rs(`,"deletionTimestamp":"2026-12-08T10:00:00Z"`)+onNode),
		pod("app", "db", rs("")+withVolume(`{"name":"d","persistentVolumeClaim":{"claimName":"data"}}`)),
		pod("other", "db2", rs("")+withVolume(`{"name":"d","persistentVolumeClaim":{"claimName":"data"}}`)),
		pod("app", "eph", rs("")+withVolume(`{"name":"scratch","ephemeral":{"volumeClaimTemplate":{}}}`)),
		pod("app", "bare", `,"ownerReferences":[{"kind":"ReplicaSet","name":"x","apiVersion":"apps/v1","uid":"o"}]}`+onNode),
		pod("app", "guarded", rs("")+onNode),
		pod("app", "stubborn", rs("")+onNode),
		pod("app", "gone", rs("")+onNode),
		pod("app", "elsewhere", rs("")+`,"spec":{"nodeName":"node-1"},"status":{"phase":"Running"}`),
	}, ",")
	newF := func() *fakeAPI {
		return &fakeAPI{
			lists: map[string]string{
				"/api/v1/persistentvolumes":                         volumes,
				"/api/v1/pods?fieldSelector=spec.nodeName%3Dnode-2": pods,
			},
			nodes: map[string]string{"node-2": nodeWorker},
			evictions: map[string][]int{
				"app/guarded":  {429},           // the budget frees up by the second pass
				"app/stubborn": {429, 429, 429}, // it never does
				"app/gone":     {404},
			},
		}
	}
	const budget = "Cannot evict pod as it would violate the pod's disruption budget."
	leaving := func(ns, name string) reconcile.PodRef {
		return reconcile.PodRef{Namespace: ns, Name: name, Reason: reconcile.PodTerminating, Message: "asked to leave"}
	}
	localVol := func(ns, name, vol string) reconcile.PodRef {
		return reconcile.PodRef{Namespace: ns, Name: name, Reason: reconcile.PodLocalVolume, Message: "uses volume " + vol + " on this machine's disk"}
	}

	t.Run("nothing acknowledged", func(t *testing.T) {
		f := newF()
		got, err := newFake(t, f, Config{}).Evict(context.Background(), "node-2", nil)
		if err != nil {
			t.Fatal(err)
		}
		want := []reconcile.PodRef{
			{Namespace: "app", Name: "bare", Reason: reconcile.PodUnmanaged, Message: "no controller would start it again elsewhere"},
			localVol("app", "db", "pv-a"),
			localVol("app", "eph", "pv-g"),
			{Namespace: "app", Name: "guarded", Reason: reconcile.PodDisruptionBudget, Message: budget},
			{Namespace: "app", Name: "leaving", Reason: reconcile.PodTerminating, Message: "stopping"},
			{Namespace: "app", Name: "stubborn", Reason: reconcile.PodDisruptionBudget, Message: budget},
			leaving("app", "web"),
			localVol("other", "db2", "pv-h"),
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("remaining =\n%+v\nwant\n%+v", got, want)
		}
		evictions := 0
		for _, w := range f.writes {
			if strings.HasSuffix(w, "/eviction") {
				evictions++
			}
			for _, never := range []string{"cilium-x", "static", "done", "leaving", "/db", "/eph/", "/bare/", "elsewhere"} {
				if strings.Contains(w, never) {
					t.Errorf("evicted %s: %s", never, w)
				}
			}
		}
		// Each once: web, guarded, stubborn, gone.
		if evictions != 4 {
			t.Errorf("eviction calls = %d, want 4: %v", evictions, f.writes)
		}
		if !strings.Contains(f.bodies[0], `"kind":"Eviction"`) || !strings.Contains(f.bodies[0], `"apiVersion":"policy/v1"`) {
			t.Errorf("eviction body = %s", f.bodies[0])
		}
	})

	t.Run("acknowledged by volume, not by claim name", func(t *testing.T) {
		f := newF()
		got, err := newFake(t, f, Config{}).Evict(context.Background(), "node-2", []string{"pv-a", "pv-g"})
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range []string{"POST /api/v1/namespaces/app/pods/db/eviction", "POST /api/v1/namespaces/app/pods/eph/eviction"} {
			if !slices.Contains(f.writes, w) {
				t.Errorf("%s missing: %v", w, f.writes)
			}
		}
		if !slices.Contains(got, localVol("other", "db2", "pv-h")) {
			t.Errorf("other/db2 (claim data, volume pv-h) left the machine: %+v", got)
		}
	})

	t.Run("refused otherwise", func(t *testing.T) {
		f := newF()
		f.evictions["app/web"] = []int{500}
		got, err := newFake(t, f, Config{}).Evict(context.Background(), "node-2", nil)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(got, reconcile.PodRef{Namespace: "app", Name: "web", Reason: reconcile.PodEvictionRefused, Message: budget}) {
			t.Errorf("remaining = %+v, want web refused", got)
		}
	})

	t.Run("a held pod is asked again on the next pass", func(t *testing.T) {
		p := newFake(t, newF(), Config{})
		if _, err := p.Evict(context.Background(), "node-2", nil); err != nil {
			t.Fatal(err)
		}
		got, err := p.Evict(context.Background(), "node-2", nil)
		if err != nil || !slices.Contains(got, leaving("app", "guarded")) {
			t.Errorf("second pass = %+v, %v, want app/guarded leaving", got, err)
		}
	})

	t.Run("context cancelled between pods", func(t *testing.T) {
		f := newF()
		p := newFake(t, f, Config{})
		ctx, cancel := context.WithCancel(context.Background())
		f.onEvict = cancel // cancelled by the first eviction
		got, err := p.Evict(ctx, "node-2", nil)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Evict = %v, want context.Canceled", err)
		}
		if len(got) == 0 {
			t.Error("a cancelled pass dropped what it had seen")
		}
	})
}

func TestManagedObjectsAndMissing(t *testing.T) {
	f := &fakeAPI{lists: map[string]string{
		"/api/v1/namespaces": `{"metadata":{"name":"openbao","uid":"n1"}},{"metadata":{"name":"default","uid":"n2"}},` +
			`{"metadata":{"name":"dp-app","uid":"n3","labels":{"openchoreo.dev/project":"app"}}}`,
		"/apis/apps/v1/deployments":                               pod("openbao", "bao", `,"uid":"d1"}`) + "," + pod("default", "x", `,"uid":"d2"}`) + "," + pod("dp-app", "web", `,"uid":"d3","labels":{"openchoreo.dev/component":"web"}}`),
		"/apis/apps/v1/statefulsets":                              ``,
		"/apis/apiextensions.k8s.io/v1/customresourcedefinitions": ``,
		"/apis/apps/v1/daemonsets":                                pod("kube-system", "cilium", `,"uid":"ds1"}`),
		"/api/v1/services":                                        pod("default", "kubernetes", `,"uid":"s1"}`),
		"/api/v1/persistentvolumeclaims":                          pod("dp-app", "data", `,"uid":"c1"}`), // no label: its namespace counts
		"/api/v1/persistentvolumes": `{"metadata":{"name":"pv-1","uid":"v1"},"spec":{"claimRef":{"namespace":"dp-app","name":"data"}}},` +
			`{"metadata":{"name":"pv-2","uid":"v2"},"spec":{"claimRef":{"namespace":"default","name":"other"}}}`,
	}}
	p := newFake(t, f, Config{
		PlatformNamespaces: map[string][]string{"openbao": {"secrets"}, "kube-system": {"cluster"}},
		ManagedLabels:      []string{"openchoreo.dev/component", "openchoreo.dev/project"},
	})
	snap, err := p.ManagedObjects(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var uids []string
	for _, o := range snap.Objects {
		uids = append(uids, o.UID)
	}
	if want := []string{"ds1", "d3", "d1", "n3", "n1", "v1", "c1"}; !reflect.DeepEqual(uids, want) {
		t.Errorf("snapshot UIDs = %v, want %v", uids, want)
	}
	if c := snap.Counts(); c["Deployment"] != 2 || c["PersistentVolume"] != 1 {
		t.Errorf("Counts = %v", c)
	}

	// After: bao re-created (new UID), the claim gone.
	after := reconcile.Snapshot{Objects: []reconcile.ObjectRef{
		{Kind: "Namespace", Name: "openbao", UID: "n1"},
		{Kind: "Namespace", Name: "dp-app", UID: "n3"},
		{Kind: "Deployment", Namespace: "openbao", Name: "bao", UID: "d1-new"},
		{Kind: "Deployment", Namespace: "dp-app", Name: "web", UID: "d3"},
		{Kind: "DaemonSet", Namespace: "kube-system", Name: "cilium", UID: "ds1"},
		{Kind: "PersistentVolume", Name: "pv-1", UID: "v1"},
	}}
	missing := snap.Missing(after)
	if len(missing) != 2 || missing[0].Name != "bao" || missing[1].Name != "data" {
		t.Errorf("Missing = %+v, want bao then data", missing)
	}
	if len(snap.Missing(snap)) != 0 {
		t.Error("a snapshot misses something from itself")
	}
}

func TestPlatformWorkloads(t *testing.T) {
	running := func(ns, name, owner, ownerKind, hash, node, ready string) string {
		labels := ""
		if hash != "" {
			labels = `,"labels":{"pod-template-hash":"` + hash + `"}`
		}
		return pod(ns, name, owned(ownerKind, owner, labels)+
			`,"spec":{"nodeName":"`+node+`"},"status":{"phase":"Running","conditions":[{"type":"Ready","status":"`+ready+`"}]}`)
	}
	f := &fakeAPI{lists: map[string]string{
		"/apis/apps/v1/deployments": pod("kube-system", "coredns", `}`) + "," + pod("serendip-system", "injector", `}`) + "," +
			pod("serendip-system", "idle", `}`) + "," + pod("default", "app", `}`) + "," + pod("serendip-system", "openbao", `}`),
		"/apis/apps/v1/statefulsets": pod("serendip-system", "openbao", `}`),
		"/api/v1/pods?fieldSelector=status.phase%3DRunning": strings.Join([]string{
			running("kube-system", "coredns-7f-b", "coredns-7f", "ReplicaSet", "7f", "node-2", "True"),
			running("kube-system", "coredns-7f-a", "coredns-7f", "ReplicaSet", "7f", "node-1", "True"),
			running("kube-system", "coredns-7f-c", "coredns-7f", "ReplicaSet", "7f", "node-3", "False"), // not ready
			running("serendip-system", "openbao-0", "openbao", "StatefulSet", "", "node-1", "True"),
			running("serendip-system", "injector-5c-a", "injector-5c", "ReplicaSet", "5c", "node-1", "True"),
			running("serendip-system", "idle-x", "idle-x", "ReplicaSet", "", "node-1", "True"), // no hash: no Deployment's
			running("kube-system", "cilium-a", "cilium", "DaemonSet", "", "node-1", "True"),
			running("default", "app-9-a", "app-9", "ReplicaSet", "9", "node-2", "True"),
		}, ","),
	}}
	p := newFake(t, f, Config{PlatformNamespaces: map[string][]string{
		"serendip-system": {"secrets", "storage"}, "kube-system": {"cluster"},
	}})
	got, err := p.PlatformWorkloads(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	both := []string{"secrets", "storage"}
	want := []reconcile.WorkloadPlacement{
		{Packages: []string{"cluster"}, Kind: "Deployment", Workload: "kube-system/coredns", Nodes: []string{"node-1", "node-2"}},
		{Packages: both, Kind: "Deployment", Workload: "serendip-system/idle"},
		{Packages: both, Kind: "Deployment", Workload: "serendip-system/injector", Nodes: []string{"node-1"}},
		{Packages: both, Kind: "Deployment", Workload: "serendip-system/openbao"},
		{Packages: both, Kind: "StatefulSet", Workload: "serendip-system/openbao", Nodes: []string{"node-1"}},
	}
	if !reflect.DeepEqual(got, want) {
		gj, _ := json.Marshal(got)
		t.Errorf("PlatformWorkloads = %s", gj)
	}
}

func TestComponentWorkloads(t *testing.T) {
	w := func(ns, name, component, spec string) string {
		labels := ""
		if component != "" {
			labels = `,"labels":{"platform/component":"` + component + `"}`
		}
		return `{"metadata":{"namespace":"` + ns + `","name":"` + name + `"` + labels + `},"spec":` + spec + `}`
	}
	pvc := func(claim string) string {
		return `"template":{"spec":{"volumes":[{"name":"v","persistentVolumeClaim":{"claimName":"` + claim + `"}}]}}`
	}
	stsVolume := `,{"metadata":{"name":"pv-s"},"spec":{"claimRef":{"namespace":"app","name":"data-db-0"},
  "nodeAffinity":{"required":{"nodeSelectorTerms":[{"matchExpressions":[{"key":"kubernetes.io/hostname","operator":"In","values":["host-2"]}]}]}}},
  "status":{"phase":"Bound"}},
{"metadata":{"name":"pv-t"},"spec":{"claimRef":{"namespace":"app","name":"data-db-x-0"},
  "nodeAffinity":{"required":{"nodeSelectorTerms":[{"matchExpressions":[{"key":"kubernetes.io/hostname","operator":"In","values":["host-2"]}]}]}}},
  "status":{"phase":"Bound"}},
{"metadata":{"name":"pv-u"},"spec":{"claimRef":{"namespace":"app","name":"eph-store-7c-x1-scratch"},
  "nodeAffinity":{"required":{"nodeSelectorTerms":[{"matchExpressions":[{"key":"kubernetes.io/hostname","operator":"In","values":["host-2"]}]}]}}},
  "status":{"phase":"Bound"}}`
	f := &fakeAPI{lists: map[string]string{
		"/api/v1/persistentvolumes": volumes + stsVolume,
		"/apis/apps/v1/deployments": strings.Join([]string{
			w("app", "web", "web", `{"replicas":1,`+pvc("data")+`}`),                                                     // tied, single
			w("app", "api", "api", `{"replicas":3,`+pvc("shared")+`}`),                                                   // shared volume: neither
			w("app", "eph", "api", `{"replicas":2,"template":{"spec":{"volumes":[{"name":"scratch","ephemeral":{}}]}}}`), // eph-scratch, eph-store-…: not its pods' claims
			w("app", "spread", "two", `{"replicas":2,`+pvc("two")+`}`),
			w("app", "spread2", "two", `{"replicas":2,`+pvc("either")+`}`),
			w("app", "eph-store", "store", `{"replicas":2,"template":{"spec":{"volumes":[{"name":"scratch","ephemeral":{}}]}}}`), // tied: eph-store-7c-x1-scratch                                                   // on either of two machines
			w("app", "zero", "zero", `{"replicas":0}`),                                                                           // scaled to zero
			w("app", "plain", "", `{"replicas":1}`),                                                                              // no Component's
			w("kube-system", "coredns", "x", `{"replicas":1}`),                                                                   // the platform's
			w("other", "web", "web", `{"template":{"spec":{}}}`),                                                                 // one replica by default
		}, ","),
		"/apis/apps/v1/statefulsets": strings.Join([]string{
			w("app", "db", "db", `{"replicas":0,"volumeClaimTemplates":[{"metadata":{"name":"data"}}]}`),      // scaled to zero, its claims kept: tied
			w("app", "d", "d", `{"volumeClaimTemplates":[{"metadata":{"name":"data"}}]}`),                     // one replica; data-db-0 isn't its
			w("app", "db-x-y", "dbx", `{"replicas":2,"volumeClaimTemplates":[{"metadata":{"name":"data"}}]}`), // data-db-x-0 isn't its
		}, ","),
	}}
	p := newFake(t, f, Config{PlatformNamespaces: map[string][]string{"kube-system": {"cluster"}}, ComponentLabel: "platform/component"})
	tied, single, err := p.ComponentWorkloads(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// Tied: app/web, app/store, app/db. Single: app/web, other/web, app/d.
	if tied != 3 || single != 3 {
		t.Errorf("ComponentWorkloads = %d tied, %d single; want 3, 3", tied, single)
	}
	if _, _, err := newFake(t, f, Config{}).ComponentWorkloads(context.Background()); err == nil {
		t.Error("ComponentWorkloads without a component label: no error")
	}
}

// PodsOn lists what a drain would move, as Evict filters it, and writes
// nothing.
func TestPodsOn(t *testing.T) {
	const onNode = `,"spec":{"nodeName":"node-2"},"status":{"phase":"Running"}`
	f := &fakeAPI{lists: map[string]string{"/api/v1/pods?fieldSelector=spec.nodeName%3Dnode-2": strings.Join([]string{
		pod("app", "web", owned("ReplicaSet", "rs", "")+onNode),
		pod("app", "bare", `}`+onNode), // no controller: a drain can't move it, but it's on the list
		pod("kube-system", "cilium-x", owned("DaemonSet", "cilium", "")+onNode),
		pod("kube-system", "static", owned("Node", "node-2", `,"annotations":{"kubernetes.io/config.mirror":"abc"}`)+onNode),
		pod("app", "done", owned("ReplicaSet", "rs", "")+`,"spec":{"nodeName":"node-2"},"status":{"phase":"Succeeded"}`),
		pod("app", "elsewhere", owned("ReplicaSet", "rs", "")+`,"spec":{"nodeName":"node-1"},"status":{"phase":"Running"}`),
	}, ",")}}
	p := newFake(t, f, Config{})
	got, err := p.PodsOn(context.Background(), "node-2")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"app/bare", "app/web"}; !slices.Equal(got, want) || len(f.writes) != 0 {
		t.Errorf("PodsOn = %v (writes %v), want %v", got, f.writes, want)
	}
}
