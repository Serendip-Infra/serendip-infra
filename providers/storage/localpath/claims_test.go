package localpath_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
	"github.com/serendip-infra/serendip-infra/providers/storage/localpath"
)

// fakeCluster keeps claims and volumes by path, as an API server would.
type fakeCluster struct {
	t       *testing.T
	classes string
	objects map[string]kubernetes.Object
	writes  []string
}

const (
	appNS     = "dp-shop"
	appClaim  = "/api/v1/namespaces/dp-shop/persistentvolumeclaims/vol-v1-0"
	kindClass = `{"items":[{"metadata":{"name":"a-nfs","annotations":{"storageclass.kubernetes.io/is-default-class":"true"}},"provisioner":"nfs"},
		{"metadata":{"name":"local-b"},"provisioner":"rancher.io/local-path"},{"metadata":{"name":"local-a"},"provisioner":"rancher.io/local-path"}]}`
)

func (f *fakeCluster) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch path := r.URL.Path; {
	case path == "/apis/storage.k8s.io/v1/storageclasses":
		w.Write([]byte(f.classes))
	case isApply(r):
		f.writes = append(f.writes, "apply "+path)
		o := recordApply(r).body
		o.Status = json.RawMessage(`{"phase":"Pending"}`)
		f.objects[path] = o
		json.NewEncoder(w).Encode(o)
	case r.Method == http.MethodDelete:
		f.writes = append(f.writes, "delete "+path)
		// A claim in use stays, marked.
		o := f.objects[path]
		o.Metadata.DeletionTimestamp = "2026-12-19T00:00:00Z"
		f.objects[path] = o
		json.NewEncoder(w).Encode(o)
	case path == "/api/v1/persistentvolumeclaims" || path == "/api/v1/persistentvolumes":
		label, value, _ := strings.Cut(r.URL.Query().Get("labelSelector"), "=")
		items := []kubernetes.Object{}
		for p, o := range f.objects {
			if strings.Contains(p, path[len("/api/v1/"):]+"/") && (label == "" || o.Metadata.Labels[label] == value) {
				items = append(items, o)
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"items": items})
	default:
		o, ok := f.objects[path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		json.NewEncoder(w).Encode(o)
	}
}

func newFakeCluster(t *testing.T) (*fakeCluster, *localpath.Provider) {
	t.Helper()
	f := &fakeCluster{t: t, classes: kindClass, objects: map[string]kubernetes.Object{}}
	p, err := localpath.NewProvider(context.Background(), setupHandler(t, f.ServeHTTP))
	if err != nil {
		t.Fatal(err)
	}
	return f, p
}

// bind does what the scheduler and the provisioner do at first use.
func (f *fakeCluster) bind() {
	o := f.objects[appClaim]
	var spec map[string]any
	json.Unmarshal(o.Spec, &spec)
	spec["volumeName"] = "pvc-1"
	o.Spec, _ = json.Marshal(spec)
	o.Status = json.RawMessage(`{"phase":"Bound"}`)
	f.objects[appClaim] = o
	f.objects["/api/v1/persistentvolumes/pvc-1"] = kubernetes.Object{Metadata: kubernetes.ObjectMeta{Name: "pvc-1"}, Spec: json.RawMessage(
		`{"claimRef":{"name":"vol-v1-0"},"nodeAffinity":{"required":{"nodeSelectorTerms":[{"matchExpressions":[{"key":"kubernetes.io/hostname","operator":"In","values":["l480"]}]}]}}}`)}
}

var claimV1 = reconcile.Claim{VolumeID: "v1", Name: "vol-v1-0", Place: appNS, SizeBytes: 1 << 30}

func TestProvider_EnsureClaim(t *testing.T) {
	ctx := context.Background()
	f, p := newFakeCluster(t)

	if st, err := p.EnsureClaim(ctx, claimV1, false); err != nil || st.Exists || len(f.writes) != 0 {
		t.Fatalf("missing, create false = %+v, %v, writes %v; want nothing made", st, err, f.writes)
	}
	st, err := p.EnsureClaim(ctx, claimV1, true)
	if err != nil || !st.Exists || st.Bound || st.Reason != reconcile.ReasonWaitingForFirstUse || len(st.Nodes) != 0 {
		t.Fatalf("made = %+v, %v", st, err)
	}
	made := f.objects[appClaim]
	var spec struct {
		StorageClassName string
		AccessModes      []string
		Resources        struct{ Requests map[string]string }
	}
	if err := json.Unmarshal(made.Spec, &spec); err != nil {
		t.Fatal(err)
	}
	// Found by its provisioner: the default class here is another's.
	if spec.StorageClassName != "local-a" || spec.Resources.Requests["storage"] != "1073741824" || !slices.Equal(spec.AccessModes, []string{"ReadWriteOnce"}) ||
		made.Metadata.Labels["serendip.dev/volume-id"] != "v1" {
		t.Errorf("claim = %+v %s", made.Metadata, made.Spec)
	}

	f.bind()
	for range 2 {
		st, err = p.EnsureClaim(ctx, claimV1, true)
		if err != nil || !st.Bound || !slices.Equal(st.Nodes, []string{"l480"}) || st.Copies != 1 || st.SizeEnforced || st.Expandable {
			t.Fatalf("bound = %+v, %v", st, err)
		}
	}
	if len(f.writes) != 1 {
		t.Errorf("writes = %v, want the one that made it", f.writes)
	}
}

func TestProvider_EnsureClaim_States(t *testing.T) {
	ctx := context.Background()
	f, p := newFakeCluster(t)
	if _, err := p.EnsureClaim(ctx, claimV1, true); err != nil {
		t.Fatal(err)
	}
	f.bind()
	o := f.objects[appClaim]
	o.Status = json.RawMessage(`{"phase":"Lost"}`)
	f.objects[appClaim] = o
	delete(f.objects, "/api/v1/persistentvolumes/pvc-1")
	if st, err := p.EnsureClaim(ctx, claimV1, true); err != nil || st.Bound || st.Reason != "Lost" {
		t.Errorf("lost = %+v, %v", st, err)
	}
	o.Metadata.DeletionTimestamp = "2026-12-19T00:00:00Z"
	f.objects[appClaim] = o
	if st, err := p.EnsureClaim(ctx, claimV1, true); err != nil || st.Bound || st.Reason != "Terminating" {
		t.Errorf("being deleted = %+v, %v", st, err)
	}
	// Someone else's claim of that name isn't taken over.
	o.Metadata.Labels = nil
	f.objects[appClaim] = o
	if _, err := p.EnsureClaim(ctx, claimV1, true); err == nil || !strings.Contains(err.Error(), "isn't this Volume's") {
		t.Errorf("another's claim = %v", err)
	}
	// No local-path class.
	f.classes, f.objects = `{"items":[]}`, map[string]kubernetes.Object{}
	if _, err := p.EnsureClaim(ctx, claimV1, true); err == nil || !strings.Contains(err.Error(), "no storage class") {
		t.Errorf("no class = %v", err)
	}
}

func TestProvider_DeleteClaims(t *testing.T) {
	ctx := context.Background()
	f, p := newFakeCluster(t)
	if _, err := p.EnsureClaim(ctx, claimV1, true); err != nil {
		t.Fatal(err)
	}
	f.bind()
	other := f.objects[appClaim]
	other.Metadata.Labels = map[string]string{"serendip.dev/volume-id": "v2"}
	const otherPath = "/api/v1/namespaces/dp-shop/persistentvolumeclaims/vol-v2-0"
	f.objects[otherPath], f.writes = other, nil

	step := func(name string, want bool, writes int) {
		t.Helper()
		gone, err := p.DeleteClaims(ctx, "v1")
		if err != nil || gone != want || len(f.writes) != writes {
			t.Fatalf("%s: gone %v, %v, writes %v; want gone %v after %d", name, gone, err, f.writes, want, writes)
		}
	}
	step("in use", false, 1)
	step("still in use: asked once", false, 1)
	delete(f.objects, appClaim)
	step("the claim went, its data hasn't", false, 1)
	const pvPath = "/api/v1/persistentvolumes/pvc-1"
	pv := f.objects[pvPath]
	kept := pv
	kept.Spec = json.RawMessage(`{"claimRef":{"name":"vol-v1-0"},"persistentVolumeReclaimPolicy":"Retain"}`)
	f.objects[pvPath] = kept
	if gone, err := p.DeleteClaims(ctx, "v1"); gone || err == nil || !strings.Contains(err.Error(), "pvc-1") {
		t.Errorf("a retained volume: gone %v, %v; want it named", gone, err)
	}
	pv.Spec = json.RawMessage(`{"claimRef":{"name":"vol-v1-x-0"}}`)
	f.objects[pvPath] = pv
	step("only another Volume's is left", true, 1)
	delete(f.objects, "/api/v1/persistentvolumes/pvc-1")
	step("all gone", true, 1)
	if _, ok := f.objects[otherPath]; !ok || f.objects[otherPath].Metadata.DeletionTimestamp != "" {
		t.Error("another Volume's claim was deleted")
	}
}
