package longhorn

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// fakeCluster keeps objects by path, as an API server would. A list is
// every object right below the path.
type fakeCluster struct {
	objects map[string]kubernetes.Object
	raw     map[string]string
	calls   []string // writes, in order
	helm    []string
}

func (f *fakeCluster) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	body, _ := io.ReadAll(r.Body)
	switch r.Method {
	case http.MethodPatch:
		f.calls = append(f.calls, "PATCH "+path+" "+string(body))
		o, ok := f.objects[path]
		if strings.Contains(r.Header.Get("Content-Type"), "apply") {
			json.Unmarshal(body, &o)
			f.objects[path] = o
		} else if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		json.NewEncoder(w).Encode(o)
	case http.MethodDelete:
		f.calls = append(f.calls, "DELETE "+path)
		if _, ok := f.objects[path]; !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		delete(f.objects, path)
		io.WriteString(w, "{}")
	default:
		if raw, ok := f.raw[path]; ok {
			io.WriteString(w, raw)
			return
		}
		if o, ok := f.objects[path]; ok {
			json.NewEncoder(w).Encode(o)
			return
		}
		label, value, _ := strings.Cut(r.URL.Query().Get("labelSelector"), "=")
		items := []kubernetes.Object{}
		for _, p := range slices.Sorted(maps.Keys(f.objects)) {
			name, below := strings.CutPrefix(p, path+"/")
			if below && !strings.Contains(name, "/") && (label == "" || f.objects[p].Metadata.Labels[label] == value) {
				items = append(items, f.objects[p])
			}
		}
		last := path[strings.LastIndex(path, "/")+1:]
		if len(items) == 0 && !slices.Contains([]string{"nodes", "persistentvolumes", "replicas"}, last) || strings.Contains(path, "longhorn.io") && len(items) == 0 && last != "replicas" {
			w.WriteHeader(http.StatusNotFound) // no such resource type
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"items": items})
	}
}

func (f *fakeCluster) put(path, spec, status string, labels map[string]string) {
	f.objects[path] = kubernetes.Object{Metadata: kubernetes.ObjectMeta{Name: path[strings.LastIndex(path, "/")+1:], Labels: labels},
		Spec: json.RawMessage(spec), Status: json.RawMessage(status)}
}

func (f *fakeCluster) node(name, spec, ready, memoryKi string) {
	f.put("/api/v1/nodes/"+name, spec, `{"capacity":{"cpu":"4","memory":"`+memoryKi+`Ki"},"conditions":[{"type":"Ready","status":"`+ready+`"}]}`, nil)
	f.raw["/api/v1/nodes/"+name+"/proxy/stats/summary"] = `{"node":{"fs":{"capacityBytes":100000,"availableBytes":90000}}}`
}

func newFake(t *testing.T) (*fakeCluster, *kubernetes.Client) {
	t.Helper()
	f := &fakeCluster{objects: map[string]kubernetes.Object{}, raw: map[string]string{}}
	srv := httptest.NewTLSServer(f)
	t.Cleanup(srv.Close)
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	c, err := kubernetes.NewClient(kubernetes.Config{Host: srv.URL, CAData: ca, BearerToken: "t"})
	if err != nil {
		t.Fatal(err)
	}
	return f, c
}

func (f *fakeCluster) installer(c *kubernetes.Client) *Installer {
	return newInstaller(func(_ context.Context, args ...string) ([]byte, error) {
		f.helm = append(f.helm, strings.Join(args, " "))
		return nil, nil
	}, c, func(context.Context) (map[string]int, error) { return map[string]int{"n1": 100, "n2": 1000}, nil })
}

const claimAt = "/api/v1/namespaces/dp-shop/persistentvolumeclaims/vol-v1-0"

var claim = reconcile.Claim{VolumeID: "v1", Name: "vol-v1-0", Place: "dp-shop", SizeBytes: 1 << 30, Storage: resource.StorageReplicated}

func TestEnsureClaim_MakesItOnce(t *testing.T) {
	f, c := newFake(t)
	p := NewClaims(c)
	if st, err := p.EnsureClaim(t.Context(), claim, false); err != nil || st.Exists || len(f.calls) != 0 {
		t.Fatalf("missing, create false = %+v, %v, %v", st, err, f.calls)
	}
	for range 2 {
		st, err := p.EnsureClaim(t.Context(), claim, true)
		if err != nil || !st.Exists || st.Bound || st.Reason != reconcile.ReasonPending || !st.SizeEnforced || st.Expandable {
			t.Fatalf("made = %+v, %v", st, err)
		}
	}
	if len(f.calls) != 1 || !strings.Contains(string(f.objects[claimAt].Spec), `"storageClassName":"longhorn"`) {
		t.Fatalf("calls %v, spec %s", f.calls, f.objects[claimAt].Spec)
	}
	other := claim
	other.VolumeID = "v2"
	if _, err := p.EnsureClaim(t.Context(), other, true); err == nil {
		t.Error("another Volume's claim was taken")
	}
}

// The copies reported are the complete ones on different nodes: never the
// number asked for (constitution 6).
func TestEnsureClaim_CountsCompleteCopies(t *testing.T) {
	const ok, failed, building = `"healthyAt":"t"`, `"healthyAt":"t","failedAt":"t"`, `"healthyAt":""`
	for name, tc := range map[string]struct {
		copies     map[string]string
		robustness string
		bound      bool
		reason     string
		n          int
	}{
		"two":         {map[string]string{"n1": ok, "n2": ok}, "healthy", true, "", 2},
		"rebuilding":  {map[string]string{"n1": ok, "n3": building, "n2": failed}, "degraded", true, "", 1},
		"never used":  {map[string]string{"n1": building, "n2": building}, "unknown", false, reconcile.ReasonWaitingForFirstUse, 0},
		"a lost node": {map[string]string{"n1": ok, "lost": ok}, "degraded", true, "", 1},
		"none usable": {map[string]string{"n1": failed, "n2": failed}, "faulted", false, "NoUsableCopy", 0},
		"none left":   {map[string]string{}, "faulted", false, reconcile.ReasonDataMissing, 0},
		"only empty":  {map[string]string{"n1": building}, "faulted", false, reconcile.ReasonDataMissing, 0},
	} {
		f, c := newFake(t)
		for _, n := range []string{"n1", "n2", "n3"} {
			f.node(n, `{"unschedulable":true}`, "True", "1") // cordoned ones keep their copies
		}
		f.node("lost", `{}`, "Unknown", "1")
		f.put(claimAt, `{"volumeName":"pvc-1"}`, `{"phase":"Bound"}`, map[string]string{claimLabel: "v1"})
		f.put(apiPath+"/volumes/pvc-1", `{"numberOfReplicas":2}`, `{"robustness":"`+tc.robustness+`"}`, nil)
		for n, r := range tc.copies {
			f.put(apiPath+"/replicas/r-"+n, `{"nodeID":"`+n+`",`+r+`}`, `{}`, map[string]string{volumeLabel: "pvc-1"})
		}
		st, err := NewClaims(c).EnsureClaim(t.Context(), claim, false)
		if err != nil || st.Bound != tc.bound || st.Reason != tc.reason || st.Copies != tc.n || st.Wanted != 2 || len(st.Nodes) != tc.n {
			t.Errorf("%s = %+v, %v", name, st, err)
		}
	}
}

func TestFits_NeedsThreeUsableNodes(t *testing.T) {
	f, c := newFake(t)
	i := f.installer(c)
	f.node("n1", `{}`, "True", "16000000")
	f.node("n2", `{}`, "True", "16000000")
	for _, spec := range []string{`{"unschedulable":true}`, `{"taints":[{"effect":"NoSchedule"}]}`} {
		f.node("n3", spec, "True", "16000000")
		if err := i.Fits(t.Context()); err == nil || !strings.Contains(err.Error(), "this cluster has 2") {
			t.Errorf("%s: Fits = %v", spec, err)
		}
	}
	f.node("n3", `{}`, "Unknown", "16000000")
	if i.Fits(t.Context()) == nil {
		t.Error("a node that isn't ready counted")
	}
	f.node("n3", `{"taints":[{"effect":"PreferNoSchedule"}]}`, "True", "16000000")
	if err := i.Fits(t.Context()); err != nil {
		t.Errorf("three nodes: %v", err)
	}
}

func TestAfterReplication(t *testing.T) {
	for _, tc := range []struct {
		sizes          []int64
		total, largest int64
	}{
		{nil, 0, 0},
		{[]int64{100}, 0, 0},
		{[]int64{100, 100, 100}, 150, 100},
		{[]int64{1000, 10, 20}, 30, 20}, // the big disk has nowhere for its second copies
	} {
		if total, largest := afterReplication(tc.sizes); total != tc.total || largest != tc.largest {
			t.Errorf("afterReplication(%v) = %d, %d, want %d, %d", tc.sizes, total, largest, tc.total, tc.largest)
		}
	}
}

func TestSpace(t *testing.T) {
	f, c := newFake(t)
	i := f.installer(c)
	now := time.Unix(1000, 0)
	i.now = func() time.Time { return now }
	for _, n := range []string{"n1", "n2", "n3"} {
		f.node(n, `{}`, "True", "8000000")
	}
	s, err := i.Space(t.Context())
	// Each offers 70 of its 100 kB, and 65 now: 90 free less the 25 kept.
	if err != nil || !s.Estimate || s.Copies != 2 || s.UsableBytes != 105000 || s.FreeBytes != 97500 || s.LargestVolumeBytes != 65000 {
		t.Fatalf("estimate = %+v, %v", s, err)
	}
	all := strings.Join(s.Warnings, "\n")
	for _, want := range []string{"n1 has 7.6 GiB of memory", "a 100 Mb/s network link", "n3 has 7.6 GiB of memory (more than 8 GB is recommended), a network link whose speed isn't known", "share the node's system disk"} {
		if !strings.Contains(all, want) {
			t.Errorf("warnings lack %q:\n%s", want, all)
		}
	}
	// Installed: its own records, and one read serves for 30 s.
	for _, n := range []string{"n1", "n2", "n3", "gone"} {
		f.put(apiPath+"/nodes/"+n, `{"allowScheduling":true,"disks":{"d":{"allowScheduling":true,"storageReserved":30000}}}`,
			`{"diskStatus":{"d":{"storageMaximum":100000,"storageAvailable":90000,"storageScheduled":50000}}}`, nil)
	}
	if s, _ = i.Space(t.Context()); !s.Estimate {
		t.Error("read again within 30 s")
	}
	now = now.Add(time.Minute)
	if s, err = i.Space(t.Context()); err != nil || s.Estimate || s.UsableBytes != 105000 || s.FreeBytes != 30000 || s.LargestVolumeBytes != 20000 {
		t.Errorf("installed = %+v, %v", s, err)
	}
}

var ours = map[string]string{managedLabel: managedBy}

func (f *fakeCluster) running(available string) {
	for _, ds := range daemonSets {
		f.put(daemonSetsPath+ds.name, `{}`, `{"desiredNumberScheduled":3,"numberAvailable":`+available+`}`, nil)
	}
	f.put(classPath+className, ``, ``, nil)
}

func TestInstall(t *testing.T) {
	f, c := newFake(t)
	i := f.installer(c)
	st, err := i.Install(t.Context(), resource.ProviderInstance{})
	if err != nil || st.Ready || st.Applied != fingerprint() || len(f.helm) != 1 || !strings.Contains(st.Message, "iscsid") {
		t.Fatalf("first = %+v, %v, helm %v", st, err, f.helm)
	}
	for _, want := range []string{"upgrade --install longhorn longhorn", "--version 1.13.1", "persistence.defaultClass=false", `nodeDownPodDeletionPolicy="delete-both`} {
		if !strings.Contains(f.helm[0], want) {
			t.Errorf("helm lacks %q: %s", want, f.helm[0])
		}
	}
	// Up, it's only looked at.
	f.running("3")
	for _, n := range []string{"n1", "n2", "n3"} {
		f.node(n, `{}`, "True", "1")
	}
	inst := resource.ProviderInstance{Status: resource.ProviderInstanceStatus{Applied: fingerprint()}}
	if st, err = i.Install(t.Context(), inst); err != nil || !st.Ready || len(f.helm) != 1 {
		t.Errorf("again = %+v, %v, helm %d", st, err, len(f.helm))
	}
	f.running("2")
	if st, _ = i.Install(t.Context(), inst); !st.Ready || !strings.Contains(st.Message, "2 of 3") {
		t.Errorf("one node down = %+v", st)
	}
	f.node("n3", `{}`, "False", "1")
	if st, _ = i.Install(t.Context(), inst); !st.Ready || !strings.Contains(st.Message, "Only 2 nodes take workloads") {
		t.Errorf("too few nodes now = %+v", st)
	}
	f.running("1")
	if st, _ = i.Install(t.Context(), inst); st.Ready {
		t.Errorf("one node can't hold two copies: %+v", st)
	}
}

// A removal that fails part way leaves the package's own safeguard off; the
// next pass turns it on again, though nothing has to be installed.
func TestInstall_TurnsTheSafeguardBackOn(t *testing.T) {
	f, c := newFake(t)
	i := newInstaller(func(context.Context, ...string) ([]byte, error) { return nil, errors.New("timed out") }, c, nil)
	f.put(namespacePath, ``, ``, ours)
	f.running("3")
	f.raw[flagPath], f.objects[flagPath] = `{"value":"false"}`, kubernetes.Object{}
	if err := i.Uninstall(t.Context(), "x"); err == nil || !slices.Equal(f.calls, []string{"PATCH " + flagPath + ` {"value":"true"}`}) {
		t.Fatalf("Uninstall = %v, calls %v", err, f.calls)
	}
	f.raw[flagPath], f.calls = `{"value":"true"}`, nil
	inst := resource.ProviderInstance{Status: resource.ProviderInstanceStatus{Applied: fingerprint()}}
	if _, err := i.Install(t.Context(), inst); err != nil || !slices.Equal(f.calls, []string{"PATCH " + flagPath + ` {"value":"false"}`}) {
		t.Errorf("Install = %v, calls %v", err, f.calls)
	}
}

// Someone else's install is neither taken over nor removed.
func TestLeavesAnotherInstallAlone(t *testing.T) {
	f, c := newFake(t)
	f.put(namespacePath, ``, ``, nil)
	i := f.installer(c)
	if st, err := i.Install(t.Context(), resource.ProviderInstance{}); err != nil || st.Ready || !strings.Contains(st.Message, "won't take it over") {
		t.Errorf("Install = %+v, %v", st, err)
	}
	if err := i.Uninstall(t.Context(), "x"); err != nil {
		t.Errorf("Uninstall = %v", err)
	}
	if len(f.helm)+len(f.calls) != 0 {
		t.Errorf("changed it: %v %v", f.helm, f.calls)
	}
}

func TestUninstall(t *testing.T) {
	f, c := newFake(t)
	i := f.installer(c)
	f.put(namespacePath, ``, ``, ours)
	f.put(apiPath+"/settings/deleting-confirmation-flag", ``, ``, nil)
	f.put("/api/v1/persistentvolumes/pvc-1", `{"csi":{"driver":"driver.longhorn.io"},"claimRef":{"namespace":"shop","name":"data"}}`, `{}`, nil)
	f.put("/api/v1/persistentvolumes/pvc-2", `{"hostPath":{"path":"/x"}}`, `{}`, nil)
	if err := i.Uninstall(t.Context(), "x"); err == nil || !strings.Contains(err.Error(), "1 volumes are still on it (shop/data)") || len(f.calls)+len(f.helm) != 0 {
		t.Fatalf("in use = %v, calls %v", err, f.calls)
	}
	delete(f.objects, "/api/v1/persistentvolumes/pvc-1")
	// n3 left the cluster: its record has to be turned off, then deleted.
	f.node("n1", `{}`, "True", "1")
	f.put(apiPath+"/nodes/n1", `{}`, `{}`, nil)
	f.put(apiPath+"/nodes/n3", `{"allowScheduling":true}`, `{}`, nil)
	if err := i.Uninstall(t.Context(), "x"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"PATCH " + apiPath + `/nodes/n3 {"spec":{"allowScheduling":false}}`, "DELETE " + apiPath + "/nodes/n3",
		"PATCH " + flagPath + ` {"value":"true"}`, "DELETE " + classPath + "longhorn-static", "DELETE " + namespacePath,
	}
	if !slices.Equal(f.calls, want) {
		t.Errorf("calls =\n%s\nwant\n%s", strings.Join(f.calls, "\n"), strings.Join(want, "\n"))
	}
	if len(f.helm) != 1 || !strings.HasPrefix(f.helm[0], "uninstall longhorn") {
		t.Errorf("helm = %v", f.helm)
	}
	if err := i.Uninstall(t.Context(), "x"); err != nil || len(f.helm) != 1 {
		t.Errorf("again = %v, helm %v", err, f.helm)
	}
}

func TestRequirements(t *testing.T) {
	if err := Requirements.Validate(); err != nil {
		t.Error(err)
	}
}
