package openbao

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// newTestKubeClient builds a real *kubernetes.Client (through its
// actual public NewClient constructor, no test-only backdoor) pointed
// at an httptest.NewTLSServer, trusting exactly that server's own
// auto-generated certificate as the CA -- real TLS validation against
// the real test server, not bypassed. Mirrors providers/storage/
// localpath/provider_test.go's own newTestClient helper exactly.
func newTestKubeClient(t *testing.T, handler http.HandlerFunc) *kubernetes.Client {
	t.Helper()
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)

	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	client, err := kubernetes.NewClient(kubernetes.Config{Host: srv.URL, CAData: caPEM})
	if err != nil {
		t.Fatalf("NewClient() = %v", err)
	}
	return client
}

const (
	statefulSetPath = "/apis/apps/v1/namespaces/serendip-system/statefulsets/openbao"
	tlsSecretPath   = "/api/v1/namespaces/serendip-system/secrets/openbao-tls"
)

// issuedTLSSecret is openbao-tls as cert-manager leaves it once issued.
var issuedTLSSecret = kubernetes.Object{
	APIVersion: "v1", Kind: "Secret",
	Data: json.RawMessage(`{"tls.crt":"Y2VydA==","tls.key":"a2V5","ca.crt":"Y2E="}`),
}

// serveIssuedTLSSecret answers a GET of openbao-tls as issued, and reports
// whether r was that GET.
func serveIssuedTLSSecret(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet || r.URL.Path != tlsSecretPath {
		return false
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(issuedTLSSecret)
	return true
}

// appliedObject is one server-side apply request the fake API server got.
type appliedObject struct {
	path, fieldManager, force string
	body                      kubernetes.Object
	// raw is the body as sent, with fields Object doesn't model.
	raw []byte
}

// rolledOutStatefulSet is a StatefulSet whose one Pod runs its current
// template and is ready.
var rolledOutStatefulSet = kubernetes.Object{
	Metadata: kubernetes.ObjectMeta{Generation: 2},
	Status:   json.RawMessage(`{"observedGeneration":2,"readyReplicas":1,"updatedReplicas":1}`),
}

// serveNoNetworkPolicy answers the network policy's delete as a cluster
// without Cilium does (404: the API isn't served), and reports whether r
// was that delete.
func serveNoNetworkPolicy(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodDelete || r.URL.Path != networkPolicyPath {
		return false
	}
	w.WriteHeader(http.StatusNotFound)
	return true
}

// applyRecorder answers every apply by echoing the body, every GET of
// the StatefulSet as rolled out, openbao-tls as issued, and the network
// policy's delete as a cluster without Cilium.
func applyRecorder(t *testing.T, got *[]appliedObject) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if serveIssuedTLSSecret(w, r) || serveNoNetworkPolicy(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == statefulSetPath:
			json.NewEncoder(w).Encode(rolledOutStatefulSet)
		case r.Method == http.MethodPatch && r.Header.Get("Content-Type") == "application/apply-patch+yaml":
			raw, _ := io.ReadAll(r.Body)
			var body kubernetes.Object
			json.Unmarshal(raw, &body)
			*got = append(*got, appliedObject{path: r.URL.Path, fieldManager: r.URL.Query().Get("fieldManager"), force: r.URL.Query().Get("force"), body: body, raw: raw})
			w.Write(raw)
		default:
			t.Errorf("unexpected request %s %s (want only applies and the readiness GETs)", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
		}
	}
}

func TestDeployer_Ensure_AppliesAllInDependencyOrder(t *testing.T) {
	var got []appliedObject
	if err := NewDeployer(newTestKubeClient(t, applyRecorder(t, &got))).Ensure(context.Background()); err != nil {
		t.Fatalf("Ensure() = %v", err)
	}

	want := []struct{ path, kind string }{
		{"/api/v1/namespaces/serendip-system", "Namespace"},
		{"/apis/cert-manager.io/v1/namespaces/serendip-system/issuers/serendip-selfsigned", "Issuer"},
		{"/apis/cert-manager.io/v1/namespaces/serendip-system/certificates/serendip-internal-ca", "Certificate"},
		{"/apis/cert-manager.io/v1/namespaces/serendip-system/issuers/serendip-internal-ca", "Issuer"},
		{"/apis/cert-manager.io/v1/namespaces/serendip-system/certificates/openbao-tls", "Certificate"},
		{"/api/v1/namespaces/serendip-system/configmaps/openbao-config", "ConfigMap"},
		{"/api/v1/namespaces/serendip-system/persistentvolumeclaims/openbao-data", "PersistentVolumeClaim"},
		{"/api/v1/namespaces/serendip-system/services/openbao", "Service"},
		{"/api/v1/namespaces/serendip-system/serviceaccounts/openbao", "ServiceAccount"},
		{"/apis/rbac.authorization.k8s.io/v1/clusterrolebindings/serendip-openbao-tokenreview", "ClusterRoleBinding"},
		{statefulSetPath, "StatefulSet"},
	}
	if len(got) != len(want) {
		t.Fatalf("applied %d objects, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		a := got[i]
		if a.path != w.path || a.body.Kind != w.kind {
			t.Errorf("apply[%d] = %s (%s), want %s (%s) -- dependency order: namespace, issuers and certificates, ConfigMap/PVC, Service, ServiceAccount, its binding, StatefulSet", i, a.path, a.body.Kind, w.path, w.kind)
		}
		if a.fieldManager != "serendip" || a.force != "true" {
			t.Errorf("apply[%d] fieldManager=%q force=%q, want serendip/true", i, a.fieldManager, a.force)
		}
		if a.body.Metadata.ResourceVersion != "" {
			t.Errorf("apply[%d] carries resourceVersion %q", i, a.body.Metadata.ResourceVersion)
		}
	}

	// List-map entries must carry every key of their associative list.
	var svc struct {
		Ports []map[string]any `json:"ports"`
	}
	json.Unmarshal(got[7].body.Spec, &svc)
	if len(svc.Ports) != 1 || svc.Ports[0]["protocol"] != "TCP" {
		t.Errorf("Service ports = %v, want one TCP port with protocol set", svc.Ports)
	}
	sts := string(got[10].body.Spec)
	if !strings.Contains(sts, `"image":"`+Image+`"`) ||
		!strings.Contains(sts, `"containerPort":8200,"protocol":"TCP"`) {
		t.Errorf("StatefulSet spec missing image or protocol-keyed containerPort: %s", sts)
	}

	// OpenBao runs as its own ServiceAccount, which may review tokens and
	// nothing more (spec 036 plan decision 4).
	if !strings.Contains(sts, `"serviceAccountName":"openbao"`) {
		t.Errorf("StatefulSet spec doesn't run as the openbao ServiceAccount: %s", sts)
	}
	// TLS only (spec 036 plan decision 13): the issued Secret is mounted
	// read-only where the listener reads it, and in-pod commands speak
	// https to 127.0.0.1 with the CA.
	for _, part := range []string{
		`{"name":"tls","secret":{"secretName":"openbao-tls"}}`,
		`{"mountPath":"/openbao/tls","name":"tls","readOnly":true}`,
		`{"name":"BAO_ADDR","value":"https://127.0.0.1:8200"}`,
		`{"name":"BAO_CACERT","value":"/openbao/tls/ca.crt"}`,
	} {
		if !strings.Contains(sts, part) {
			t.Errorf("StatefulSet spec lacks %s: %s", part, sts)
		}
	}
	var crb struct {
		RoleRef  map[string]string   `json:"roleRef"`
		Subjects []map[string]string `json:"subjects"`
	}
	json.Unmarshal(got[9].raw, &crb)
	if crb.RoleRef["kind"] != "ClusterRole" || crb.RoleRef["name"] != "system:auth-delegator" || crb.RoleRef["apiGroup"] != "rbac.authorization.k8s.io" {
		t.Errorf("binding roleRef = %v, want ClusterRole system:auth-delegator", crb.RoleRef)
	}
	if len(crb.Subjects) != 1 || crb.Subjects[0]["kind"] != "ServiceAccount" || crb.Subjects[0]["name"] != "openbao" || crb.Subjects[0]["namespace"] != "serendip-system" {
		t.Errorf("binding subjects = %v, want only ServiceAccount serendip-system/openbao", crb.Subjects)
	}
	var cmData map[string]string
	json.Unmarshal(got[5].body.Data, &cmData)
	if cmData["server.hcl"] != serverConfigHCL {
		t.Errorf("ConfigMap data = %v", cmData)
	}
	for _, part := range []string{`tls_cert_file = "/openbao/tls/tls.crt"`, `tls_key_file  = "/openbao/tls/tls.key"`} {
		if !strings.Contains(serverConfigHCL, part) {
			t.Errorf("server.hcl lacks %s:\n%s", part, serverConfigHCL)
		}
	}
	if strings.Contains(serverConfigHCL, "tls_disable") {
		t.Errorf("server.hcl still turns TLS off:\n%s", serverConfigHCL)
	}
}

// Re-running Ensure sends the identical applies: the API server, not this
// code, decides there is nothing to change.
func TestDeployer_Ensure_RepeatIsIdenticalApply(t *testing.T) {
	var got []appliedObject
	d := NewDeployer(newTestKubeClient(t, applyRecorder(t, &got)))
	for range 2 {
		if err := d.Ensure(context.Background()); err != nil {
			t.Fatalf("Ensure() = %v", err)
		}
	}
	const perEnsure = 11
	if len(got) != 2*perEnsure {
		t.Fatalf("applies = %d, want %d", len(got), 2*perEnsure)
	}
	for i := range perEnsure {
		a, b := got[i], got[i+perEnsure]
		if a.path != b.path || string(a.raw) != string(b.raw) {
			t.Errorf("repeat apply %d differs: %+v vs %+v", i, a, b)
		}
	}
}

func TestDeployer_Ensure_WaitsAcrossMultipleNotYetReadyPolls(t *testing.T) {
	readyAfterPolls := 3
	polls := 0
	client := newTestKubeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if serveIssuedTLSSecret(w, r) {
			return
		}
		if r.Method == http.MethodGet {
			if r.URL.Path != statefulSetPath {
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(kubernetes.Object{})
				return
			}
			polls++
			w.Header().Set("Content-Type", "application/json")
			if polls < readyAfterPolls {
				json.NewEncoder(w).Encode(kubernetes.Object{Status: json.RawMessage(`{"readyReplicas":0}`)})
				return
			}
			json.NewEncoder(w).Encode(rolledOutStatefulSet)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(kubernetes.Object{})
	})

	d := NewDeployer(client)
	d.waitReadyPollInterval = time.Millisecond
	d.waitReadyTimeout = time.Second

	if err := d.Ensure(context.Background()); err != nil {
		t.Fatalf("Ensure() = %v", err)
	}
	if polls != readyAfterPolls {
		t.Errorf("polls = %d, want exactly %d (stop polling as soon as ready)", polls, readyAfterPolls)
	}
}

// While a changed template rolls, readyReplicas still counts the old Pod:
// Ensure waits until the controller has seen the new generation and the
// one Pod is the updated one.
func TestDeployer_Ensure_WaitsForTheRollout(t *testing.T) {
	steps := []kubernetes.Object{
		// The controller hasn't seen the new template yet.
		{Metadata: kubernetes.ObjectMeta{Generation: 2}, Status: json.RawMessage(`{"observedGeneration":1,"readyReplicas":1,"updatedReplicas":1}`)},
		// It has, and the old Pod still serves.
		{Metadata: kubernetes.ObjectMeta{Generation: 2}, Status: json.RawMessage(`{"observedGeneration":2,"readyReplicas":1,"updatedReplicas":0}`)},
		// The new Pod exists but isn't ready.
		{Metadata: kubernetes.ObjectMeta{Generation: 2}, Status: json.RawMessage(`{"observedGeneration":2,"readyReplicas":0,"updatedReplicas":1}`)},
		rolledOutStatefulSet,
	}
	polls := 0
	client := newTestKubeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if serveIssuedTLSSecret(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Path == statefulSetPath {
			json.NewEncoder(w).Encode(steps[min(polls, len(steps)-1)])
			polls++
			return
		}
		json.NewEncoder(w).Encode(kubernetes.Object{})
	})
	d := NewDeployer(client)
	d.waitReadyPollInterval = time.Millisecond
	d.waitReadyTimeout = time.Second
	if err := d.Ensure(context.Background()); err != nil {
		t.Fatalf("Ensure() = %v", err)
	}
	if polls != len(steps) {
		t.Errorf("polls = %d, want %d (done only once rolled out)", polls, len(steps))
	}
}

func TestDeployer_Ensure_TimesOutIfNeverReady(t *testing.T) {
	client := newTestKubeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if serveIssuedTLSSecret(w, r) {
			return
		}
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == statefulSetPath {
				json.NewEncoder(w).Encode(kubernetes.Object{Status: json.RawMessage(`{"readyReplicas":0}`)})
				return
			}
			json.NewEncoder(w).Encode(kubernetes.Object{})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(kubernetes.Object{})
	})

	d := NewDeployer(client)
	d.waitReadyPollInterval = time.Millisecond
	d.waitReadyTimeout = 20 * time.Millisecond

	err := d.Ensure(context.Background())
	if err == nil {
		t.Fatal("Ensure() = nil error, want a timeout error since the StatefulSet never reports ready")
	}
	if !strings.Contains(err.Error(), "wait for StatefulSet") {
		t.Errorf("error = %q, want it to name the wait-for-ready step", err.Error())
	}
}

func TestDeployer_Ensure_UnexpectedErrorNamesWhichObjectFailed(t *testing.T) {
	client := newTestKubeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/namespaces/serendip-system" && r.Method == http.MethodPatch:
			w.WriteHeader(http.StatusInternalServerError)
			w.Write([]byte("simulated server error"))
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	})

	err := NewDeployer(client).Ensure(context.Background())
	if err == nil {
		t.Fatal("Ensure() = nil error, want the simulated namespace apply failure to propagate")
	}
	if !strings.Contains(err.Error(), "namespace") || !strings.Contains(err.Error(), "serendip-system") {
		t.Errorf("error = %q, want it to name the namespace that failed", err.Error())
	}
}
