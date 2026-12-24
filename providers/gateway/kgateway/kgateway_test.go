package kgateway

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/providers/internal/helm"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

type fakeHelm struct {
	calls [][]string
	errs  []error
}

func (f *fakeHelm) run(ctx context.Context, args ...string) ([]byte, error) {
	i := len(f.calls)
	f.calls = append(f.calls, args)
	if i < len(f.errs) {
		return nil, f.errs[i]
	}
	return nil, nil
}

func TestDeployer_Ensure_CRDsThenChartsInOrder(t *testing.T) {
	h := &fakeHelm{}
	var order []string
	d := &Deployer{run: func(ctx context.Context, args ...string) ([]byte, error) {
		order = append(order, "helm:"+args[2])
		return h.run(ctx, args...)
	}, ensureCRDs: func(context.Context, *kubernetes.Client) error {
		order = append(order, "gatewayapi")
		return nil
	}}

	if err := d.Ensure(context.Background()); err != nil {
		t.Fatalf("Ensure() = %v", err)
	}
	if got := strings.Join(order, ","); got != "gatewayapi,helm:kgateway-crds,helm:kgateway" {
		t.Errorf("order = %s", got)
	}
	main := strings.Join(h.calls[1], " ")
	for _, want := range []string{"--version " + Version, "--namespace " + Namespace, "controller.extraEnv.KGW_ENABLE_EXPERIMENTAL_GATEWAY_API_FEATURES=false", "--wait"} {
		if !strings.Contains(main, want) {
			t.Errorf("controller install args %q missing %q", main, want)
		}
	}
	if !strings.Contains(strings.Join(h.calls[0], " "), crdsChart+" --version "+Version) {
		t.Errorf("crds install args = %v", h.calls[0])
	}
}

func TestDeployer_Ensure_FailuresStopEarly(t *testing.T) {
	d := &Deployer{run: (&fakeHelm{}).run, ensureCRDs: func(context.Context, *kubernetes.Client) error { return errors.New("offline") }}
	if err := d.Ensure(context.Background()); err == nil || !strings.Contains(err.Error(), "offline") {
		t.Errorf("Ensure() = %v, want the Gateway API error", err)
	}

	h := &fakeHelm{errs: []error{errors.New("crds failed")}}
	d = &Deployer{run: h.run, ensureCRDs: func(context.Context, *kubernetes.Client) error { return nil }}
	if err := d.Ensure(context.Background()); err == nil {
		t.Fatal("Ensure() = nil, want the crds failure")
	}
	if len(h.calls) != 1 {
		t.Errorf("helm calls = %d, want 1 (controller install must not run after a crds failure)", len(h.calls))
	}
}

// Each release that a stopped serendipd left locked is recovered, and the
// install goes on (bug #572).
func TestDeployer_Ensure_RecoversALockedRelease(t *testing.T) {
	for _, locked := range []string{"kgateway-crds", "kgateway"} {
		t.Run(locked, func(t *testing.T) {
			var ran []string
			held := true
			d := &Deployer{run: func(_ context.Context, args ...string) ([]byte, error) {
				name := args[1]
				if args[0] == "upgrade" {
					name = args[2]
				}
				ran = append(ran, args[0]+" "+name)
				switch {
				case args[0] == "upgrade" && name == locked && held:
					return nil, errors.New("exit status 1: " + helm.Busy)
				case args[0] == "status":
					return []byte(`{"info":{"status":"pending-install"}}`), nil
				case args[0] == "uninstall":
					held = false
				}
				return nil, nil
			}, ensureCRDs: func(context.Context, *kubernetes.Client) error { return nil }}
			if err := d.Ensure(context.Background()); err != nil {
				t.Fatalf("Ensure() = %v", err)
			}
			got := strings.Join(ran, ", ")
			if want := "upgrade " + locked + ", status " + locked + ", uninstall " + locked + ", upgrade " + locked; !strings.Contains(got, want) {
				t.Errorf("ran %s, want %s in it", got, want)
			}
			if ran[len(ran)-1] != "upgrade kgateway" {
				t.Errorf("ran %s, want it to end with the controller's install", got)
			}
		})
	}
}

// fakeAPI stores objects by item path. PATCH replaces the spec wholesale
// with the patch's spec (enough for the merge patches this package sends,
// which always carry the full owned spec). Every write bumps generation.
type fakeAPI struct {
	mu       sync.Mutex
	objects  map[string]kubernetes.Object
	calls    []string
	failPath string
	// onGet lets a test mutate state (e.g. mark programmed) on each GET.
	onGet func(path string, obj *kubernetes.Object)
	// applies is every server-side apply body, keyed by path, in order;
	// writes counts the applies that changed a stored spec.
	applies map[string][]kubernetes.Object
	// raw is the last apply body by path, for kinds with top-level fields.
	raw     map[string]json.RawMessage
	queries []string
	writes  int
}

func newFakeAPI() *fakeAPI { return &fakeAPI{objects: map[string]kubernetes.Object{}} }

func (f *fakeAPI) count(method string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, method+" ") {
			n++
		}
	}
	return n
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	if f.failPath != "" && strings.HasPrefix(r.URL.Path, f.failPath) {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	switch r.Method {
	case http.MethodDelete:
		if _, ok := f.objects[r.URL.Path]; !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		delete(f.objects, r.URL.Path)
		f.writes++
		w.Write([]byte(`{}`))
	case http.MethodGet:
		if r.URL.Path == grantsPath {
			// The cluster-wide list, by the one label selector sent.
			sel := strings.SplitN(r.URL.Query().Get("labelSelector"), "=", 2)
			var items []kubernetes.Object
			for path, obj := range f.objects {
				if strings.Contains(path, "/referencegrants/") && len(sel) == 2 && obj.Metadata.Labels[sel[0]] == sel[1] {
					items = append(items, obj)
				}
			}
			json.NewEncoder(w).Encode(map[string]any{"items": items})
			return
		}
		obj, ok := f.objects[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if f.onGet != nil {
			f.onGet(r.URL.Path, &obj)
			f.objects[r.URL.Path] = obj
		}
		json.NewEncoder(w).Encode(obj)
	case http.MethodPost:
		var obj kubernetes.Object
		json.NewDecoder(r.Body).Decode(&obj)
		obj.Metadata.Generation = 1
		f.objects[r.URL.Path+"/"+obj.Metadata.Name] = obj
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(obj)
	case http.MethodPatch:
		if r.Header.Get("Content-Type") != "application/apply-patch+yaml" {
			w.WriteHeader(http.StatusUnsupportedMediaType)
			return
		}
		// Server-side apply, modeled for this package's objects: the
		// applied spec replaces the stored one (Serendip owns all of it),
		// generation moves only on a real change, status is kept.
		body, _ := io.ReadAll(r.Body)
		var in kubernetes.Object
		json.Unmarshal(body, &in)
		if f.applies == nil {
			f.applies = map[string][]kubernetes.Object{}
			f.raw = map[string]json.RawMessage{}
		}
		f.raw[r.URL.Path] = body
		if in.Spec == nil {
			// A kind whose fields are top-level: compare the whole body.
			in.Spec = body
		}
		f.applies[r.URL.Path] = append(f.applies[r.URL.Path], in)
		f.queries = append(f.queries, r.URL.RawQuery)
		obj, ok := f.objects[r.URL.Path]
		switch {
		case !ok:
			obj = in
			obj.Metadata.Generation = 1
			f.writes++
		case string(obj.Spec) != string(in.Spec):
			obj.Spec = in.Spec
			obj.Metadata.Generation++
			f.writes++
		}
		f.objects[r.URL.Path] = obj
		json.NewEncoder(w).Encode(obj)
	}
}

func newTestClient(t *testing.T, api *fakeAPI) *kubernetes.Client {
	t.Helper()
	srv := httptest.NewTLSServer(api)
	t.Cleanup(srv.Close)
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	client, err := kubernetes.NewClient(kubernetes.Config{Host: srv.URL, CAData: caPEM})
	if err != nil {
		t.Fatalf("NewClient() = %v", err)
	}
	return client
}

func programmed(status string, gen int64) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"conditions": []any{map[string]any{
		"type": "Programmed", "status": status, "reason": "TestReason", "message": "test message", "observedGeneration": gen,
	}}})
	return b
}

// markProgrammed makes every GET of the Gateway report Programmed=True for
// its current generation.
func markProgrammed(path string, obj *kubernetes.Object) {
	if strings.HasPrefix(path, gatewaysPath) {
		obj.Status = programmed("True", obj.Metadata.Generation)
	}
}

func testProvider(t *testing.T, api *fakeAPI) *Provider {
	p := NewProvider(newTestClient(t, api), "localhost", 30080, map[string]string{"example.dev/proxy": "gateway"})
	p.pollInterval = time.Millisecond
	p.timeout = 50 * time.Millisecond
	return p
}

func TestEnsureGateway_FreshAppliesParametersAndGateway(t *testing.T) {
	api := newFakeAPI()
	api.onGet = markProgrammed
	p := testProvider(t, api)

	ep, ready, _, _, err := p.EnsureGateway(context.Background())
	if err != nil || !ready {
		t.Fatalf("EnsureGateway() = (ready %v, err %v), want ready", ready, err)
	}
	if ep.Name != GatewayName || ep.Namespace != Namespace || ep.Host != "localhost" || ep.Port != 30080 {
		t.Errorf("endpoint = %+v", ep)
	}

	if n := api.count(http.MethodPost); n != 0 {
		t.Errorf("POST calls = %d, want 0 (apply creates)", n)
	}
	for _, q := range api.queries {
		if q != "fieldManager=serendip&force=true" {
			t.Errorf("apply query = %q, want fieldManager=serendip&force=true", q)
		}
	}
	params := api.objects[parametersPath+"/"+GatewayName]
	if params.Kind != "GatewayParameters" || params.APIVersion != "gateway.kgateway.dev/v1alpha1" {
		t.Errorf("parameters kind/apiVersion = %s/%s", params.Kind, params.APIVersion)
	}
	if got := string(params.Spec); got != `{"kube":{"service":{"type":"NodePort","ports":[{"port":80,"nodePort":30080}]}}}` {
		t.Errorf("parameters spec = %s", got)
	}

	gw := api.objects[gatewaysPath+"/"+GatewayName]
	var spec gatewaySpec
	json.Unmarshal(gw.Spec, &spec)
	if spec.GatewayClassName != "kgateway" || spec.Infrastructure.ParametersRef.Name != GatewayName ||
		spec.Infrastructure.ParametersRef.Kind != "GatewayParameters" || len(spec.Listeners) != 1 ||
		spec.Listeners[0].Port != 80 || spec.Listeners[0].Protocol != "HTTP" || spec.Listeners[0].AllowedRoutes.Namespaces.From != "All" {
		t.Errorf("gateway spec = %s", gw.Spec)
	}
}

func TestEnsureGateway_UnchangedStoresNothing(t *testing.T) {
	api := newFakeAPI()
	api.onGet = markProgrammed
	p := testProvider(t, api)
	if _, _, _, _, err := p.EnsureGateway(context.Background()); err != nil {
		t.Fatal(err)
	}
	api.writes = 0

	if _, ready, _, _, err := p.EnsureGateway(context.Background()); err != nil || !ready {
		t.Fatalf("second EnsureGateway() = (%v, %v)", ready, err)
	}
	if api.writes != 0 {
		t.Errorf("stored writes on unchanged ensure = %d, want 0", api.writes)
	}
}

// A Gateway deleted by hand is recreated on the next ensure (cmd's
// foundations loop).
func TestEnsureGateway_DeletedGatewayIsRecreated(t *testing.T) {
	api := newFakeAPI()
	api.onGet = markProgrammed
	p := testProvider(t, api)
	if _, _, _, _, err := p.EnsureGateway(context.Background()); err != nil {
		t.Fatal(err)
	}
	delete(api.objects, gatewaysPath+"/"+GatewayName)

	if _, ready, _, _, err := p.EnsureGateway(context.Background()); err != nil || !ready {
		t.Fatalf("EnsureGateway() after delete = (%v, %v)", ready, err)
	}
	if _, ok := api.objects[gatewaysPath+"/"+GatewayName]; !ok {
		t.Error("deleted Gateway was not recreated")
	}
}

func TestEnsureGateway_ChangedNodePortIsApplied(t *testing.T) {
	api := newFakeAPI()
	api.onGet = markProgrammed
	if _, _, _, _, err := testProvider(t, api).EnsureGateway(context.Background()); err != nil {
		t.Fatal(err)
	}
	api.writes = 0

	p := NewProvider(newTestClient(t, api), "localhost", 31000, map[string]string{"example.dev/proxy": "gateway"})
	p.pollInterval, p.timeout = time.Millisecond, 50*time.Millisecond
	if _, _, _, _, err := p.EnsureGateway(context.Background()); err != nil {
		t.Fatal(err)
	}
	if api.writes != 1 {
		t.Fatalf("stored writes = %d, want exactly one (GatewayParameters)", api.writes)
	}
	if !strings.Contains(string(api.objects[parametersPath+"/"+GatewayName].Spec), `"nodePort":31000`) {
		t.Errorf("parameters spec = %s", api.objects[parametersPath+"/"+GatewayName].Spec)
	}
}

func TestEnsureGateway_NeverProgrammedReportsNotReady(t *testing.T) {
	api := newFakeAPI()
	api.onGet = func(path string, obj *kubernetes.Object) {
		if strings.HasPrefix(path, gatewaysPath) {
			obj.Status = programmed("False", obj.Metadata.Generation)
		}
	}
	ep, ready, reason, message, err := testProvider(t, api).EnsureGateway(context.Background())
	if err != nil || ready {
		t.Fatalf("= (ready %v, err %v), want not ready, no error", ready, err)
	}
	if reason != "TestReason" || message != "test message" || ep.Name != GatewayName {
		t.Errorf("reason/message = %q/%q, ep %+v", reason, message, ep)
	}
}

func TestEnsureGateway_StaleProgrammedConditionIgnored(t *testing.T) {
	api := newFakeAPI()
	api.onGet = func(path string, obj *kubernetes.Object) {
		if strings.HasPrefix(path, gatewaysPath) {
			obj.Metadata.Generation = 3
			obj.Status = programmed("True", 2)
		}
	}
	if _, ready, _, _, err := testProvider(t, api).EnsureGateway(context.Background()); err != nil || ready {
		t.Errorf("= (ready %v, err %v), want not ready for a condition from an older generation", ready, err)
	}
}

func TestEnsureGateway_APIErrorPropagates(t *testing.T) {
	api := newFakeAPI()
	api.failPath = parametersPath
	if _, _, _, _, err := testProvider(t, api).EnsureGateway(context.Background()); err == nil {
		t.Error("EnsureGateway() = nil error, want the API failure")
	}
}
