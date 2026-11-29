package openbao

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// Lines as the L480's API server (K3s v1.36.4) answered, 2026-11-29.
const l480Metrics = `# HELP apiserver_storage_transformation_operations_total [ALPHA] Total number of transformations.
# TYPE apiserver_storage_transformation_operations_total counter
apiserver_storage_transformation_operations_total{resource="secrets",status="OK",transformation_type="from_storage",transformer_prefix="aescbckey:"} 369
apiserver_storage_transformation_operations_total{resource="secrets",status="OK",transformation_type="from_storage",transformer_prefix="k8s:enc:aescbc:v1:"} 369
apiserver_storage_transformation_operations_total{resource="secrets",status="OK",transformation_type="to_storage",transformer_prefix="aescbckey:"} 77
apiserver_storage_transformation_operations_total{resource="secrets",status="OK",transformation_type="to_storage",transformer_prefix="k8s:enc:aescbc:v1:"} 77
apiserver_request_total{code="200",verb="GET"} 12
`

func writesLine(prefix string, n int) string {
	return fmt.Sprintf(`apiserver_storage_transformation_operations_total{resource="secrets",status="OK",transformation_type="to_storage",transformer_prefix=%q} %d`+"\n", prefix, n)
}

func TestParseSecretWrites(t *testing.T) {
	got, err := parseSecretWrites(strings.NewReader(l480Metrics +
		`apiserver_storage_transformation_operations_total{resource="configmaps",status="OK",transformation_type="to_storage",transformer_prefix="identity"} 9` + "\n" +
		`apiserver_storage_transformation_operations_total{resource="secrets",status="Internal",transformation_type="to_storage",transformer_prefix="identity"} 2` + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]float64{"aescbckey:": 77, "k8s:enc:aescbc:v1:": 77}
	if len(got) != len(want) || got["aescbckey:"] != 77 || got["k8s:enc:aescbc:v1:"] != 77 {
		t.Errorf("parseSecretWrites() = %v, want %v (Secrets stored OK only)", got, want)
	}
}

func TestEncryptionFromWrites(t *testing.T) {
	tests := []struct {
		name       string
		ops        map[string]float64
		decided    bool
		wantState  reconcile.EncryptionAtRest
		wantReason string
	}{
		{"aescbc (the L480)", map[string]float64{"aescbckey:": 77, "k8s:enc:aescbc:v1:": 77}, true, reconcile.EncryptionAtRestOn, reasonEncrypting},
		{"identity (K3s after a disable)", map[string]float64{"identity": 37}, true, reconcile.EncryptionAtRestOff, reasonPlainWrites},
		{"both", map[string]float64{"identity": 1, "k8s:enc:secretbox:v1:": 1}, true, reconcile.EncryptionAtRestUnknown, reasonMixedWrites},
		{"no writes counted", map[string]float64{}, false, "", ""},
		{"a key name only", map[string]float64{"aescbckey:": 3}, false, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := encryptionFromWrites(tt.ops)
			if ok != tt.decided || (ok && (got.State != tt.wantState || got.Reason != tt.wantReason || got.Message == "")) {
				t.Errorf("encryptionFromWrites() = %+v, %v; want %s/%s decided=%v", got, ok, tt.wantState, tt.wantReason, tt.decided)
			}
		})
	}
	if got, _ := encryptionFromWrites(map[string]float64{"k8s:enc:aescbc:v1:": 1}); !strings.Contains(got.Message, "(aescbc)") {
		t.Errorf("message = %q, want it to name aescbc", got.Message)
	}
}

// fakeAPIServer answers /metrics from metrics(probed), and records the
// probe Secret's apply.
type fakeAPIServer struct {
	metrics      func(probed bool) (int, string)
	probes, gets int
}

func (f *fakeAPIServer) handler(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/metrics":
		f.gets++
		code, body := f.metrics(f.probes > 0)
		w.WriteHeader(code)
		fmt.Fprint(w, body)
	case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/namespaces/"+Namespace+"/secrets/"+probeSecret:
		f.probes++
		_ = json.NewEncoder(w).Encode(kubernetes.Object{APIVersion: "v1", Kind: "Secret"})
	default:
		http.Error(w, "unexpected "+r.Method+" "+r.URL.Path, http.StatusBadRequest)
	}
}

func TestEncryptionAtRest_FromMetrics(t *testing.T) {
	tests := []struct {
		name       string
		metrics    func(probed bool) (int, string)
		wantState  reconcile.EncryptionAtRest
		wantReason string
		wantProbes int
		wantErr    bool
	}{
		{"encrypting", func(bool) (int, string) { return 200, l480Metrics }, reconcile.EncryptionAtRestOn, reasonEncrypting, 0, false},
		{"plain", func(bool) (int, string) { return 200, writesLine("identity", 37) }, reconcile.EncryptionAtRestOff, reasonPlainWrites, 0, false},
		{"no writes yet, then encrypted", func(probed bool) (int, string) {
			if probed {
				return 200, writesLine("k8s:enc:aescbc:v1:", 1)
			}
			return 200, ""
		}, reconcile.EncryptionAtRestOn, reasonEncrypting, 1, false},
		{"no configuration (kind)", func(bool) (int, string) { return 200, "apiserver_request_total 1\n" }, reconcile.EncryptionAtRestOff, reasonNoEncryptionConfig, 1, false},
		{"metrics forbidden (a managed cluster)", func(bool) (int, string) { return 403, "forbidden" }, reconcile.EncryptionAtRestUnknown, reasonMetricsNotReadable, 0, false},
		{"metrics failing", func(bool) (int, string) { return 500, "boom" }, "", "", 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeAPIServer{metrics: tt.metrics}
			p := NewProvider(nil).WithCluster(newTestKubeClient(t, f.handler))
			got, err := p.EncryptionAtRest(context.Background())
			if tt.wantErr {
				if err == nil {
					t.Fatalf("EncryptionAtRest() = %+v, want an error", got)
				}
				return
			}
			if err != nil || got.State != tt.wantState || got.Reason != tt.wantReason || got.Message == "" {
				t.Fatalf("EncryptionAtRest() = %+v, %v; want %s/%s", got, err, tt.wantState, tt.wantReason)
			}
			if f.probes != tt.wantProbes {
				t.Errorf("probe writes = %d, want %d", f.probes, tt.wantProbes)
			}
			// Cached: a second read doesn't ask again.
			gets := f.gets
			if again, err := p.EncryptionAtRest(context.Background()); err != nil || again != got || f.gets != gets {
				t.Errorf("second read = %+v, %v with %d more /metrics reads; want the cached answer", again, err, f.gets-gets)
			}
		})
	}
}

func TestEncryptionAtRest_NoCluster(t *testing.T) {
	got, err := NewProvider(nil).EncryptionAtRest(context.Background())
	if err != nil || got.State != reconcile.EncryptionAtRestUnknown || got.Reason != "NotReported" {
		t.Errorf("EncryptionAtRest() = %+v, %v; want unknown/NotReported", got, err)
	}
}

// GET /v1/secrets/status's ready follows OpenBao: sealed, uninitialized or
// gone is not ready, before the cluster is asked (spec 026 T009 F3).
func TestEncryptionAtRest_OpenBaoNotUp(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{
		"sealed": func(w http.ResponseWriter, r *http.Request) {
			json.NewEncoder(w).Encode(HealthStatus{Initialized: true, Sealed: true})
		},
		"uninitialized": func(w http.ResponseWriter, r *http.Request) {
			json.NewEncoder(w).Encode(HealthStatus{})
		},
		"no pod": func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) },
	} {
		t.Run(name, func(t *testing.T) {
			client, _ := newTestServerClient(t, h)
			if _, err := NewProvider(client).EncryptionAtRest(context.Background()); !errors.Is(err, reconcile.ErrProviderNotReady) {
				t.Fatalf("err = %v, want ErrProviderNotReady", err)
			}
		})
	}
	up, _ := newTestServerClient(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(HealthStatus{Initialized: true})
	})
	if got, err := NewProvider(up).EncryptionAtRest(context.Background()); err != nil || got.State != reconcile.EncryptionAtRestUnknown {
		t.Fatalf("unsealed, no cluster: %+v, %v", got, err)
	}
}
