package openbao

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

func TestParseFileSettings(t *testing.T) {
	for _, tc := range []struct {
		raw    string
		rotate bool
		every  time.Duration
		says   string // "" means valid
		doc    string
	}{
		{raw: "", rotate: true, every: 2 * time.Minute, doc: `{"rotation":{"enabled":true,"pollInterval":"2m"}}`},
		{raw: "null", rotate: true, every: 2 * time.Minute},
		{raw: `{}`, rotate: true, every: 2 * time.Minute},
		{raw: `{"rotation":{"enabled":false}}`, rotate: false, every: 2 * time.Minute, doc: `{"rotation":{"enabled":false,"pollInterval":"2m"}}`},
		{raw: `{"rotation":{"pollInterval":"90s"}}`, rotate: true, every: 90 * time.Second, doc: `{"rotation":{"enabled":true,"pollInterval":"90s"}}`},
		{raw: `{"rotation":{"pollInterval":"60m"}}`, rotate: true, every: time.Hour, doc: `{"rotation":{"enabled":true,"pollInterval":"1h"}}`},
		{raw: `{"rotation":{"pollInterval":"1m"}}`, rotate: true, every: time.Minute},
		{raw: `{"rotation":{"pollInterval":"30s"}}`, says: "30s is outside 1m to 1h"},
		{raw: `{"rotation":{"pollInterval":"61m"}}`, says: "outside 1m to 1h"},
		{raw: `{"rotation":{"pollInterval":"90.5s"}}`, says: "whole seconds only"},
		{raw: `{"rotation":{"pollInterval":"soon"}}`, says: `"soon" isn't a duration`},
		{raw: `{"rotation":{"enabled":"yes"}}`, says: "settings are {"},
		{raw: `{"refresh":true}`, says: `unknown field "refresh"`},
		{raw: `{} {}`, says: "one JSON object only"},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			s, err := parseFileSettings(json.RawMessage(tc.raw))
			if tc.says != "" {
				if err == nil || !strings.Contains(err.Error(), tc.says) {
					t.Fatalf("parseFileSettings(%s) = %v, want %q", tc.raw, err, tc.says)
				}
				return
			}
			if err != nil || s.rotate != tc.rotate || s.every != tc.every {
				t.Fatalf("parseFileSettings(%s) = %+v, %v", tc.raw, s, err)
			}
			if tc.doc != "" && string(s.document()) != tc.doc {
				t.Errorf("document = %s, want %s", s.document(), tc.doc)
			}
			// What Settings answers is taken back as the same settings.
			again, err := parseFileSettings(s.document())
			if err != nil || again != s {
				t.Errorf("round trip = %+v, %v", again, err)
			}
		})
	}
}

func TestFileSettingsRefresh(t *testing.T) {
	for s, want := range map[fileSettings]string{
		// The interval plus one kubelet republish (about 90 s).
		{rotate: true, every: 2 * time.Minute}:  "files refresh within about 3m30s of a change",
		{rotate: true, every: time.Minute}:      "files refresh within about 2m30s of a change",
		{rotate: true, every: 90 * time.Second}: "files refresh within about 3m of a change",
		{rotate: true, every: time.Hour}:        "files refresh within about 1h1m30s of a change",
		{rotate: false, every: 2 * time.Minute}: "file refresh is off: a file keeps its value until its pod restarts",
	} {
		if got := s.refresh(); got != want {
			t.Errorf("%+v.refresh() = %q, want %q", s, got, want)
		}
	}
}

// The values T001 found the package needs (plan decision 6), and a
// fingerprint that follows the settings only.
func TestFilesReleases(t *testing.T) {
	def := fileSettings{rotate: true, every: 2 * time.Minute}
	rs := filesReleases(def)
	if len(rs) != 2 || rs[0].name != filesDriverRelease || rs[1].name != filesProviderRelease {
		t.Fatalf("releases = %+v", rs)
	}
	driver, prov := strings.Join(rs[0].args(), " "), strings.Join(rs[1].args(), " ")
	for _, want := range []string{
		"upgrade --install secrets-store-csi-driver secrets-store-csi-driver --repo https://kubernetes-sigs.github.io/secrets-store-csi-driver/charts --repository-config ",
		"--version 1.6.2 --namespace serendip-secretfiles",
		"--set syncSecret.enabled=false", "--set enableSecretRotation=true", "--set-string rotationPollInterval=2m",
		"--set tokenRequests[0].audience=serendip-secrets", "--set linux.providersDir=/var/run/secrets-store-csi-providers",
	} {
		if !strings.Contains(driver, want) {
			t.Errorf("driver args lack %q:\n%s", want, driver)
		}
	}
	for _, want := range []string{
		"upgrade --install openbao-csi-provider openbao --repo https://openbao.github.io/openbao-helm --repository-config ",
		"--version 0.30.8 --namespace serendip-secretfiles",
		"--set fullnameOverride=openbao", "--set server.enabled=false", "--set server.serviceAccount.create=false",
		"--set server.authDelegator.enabled=false", "--set injector.enabled=false", "--set csi.enabled=true", "--set csi.agent.enabled=false",
		"--set csi.daemonSet.providersDir=/var/run/secrets-store-csi-providers",
		"--set csi.volumes[0].configMap.name=serendip-secrets-ca", "--set csi.volumeMounts[0].mountPath=/serendip/ca",
	} {
		if !strings.Contains(prov, want) {
			t.Errorf("provider args lack %q:\n%s", want, prov)
		}
	}
	if strings.Contains(driver+prov, "--wait") {
		t.Error("an install waits for the DaemonSets: a node that's down would hold it for ever")
	}

	fp := filesFingerprint(def)
	if !strings.HasPrefix(fp, "secretfiles-") || filesFingerprint(def) != fp {
		t.Errorf("fingerprint = %q, not stable", fp)
	}
	for _, other := range []fileSettings{{rotate: false, every: 2 * time.Minute}, {rotate: true, every: 5 * time.Minute}} {
		if filesFingerprint(other) == fp {
			t.Errorf("settings %+v have the defaults' fingerprint", other)
		}
	}
}

// fakeFilesAPI is the API server the installer talks to: objects by
// path, and what was applied and deleted.
type fakeFilesAPI struct {
	t       *testing.T
	mu      sync.Mutex
	objects map[string]kubernetes.Object
	pods    []kubernetes.Object
	applied []appliedObject
	deleted []string
}

func newFakeFilesAPI(t *testing.T) (*fakeFilesAPI, *kubernetes.Client) {
	f := &fakeFilesAPI{t: t, objects: map[string]kubernetes.Object{tlsSecretPath: issuedTLSSecret}}
	return f, newTestKubeClient(t, f.serve)
}

func (f *fakeFilesAPI) set(path string, o kubernetes.Object) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objects[path] = o
}

func (f *fakeFilesAPI) remove(path string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.objects, path)
}

func (f *fakeFilesAPI) appliedPaths() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, a := range f.applied {
		out = append(out, a.path)
	}
	return out
}

func (f *fakeFilesAPI) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/pods":
		json.NewEncoder(w).Encode(map[string]any{"items": f.pods})
	case r.Method == http.MethodGet && r.URL.Path == filesClusterBindings:
		k, v, _ := strings.Cut(r.URL.Query().Get("labelSelector"), "=")
		var items []kubernetes.Object
		for path, o := range f.objects {
			if strings.HasPrefix(path, filesClusterBindings+"/") && o.Metadata.Labels[k] == v {
				items = append(items, o)
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"items": items})
	case r.Method == http.MethodGet:
		o, ok := f.objects[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"kind":"Status","reason":"NotFound"}`)
			return
		}
		json.NewEncoder(w).Encode(o)
	case r.Method == http.MethodPatch && r.Header.Get("Content-Type") == "application/apply-patch+yaml":
		raw, _ := io.ReadAll(r.Body)
		var body kubernetes.Object
		json.Unmarshal(raw, &body)
		f.applied = append(f.applied, appliedObject{path: r.URL.Path, fieldManager: r.URL.Query().Get("fieldManager"), body: body, raw: raw})
		f.objects[r.URL.Path] = body
		w.Write(raw)
	case r.Method == http.MethodDelete:
		f.deleted = append(f.deleted, r.URL.Path)
		delete(f.objects, r.URL.Path)
		io.WriteString(w, `{}`)
	default:
		f.t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}
}

// rolledOutDaemonSet runs its latest spec on available of desired nodes.
func rolledOutDaemonSet(available, desired int) kubernetes.Object {
	st, _ := json.Marshal(map[string]int{"observedGeneration": 3, "desiredNumberScheduled": desired, "numberAvailable": available})
	return kubernetes.Object{Metadata: kubernetes.ObjectMeta{Generation: 3}, Status: st}
}

// fakeHelm records each run, and makes an install's DaemonSets appear.
type fakeHelm struct {
	mu      sync.Mutex
	runs    [][]string
	api     *fakeFilesAPI
	respond func(args []string) ([]byte, error)
}

func (h *fakeHelm) run(_ context.Context, args ...string) ([]byte, error) {
	h.mu.Lock()
	h.runs = append(h.runs, args)
	respond := h.respond
	h.mu.Unlock()
	if respond != nil {
		if out, err := respond(args); out != nil || err != nil {
			return out, err
		}
	}
	if args[0] == "upgrade" {
		name := map[string]string{filesDriverRelease: filesDriverRelease, filesProviderRelease: "openbao-csi-provider"}[args[2]]
		h.api.set(filesDaemonSetPath+name, rolledOutDaemonSet(1, 1))
		if args[2] == filesProviderRelease {
			h.api.set(tokenGrantPath, tokenGrant(tokenGrantName))
		}
	}
	return nil, nil
}

// The provider chart's ClusterRoleBinding, as it names and labels it.
const tokenGrantName = "serendip-secretfiles-openbao-csi-provider-clusterrolebinding"

var tokenGrantPath = filesClusterBindings + "/" + tokenGrantName

func tokenGrant(name string) kubernetes.Object {
	return kubernetes.Object{Metadata: kubernetes.ObjectMeta{Name: name, Labels: map[string]string{"app.kubernetes.io/instance": filesProviderRelease}}}
}

func (h *fakeHelm) commands() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for _, r := range h.runs {
		out = append(out, strings.Join(r[:min(3, len(r))], " "))
	}
	return out
}

func newFilesWorld(t *testing.T) (*FilesInstaller, *fakeFilesAPI, *fakeHelm) {
	api, client := newFakeFilesAPI(t)
	h := &fakeHelm{api: api}
	return newFilesInstaller(h.run, client), api, h
}

func filesInstance(settings string, applied string) resource.ProviderInstance {
	inst := resource.ProviderInstance{Metadata: resource.Metadata{ID: "pi-1"}, Spec: resource.ProviderInstanceSpec{CapabilityID: "secretfiles", ProviderID: "secretfiles"}}
	if settings != "" {
		inst.Spec.Settings = json.RawMessage(settings)
	}
	inst.Status.Applied = applied
	return inst
}

const caConfigMapPath = "/api/v1/namespaces/serendip-secretfiles/configmaps/serendip-secrets-ca"

func TestFilesInstaller_Install(t *testing.T) {
	ctx := context.Background()
	inst, api, h := newFilesWorld(t)

	// OpenBao's certificate not issued yet: the platform isn't ready.
	api.remove(tlsSecretPath)
	if _, err := inst.Install(ctx, filesInstance("", "")); !errors.Is(err, reconcile.ErrProviderNotReady) {
		t.Fatalf("before OpenBao's certificate: %v", err)
	}
	if len(h.runs) != 0 || len(api.applied) != 0 {
		t.Fatalf("applied before the CA: helm %v, apply %v", h.commands(), api.appliedPaths())
	}
	api.set(tlsSecretPath, issuedTLSSecret)

	// First install: the namespace and CA, then the driver, then the
	// provider.
	st, err := inst.Install(ctx, filesInstance("", ""))
	if err != nil || !st.Ready || st.Applied != filesFingerprint(fileSettings{rotate: true, every: DefaultPollInterval}) {
		t.Fatalf("first install = %+v, %v", st, err)
	}
	if want := "pods can mount secret files; files refresh within about 3m30s of a change"; st.Message != want {
		t.Errorf("message = %q, want %q", st.Message, want)
	}
	if got := api.appliedPaths(); !slices.Equal(got, []string{filesNamespacePath, caConfigMapPath}) {
		t.Errorf("applied = %v", got)
	}
	var cm map[string]string
	json.Unmarshal(api.applied[1].body.Data, &cm)
	if cm["ca.crt"] != "ca" { // issuedTLSSecret's ca.crt
		t.Errorf("CA ConfigMap data = %v", cm)
	}
	if got := h.commands(); !slices.Equal(got, []string{"upgrade --install " + filesDriverRelease, "upgrade --install " + filesProviderRelease}) {
		t.Errorf("helm = %v", got)
	}
	// The chart's cluster-wide token grant goes after the install, and
	// no other ClusterRoleBinding.
	api.set(filesClusterBindings+"/someone-elses", kubernetes.Object{Metadata: kubernetes.ObjectMeta{Name: "someone-elses"}})
	if !slices.Equal(api.deleted, []string{tokenGrantPath}) {
		t.Errorf("deleted = %v, want the token grant", api.deleted)
	}

	// A resync with nothing changed applies no chart and deletes nothing.
	h.runs, api.deleted = nil, nil
	if st2, err := inst.Install(ctx, filesInstance("", st.Applied)); err != nil || !st2.Ready || st2.Applied != st.Applied || len(h.runs) != 0 {
		t.Fatalf("resync = %+v, %v, helm %v", st2, err, h.commands())
	}
	if len(api.deleted) != 0 {
		t.Errorf("resync deleted %v", api.deleted)
	}
	// A grant put back by hand, even under another name (a chart that
	// renamed it), goes on the next pass.
	renamed := filesClusterBindings + "/openbao-csi-provider-token-binding"
	api.set(renamed, tokenGrant("openbao-csi-provider-token-binding"))
	if _, err := inst.Install(ctx, filesInstance("", st.Applied)); err != nil || !slices.Equal(api.deleted, []string{renamed}) {
		t.Fatalf("a renamed grant: %v, deleted %v", err, api.deleted)
	}
	// A changed setting applies both charts again, with the new interval.
	st3, err := inst.Install(ctx, filesInstance(`{"rotation":{"pollInterval":"5m"}}`, st.Applied))
	if err != nil || !st3.Ready || st3.Applied == st.Applied || len(h.runs) != 2 || !slices.Contains(h.runs[0], "rotationPollInterval=5m") {
		t.Fatalf("settings change = %+v, %v, helm %v", st3, err, h.runs)
	}
	if !strings.Contains(st3.Message, "within about 6m30s") {
		t.Errorf("message = %q", st3.Message)
	}
	// A DaemonSet deleted by hand is installed again.
	h.runs = nil
	api.remove(filesDaemonSetPath + "openbao-csi-provider")
	if _, err := inst.Install(ctx, filesInstance(`{"rotation":{"pollInterval":"5m"}}`, st3.Applied)); err != nil || len(h.runs) != 2 {
		t.Fatalf("a missing DaemonSet: %v, helm %v", err, h.commands())
	}

	// Not ready while a DaemonSet starts; ready on some nodes says so.
	api.set(filesDaemonSetPath+"openbao-csi-provider", rolledOutDaemonSet(0, 2))
	if st, err := inst.Install(ctx, filesInstance(`{"rotation":{"pollInterval":"5m"}}`, st3.Applied)); err != nil || st.Ready || st.Message != "starting OpenBao's CSI provider" {
		t.Errorf("starting = %+v, %v", st, err)
	}
	api.set(filesDaemonSetPath+"openbao-csi-provider", rolledOutDaemonSet(1, 2))
	api.set(filesDaemonSetPath+filesDriverRelease, rolledOutDaemonSet(2, 2))
	if st, err := inst.Install(ctx, filesInstance(`{"rotation":{"pollInterval":"5m"}}`, st3.Applied)); err != nil || !st.Ready || !strings.HasPrefix(st.Message, "running on 1 of 2 nodes") {
		t.Errorf("one of two nodes = %+v, %v", st, err)
	}

	// A namespace still going from a removal: wait.
	api.set(filesNamespacePath, kubernetes.Object{Metadata: kubernetes.ObjectMeta{Name: FilesNamespace, DeletionTimestamp: "2026-12-13T10:00:00Z"}})
	if st, err := inst.Install(ctx, filesInstance("", "")); err != nil || st.Ready || !strings.Contains(st.Message, "still deleting") {
		t.Errorf("terminating = %+v, %v", st, err)
	}
	// Settings written past the API fail the install, not silently.
	api.remove(filesNamespacePath)
	if _, err := inst.Install(ctx, filesInstance(`{"rotation":{"pollInterval":"1s"}}`, "")); err == nil || !strings.Contains(err.Error(), "settings") {
		t.Errorf("bad settings: %v", err)
	}
}

// A provider apply that fails after binding the grant still removes it.
func TestFilesInstaller_FailedApplyDropsTheGrant(t *testing.T) {
	inst, api, h := newFilesWorld(t)
	h.respond = func(args []string) ([]byte, error) {
		if args[0] == "upgrade" && args[2] == filesProviderRelease {
			api.set(tokenGrantPath, tokenGrant(tokenGrantName))
			return []byte("Error: context deadline exceeded"), errors.New("exit status 1")
		}
		return nil, nil
	}
	if _, err := inst.Install(context.Background(), filesInstance("", "")); err == nil || !strings.Contains(err.Error(), "install OpenBao's CSI provider") {
		t.Fatalf("Install = %v", err)
	}
	if !slices.Equal(api.deleted, []string{tokenGrantPath}) {
		t.Errorf("deleted = %v, want the token grant", api.deleted)
	}
}

// A release left locked by a stopped install is recovered, then installed.
func TestFilesInstaller_RecoversALockedRelease(t *testing.T) {
	inst, _, h := newFilesWorld(t)
	locked := true
	h.respond = func(args []string) ([]byte, error) {
		switch {
		case args[0] == "upgrade" && args[2] == filesDriverRelease && locked:
			return []byte("Error: UPGRADE FAILED: another operation (install/upgrade/rollback) is in progress"), errors.New("exit status 1")
		case args[0] == "status":
			return []byte(`{"info":{"status":"pending-upgrade"}}`), nil
		case args[0] == "rollback":
			locked = false
		}
		return nil, nil
	}
	if st, err := inst.Install(context.Background(), filesInstance("", "")); err != nil || !st.Ready {
		t.Fatalf("Install = %+v, %v", st, err)
	}
	want := []string{"upgrade --install " + filesDriverRelease, "status " + filesDriverRelease + " --namespace", "rollback " + filesDriverRelease + " --namespace",
		"upgrade --install " + filesDriverRelease, "upgrade --install " + filesProviderRelease}
	if got := h.commands(); !slices.Equal(got, want) {
		t.Errorf("helm = %v\nwant %v", got, want)
	}
}

func csiPod(ns, name, phase string, driver string) kubernetes.Object {
	spec, _ := json.Marshal(map[string]any{"volumes": []any{
		map[string]any{"name": "tok", "projected": map[string]any{}},
		map[string]any{"name": "files", "csi": map[string]any{"driver": driver}},
	}})
	st, _ := json.Marshal(map[string]string{"phase": phase})
	return kubernetes.Object{Metadata: kubernetes.ObjectMeta{Namespace: ns, Name: name}, Spec: spec, Status: st}
}

// The removal waits for every pod that still mounts secret files (T001:
// one left behind sticks in Terminating), then removes both releases and
// the namespace.
func TestFilesInstaller_Uninstall(t *testing.T) {
	ctx := context.Background()
	inst, api, h := newFilesWorld(t)
	api.set(filesNamespacePath, kubernetes.Object{Metadata: kubernetes.ObjectMeta{Name: FilesNamespace}})
	api.pods = []kubernetes.Object{
		csiPod("dp-a", "web-1", "Running", FilesDriver),
		csiPod("dp-a", "job-1", "Succeeded", FilesDriver),
		csiPod("dp-b", "other", "Running", "ebs.csi.aws.com"),
	}
	for i := range 6 {
		api.pods = append(api.pods, csiPod("dp-c", "api-"+string(rune('a'+i)), "Pending", FilesDriver))
	}
	err := inst.Uninstall(ctx, "pi-1")
	if err == nil || !strings.Contains(err.Error(), "7 pods still mount secret files (dp-a/web-1, dp-c/api-a, dp-c/api-b, dp-c/api-c, dp-c/api-d and 2 more)") {
		t.Fatalf("with mounting pods: %v", err)
	}
	if len(h.runs) != 0 || len(api.deleted) != 0 {
		t.Fatalf("removed while pods mount: helm %v, deleted %v", h.commands(), api.deleted)
	}

	api.pods = api.pods[1:3]
	if err := inst.Uninstall(ctx, "pi-1"); err != nil {
		t.Fatal(err)
	}
	if got := h.commands(); !slices.Equal(got, []string{"uninstall " + filesProviderRelease + " --namespace", "uninstall " + filesDriverRelease + " --namespace"}) {
		t.Errorf("helm = %v", got)
	}
	if !slices.Contains(h.runs[0], "--ignore-not-found") {
		t.Errorf("uninstall args = %v", h.runs[0])
	}
	if !slices.Equal(api.deleted, []string{filesNamespacePath}) {
		t.Errorf("deleted = %v", api.deleted)
	}
	// Again, with everything gone: still fine.
	if err := inst.Uninstall(ctx, "pi-1"); err != nil {
		t.Fatal(err)
	}
}

// A changed CA reaches the package's ConfigMap while it's installed, and
// nothing is applied while it isn't.
func TestFilesInstaller_CAChanged(t *testing.T) {
	inst, api, _ := newFilesWorld(t)
	inst.CAChanged("new-ca")
	if len(api.applied) != 0 {
		t.Fatalf("applied without the package: %v", api.appliedPaths())
	}
	api.set(filesNamespacePath, kubernetes.Object{Metadata: kubernetes.ObjectMeta{Name: FilesNamespace}})
	inst.CAChanged("new-ca")
	if got := api.appliedPaths(); !slices.Equal(got, []string{caConfigMapPath}) {
		t.Fatalf("applied = %v", got)
	}
	var cm map[string]string
	json.Unmarshal(api.applied[0].body.Data, &cm)
	if cm["ca.crt"] != "new-ca" {
		t.Errorf("CA = %v", cm)
	}
}
