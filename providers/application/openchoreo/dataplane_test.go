package openchoreo

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// newTestKubeClient mirrors providers/secrets/openbao/deploy_test.go's
// own helper of the same name exactly (different package, can't reuse
// it directly).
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

func TestDataPlaneEnsure_AppliesAgentTrustAndGatewayInOneObject(t *testing.T) {
	api := newFakeAPI()
	client := newTestKubeClient(t, api.handler(t))

	if err := NewDataPlane(client).Ensure(context.Background(), testGateway); err != nil {
		t.Fatalf("Ensure() = %v", err)
	}
	if len(api.applies) != 1 {
		t.Fatalf("applies = %d (%v), want 1", len(api.applies), api.calls)
	}
	a := api.applies[0]
	if a.path != dataPlanePath() || a.fieldManager != kubernetes.FieldManager || a.force != "true" {
		t.Errorf("apply = %s fieldManager=%q force=%q", a.path, a.fieldManager, a.force)
	}
	if a.body.APIVersion != "openchoreo.dev/v1alpha1" || a.body.Kind != "DataPlane" ||
		a.body.Metadata.Name != DefaultDataPlaneName || a.body.Metadata.Namespace != ControlPlaneNamespace {
		t.Errorf("envelope = %+v", a.body)
	}
	want := `{"clusterAgent":{"clientCA":{"secretKeyRef":{"name":"cluster-agent-tls","namespace":"openchoreo-data-plane","key":"ca.crt"}}},` +
		`"gateway":{"ingress":{"external":{"name":"serendip-external","namespace":"kgateway-system","http":{"port":30080,"host":"localhost"}}}}}`
	if string(a.body.Spec) != want {
		t.Errorf("spec = %s\nwant  %s", a.body.Spec, want)
	}

	// A repeat pass is the same request and stores nothing.
	api.writes = 0
	if err := NewDataPlane(client).Ensure(context.Background(), testGateway); err != nil {
		t.Fatal(err)
	}
	if api.writes != 0 || string(api.applies[1].body.Spec) != want {
		t.Errorf("repeat: writes = %d, spec = %s", api.writes, api.applies[1].body.Spec)
	}
}

func TestDataPlaneEnsure_GatewayChangeIsApplied(t *testing.T) {
	api := newFakeAPI()
	client := newTestKubeClient(t, api.handler(t))
	if err := NewDataPlane(client).Ensure(context.Background(), testGateway); err != nil {
		t.Fatal(err)
	}
	moved := testGateway
	moved.Port = 31080
	api.writes = 0
	if err := NewDataPlane(client).Ensure(context.Background(), moved); err != nil {
		t.Fatal(err)
	}
	if api.writes != 1 || !strings.Contains(string(api.objects[dataPlanePath()].Spec), `"port":31080`) {
		t.Errorf("writes = %d, spec = %s; want the new port applied", api.writes, api.objects[dataPlanePath()].Spec)
	}
}

func TestDataPlaneEnsure_APIErrorPropagates(t *testing.T) {
	api := newFakeAPI()
	api.failPath = dataPlanePath()
	if err := NewDataPlane(newTestKubeClient(t, api.handler(t))).Ensure(context.Background(), testGateway); err == nil ||
		!strings.Contains(err.Error(), "DataPlane") {
		t.Fatalf("Ensure() = %v, want an error naming the DataPlane", err)
	}
}

// dataPlaneObserved makes the stored DataPlane report its current generation as
// taken.
func dataPlaneObserved(api *fakeAPI) {
	api.mu.Lock()
	defer api.mu.Unlock()
	obj := api.objects[dataPlanePath()]
	obj.Status = mustJSON(map[string]any{"observedGeneration": obj.Metadata.Generation})
	api.objects[dataPlanePath()] = obj
}

const (
	plainIngress = `{"name":"serendip-external","namespace":"kgateway-system","http":{"port":30080,"host":"localhost"}}`
	httpsIngress = `{"name":"serendip-external","namespace":"kgateway-system","https":{"listenerName":"https","port":443,"host":"t034.test"}}`
)

func ingressOf(t *testing.T, api *fakeAPI) string {
	t.Helper()
	var spec struct {
		Gateway struct {
			Ingress struct {
				External json.RawMessage `json:"external"`
			} `json:"ingress"`
		} `json:"gateway"`
	}
	if err := json.Unmarshal(api.objects[dataPlanePath()].Spec, &spec); err != nil {
		t.Fatal(err)
	}
	return string(spec.Gateway.Ingress.External)
}

// Apps over HTTPS (spec 034 plan decision 8): the https block alone, ready
// once the platform has taken it, kept by the foundations' Ensure, and
// plain HTTP again with "".
func TestDataPlane_EnsureAppsHTTPS(t *testing.T) {
	api := newFakeAPI()
	d := NewDataPlane(newTestKubeClient(t, api.handler(t)))
	ctx := context.Background()
	if _, _, _, err := d.EnsureAppsHTTPS(ctx, "t034.test"); !errors.Is(err, reconcile.ErrProviderNotReady) {
		t.Fatalf("before the foundations: err = %v, want ErrProviderNotReady", err)
	}
	if err := d.Ensure(ctx, testGateway); err != nil {
		t.Fatal(err)
	}
	dataPlaneObserved(api)

	ready, reason, _, err := d.EnsureAppsHTTPS(ctx, "t034.test")
	if err != nil || ready || reason != "DataPlaneNotObserved" {
		t.Fatalf("= (%v, %q, %v), want not ready until the platform takes it", ready, reason, err)
	}
	if got := ingressOf(t, api); got != httpsIngress {
		t.Errorf("ingress = %s\nwant      %s", got, httpsIngress)
	}
	dataPlaneObserved(api)
	api.writes = 0
	if ready, _, _, err := d.EnsureAppsHTTPS(ctx, "t034.test"); err != nil || !ready {
		t.Fatalf("= (%v, %v), want ready", ready, err)
	}
	if err := d.Ensure(ctx, testGateway); err != nil {
		t.Fatal(err)
	}
	if api.writes != 0 || ingressOf(t, api) != httpsIngress {
		t.Errorf("writes = %d, ingress = %s; want the https block kept", api.writes, ingressOf(t, api))
	}

	if _, _, _, err := d.EnsureAppsHTTPS(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if got := ingressOf(t, api); got != plainIngress {
		t.Errorf("off: ingress = %s, want %s", got, plainIngress)
	}
}

// After a restart, a DataPlane serving apps over HTTPS is left as it is
// until the HTTPS reconciler says what it wants.
func TestDataPlane_RestartLeavesHTTPSAlone(t *testing.T) {
	api := newFakeAPI()
	client := newTestKubeClient(t, api.handler(t))
	ctx := context.Background()
	d := NewDataPlane(client)
	if err := d.Ensure(ctx, testGateway); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := d.EnsureAppsHTTPS(ctx, "t034.test"); err != nil {
		t.Fatal(err)
	}

	restarted := NewDataPlane(client)
	api.applies = nil
	if err := restarted.Ensure(ctx, testGateway); err != nil {
		t.Fatal(err)
	}
	if len(api.applies) != 0 || ingressOf(t, api) != httpsIngress {
		t.Errorf("a restart's Ensure applied %d times, ingress %s", len(api.applies), ingressOf(t, api))
	}
	if _, _, _, err := restarted.EnsureAppsHTTPS(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if got := ingressOf(t, api); got != plainIngress {
		t.Errorf("ingress = %s, want %s", got, plainIngress)
	}
}

// The foundations' Ensure and the HTTPS reconciler's EnsureAppsHTTPS run
// on different goroutines: whatever the interleaving, the stored shape is
// the one EnsureAppsHTTPS was last asked for.
func TestDataPlane_ConcurrentEnsures(t *testing.T) {
	api := newFakeAPI()
	d := NewDataPlane(newTestKubeClient(t, api.handler(t)))
	ctx := context.Background()
	if err := d.Ensure(ctx, testGateway); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 20; i++ {
			if err := d.Ensure(ctx, testGateway); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	for i := 0; i < 10; i++ {
		domain := "t034.test"
		if i%2 == 1 {
			domain = ""
		}
		if _, _, _, err := d.EnsureAppsHTTPS(ctx, domain); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, _, err := d.EnsureAppsHTTPS(ctx, "t034.test"); err != nil {
		t.Fatal(err)
	}
	<-done
	if got := ingressOf(t, api); got != httpsIngress {
		t.Errorf("ingress = %s, want the last shape asked for", got)
	}
}
