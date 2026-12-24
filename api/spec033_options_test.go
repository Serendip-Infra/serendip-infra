package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/provider"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/registry"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// setupTestCatalogue is two required capabilities: one chosen at setup with
// a built default, a built alternative and a planned one; one chosen at
// bootstrap.
var setupTestCatalogue = registry.Catalogue{Capabilities: []registry.CatalogueCapability{
	{Name: "secrets", Title: "Secrets", Default: "vault-a", Recommendation: "small", ChosenAt: resource.ChosenAtSetup, Required: true,
		Providers: []registry.CatalogueProvider{
			{Name: "vault-a", Summary: "A", Availability: resource.AvailabilityBuilt},
			{Name: "vault-b", Summary: "B", Availability: resource.AvailabilityBuilt},
			{Name: "vault-later", Summary: "later", Availability: resource.AvailabilityPlanned},
		}},
	{Name: "networking", Title: "Pod network", Default: "net-a", ChosenAt: resource.ChosenAtBootstrap, Required: true,
		Providers: []registry.CatalogueProvider{
			{Name: "net-a", Availability: resource.AvailabilityBuilt},
			{Name: "net-b", Availability: resource.AvailabilityBuilt},
		}},
}}

func mib(n int64) int64 { return n << 20 }

// setupMachine is n machines of allocatable memory each.
func setupMachine(n int, allocatableMiB int64) func(context.Context) ([]reconcile.ClusterNode, error) {
	return func(context.Context) ([]reconcile.ClusterNode, error) {
		var out []reconcile.ClusterNode
		for i := range n {
			out = append(out, reconcile.ClusterNode{Name: "node-" + string(rune('1'+i)), Ready: true, ControlPlane: i == 0, CPUMillicores: 4000,
				AllocatableMemory: mib(allocatableMiB), MemoryCapacity: mib(allocatableMiB + 100), DiskCapacity: 100 << 30,
				OS: "Ubuntu 24.04", Kernel: "6.8", Arch: "amd64", Version: "v1.36"})
		}
		return out, nil
	}
}

var setupProfiles = []api.SetupProfile{
	{Name: "edge-1", MinNodes: 1, Lacks: []string{"high availability", "replicated storage", "virtual machines"}, RecommendedPackages: []string{"obs"}},
	{Name: "small-3", MinNodes: 3, MinControlPlanes: 3, Lacks: []string{"virtual machines"}, RecommendedPackages: []string{"obs"}},
}

func newOptionsWorld(t *testing.T, nodes int, allocatableMiB int64, opts ...api.ServerOption) *setupWorld {
	t.Helper()
	cost := func(idle int) *provider.Requirements {
		return &provider.Requirements{IdleMemoryMiB: idle, PeakMemoryMiB: idle * 2, MeasuredOn: "test", Results: "test"}
	}
	threeNodes := func(context.Context) error {
		if nodes < 3 {
			return errors.New("replicated storage needs three machines")
		}
		return nil
	}
	cat := reconcile.Catalogue{
		"obs":        {Provider: "obs", Capability: "observability", Installer: nopInstaller{}, Requirements: cost(900)},
		"big":        {Provider: "big", Capability: "inference", Installer: nopInstaller{}, Requirements: cost(5000)},
		"replicated": {Provider: "replicated", Capability: "replicatedstorage", Installer: nopInstaller{}, Requirements: cost(300), Fits: threeNodes},
		"unmeasured": {Provider: "unmeasured", Capability: "tracing", Installer: nopInstaller{}},
	}
	w := newSetupWorld(t, append([]api.ServerOption{api.WithPackages(cat), api.WithSetupSources(api.SetupSources{
		Nodes:    setupMachine(nodes, allocatableMiB),
		Found:    func(context.Context) (map[string]string, error) { return map[string]string{"networking": "net-b"}, nil },
		Profiles: setupProfiles, PlatformMiB: 2000, PerNodeMiB: 500,
	})}, opts...)...)
	caps := sqlite.NewStore[resource.CapabilitySpec, resource.CapabilityStatus](w.db, resource.KindCapability)
	provs := sqlite.NewStore[resource.ProviderSpec, resource.ProviderStatus](w.db, resource.KindProvider)
	if err := registry.Seed(context.Background(), caps, provs, setupTestCatalogue); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *setupWorld) setupCall(method, path string, body any) *httptest.ResponseRecorder {
	w.t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rd)
	req.Header.Set("Authorization", "Setup "+testSetupCode)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, req)
	return rec
}

func decodeAs[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode: %v: %s", err, rec.Body.String())
	}
	return v
}

// Spec 033 T009: the machine, the profile, the capabilities from the
// registry, and each package's fit (criteria 4 to 7).
func TestSpec033_Options(t *testing.T) {
	// One machine of 8000 MiB: 8000 - 2000 - 1024 = 4976 MiB free.
	w := newOptionsWorld(t, 1, 8000)
	o := decodeAs[api.SetupOptions](t, w.setupCall(http.MethodGet, "/v1/setup/options", nil))

	if len(o.Machine.Nodes) != 1 || o.Machine.Nodes[0].AllocatableMiB != 8000 || o.Machine.Nodes[0].DiskGiB != 100 || o.Machine.Nodes[0].OS == "" {
		t.Errorf("machine = %+v", o.Machine)
	}
	if o.Machine.Profile == nil || o.Machine.Profile.Name != "edge-1" || len(o.Machine.Profile.Lacks) != 3 {
		t.Errorf("profile = %+v, want edge-1 with what it lacks", o.Machine.Profile)
	}

	byName := map[string]api.SetupCapabilityOption{}
	for _, c := range o.Capabilities {
		byName[c.Name] = c
	}
	sec := byName["secrets"]
	recommended := 0
	for _, p := range sec.Providers {
		if p.Recommended {
			recommended++
			if p.Name != "vault-a" {
				t.Errorf("recommended = %s", p.Name)
			}
		}
		if p.Name == "vault-later" && (p.Choosable || p.Availability != resource.AvailabilityPlanned) {
			t.Errorf("planned provider = %+v", p)
		}
	}
	if recommended != 1 || len(sec.Providers) != 3 || sec.Recommendation != "small" {
		t.Errorf("secrets = %+v: want three providers, one recommended, with its reason", sec)
	}
	if net := byName["networking"]; net.Found != "net-b" || net.Change == "" || net.ChosenAt != resource.ChosenAtBootstrap {
		t.Errorf("networking = %+v, want found net-b and how to change it", net)
	}

	fits := map[string]api.SetupPackageOption{}
	for _, p := range o.Packages {
		fits[p.Name] = p
	}
	if f := fits["obs"].Fit; !f.Tickable || !f.Ticked {
		t.Errorf("obs = %+v, want tickable and ticked (recommended, fits)", f)
	}
	if f := fits["big"].Fit; f.Tickable || f.ShortMiB != 24 || !strings.Contains(f.Reason, "24 MiB") {
		t.Errorf("big = %+v, want short by 24 MiB", f)
	}
	if f := fits["replicated"].Fit; f.Tickable || !strings.Contains(f.Reason, "three machines") {
		t.Errorf("replicated on one node = %+v, want refused with why", f)
	}
	if f := fits["unmeasured"].Fit; f.Tickable || f.Reason == "" {
		t.Errorf("unmeasured = %+v, want refused with why", f)
	}
	if o.Fit.PlatformMiB != 2000 || o.Fit.PackagesMiB != 900 || o.Fit.AppsMiB != 5100 || !o.Fit.Fits {
		t.Errorf("fit = %+v", o.Fit)
	}

	// Three machines: small-3, replicated storage can be ticked.
	w3 := newOptionsWorld(t, 3, 8000)
	o3 := decodeAs[api.SetupOptions](t, w3.setupCall(http.MethodGet, "/v1/setup/options", nil))
	if o3.Machine.Profile == nil || o3.Machine.Profile.Name != "small-3" {
		t.Errorf("three machines' profile = %+v", o3.Machine.Profile)
	}
	for _, p := range o3.Packages {
		if p.Name == "replicated" && !p.Fit.Tickable {
			t.Errorf("replicated on three nodes = %+v", p.Fit)
		}
	}
	// 3 machines: 2000 + 2*500 platform.
	if o3.Fit.PlatformMiB != 3000 {
		t.Errorf("three machines' platform = %d, want 3000", o3.Fit.PlatformMiB)
	}
	// T017: one control plane and two workers read as small-3, and the
	// page says its control plane doesn't survive a machine's loss yet.
	if len(o3.Machine.Notes) != 1 || !strings.Contains(o3.Machine.Notes[0], "Only 1 of these machines runs the Kubernetes control plane") {
		t.Errorf("three machines, one control plane: notes = %q", o3.Machine.Notes)
	}
	if len(o.Machine.Notes) != 0 {
		t.Errorf("one machine: notes = %q, want none (edge-1 names no minimum)", o.Machine.Notes)
	}

	// Without the code: refused.
	if got := w.withCode("", http.MethodGet, "/v1/setup/options"); got.Code != http.StatusUnauthorized {
		t.Errorf("options without the code: %d", got.Code)
	}
}

// Spec 033 T009 (criterion 6): a provider registered later through the
// registry is an option with no change to setup.
func TestSpec033_OptionsShowALaterProvider(t *testing.T) {
	w := newOptionsWorld(t, 1, 8000)
	ctx := context.Background()
	caps := sqlite.NewStore[resource.CapabilitySpec, resource.CapabilityStatus](w.db, resource.KindCapability)
	provs := sqlite.NewStore[resource.ProviderSpec, resource.ProviderStatus](w.db, resource.KindProvider)
	if _, err := registry.NewProviderRegistry(provs).Register(ctx, "vault-test", []string{"secrets"}, resource.ResourceRequirements{}, resource.HealthCheckContract{}); err != nil {
		t.Fatal(err)
	}
	all, err := caps.List(ctx, store.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range all {
		if c.Metadata.Name == "secrets" {
			c.Spec.Providers = append(c.Spec.Providers, "vault-test")
			if _, err := caps.Update(ctx, c); err != nil {
				t.Fatal(err)
			}
		}
	}
	o := decodeAs[api.SetupOptions](t, w.setupCall(http.MethodGet, "/v1/setup/options", nil))
	found := false
	for _, c := range o.Capabilities {
		for _, p := range c.Providers {
			if c.Name == "secrets" && p.Name == "vault-test" {
				found = p.Choosable && !p.Recommended
			}
		}
	}
	if !found {
		t.Errorf("a provider registered later isn't a choosable option: %+v", o.Capabilities)
	}
	r := decodeAs[api.SetupReview](t, w.setupCall(http.MethodPost, "/v1/setup/review", map[string]any{
		"providers": map[string]string{"secrets": "vault-test"}, "admin": map[string]any{"generate": true}}))
	if !r.OK || r.Choices.Providers["secrets"] != "vault-test" {
		t.Errorf("choosing it: %+v", r)
	}
}

// Spec 033 T009: review's failures (criteria 5, 7 and 9 in unit form). It
// writes nothing and never answers a password.
func TestSpec033_Review(t *testing.T) {
	w := newOptionsWorld(t, 1, 8000)
	good := map[string]any{"packages": []string{"obs"}, "admin": map[string]any{"username": "ops", "password": "correct horse battery"}}
	for _, tc := range []struct {
		name   string
		draft  map[string]any
		fields []string
	}{
		{"good", good, nil},
		{"defaults, generated", map[string]any{"admin": map[string]any{"generate": true}}, nil},
		{"planned provider", map[string]any{"providers": map[string]string{"secrets": "vault-later"}, "admin": map[string]any{"generate": true}}, []string{"providers.secrets"}},
		{"not a provider", map[string]any{"providers": map[string]string{"secrets": "nope"}, "admin": map[string]any{"generate": true}}, []string{"providers.secrets"}},
		{"unknown capability", map[string]any{"providers": map[string]string{"dns": "x"}, "admin": map[string]any{"generate": true}}, []string{"providers.dns"}},
		{"bootstrap choice differs", map[string]any{"providers": map[string]string{"networking": "net-a"}, "admin": map[string]any{"generate": true}}, []string{"providers.networking"}},
		{"replicated on one node", map[string]any{"packages": []string{"replicated"}, "admin": map[string]any{"generate": true}}, []string{"packages[0]"}},
		{"doesn't fit", map[string]any{"packages": []string{"big"}, "admin": map[string]any{"generate": true}}, []string{"packages[0]", "packages"}},
		{"unknown package", map[string]any{"packages": []string{"zzz"}, "admin": map[string]any{"generate": true}}, []string{"packages[0]"}},
		{"twice", map[string]any{"packages": []string{"obs", "obs"}, "admin": map[string]any{"generate": true}}, []string{"packages[1]"}},
		{"bad username", map[string]any{"admin": map[string]any{"username": "Admin!", "generate": true}}, []string{"admin.username"}},
		{"short password", map[string]any{"admin": map[string]any{"password": "short"}}, []string{"admin.password"}},
		{"no password", map[string]any{"admin": map[string]any{}}, []string{"admin.password"}},
		{"both", map[string]any{"admin": map[string]any{"password": "correct horse battery", "generate": true}}, []string{"admin.password"}},
	} {
		rec := w.setupCall(http.MethodPost, "/v1/setup/review", tc.draft)
		if strings.Contains(rec.Body.String(), "correct horse") {
			t.Errorf("%s: the answer holds the password", tc.name)
		}
		r := decodeAs[api.SetupReview](t, rec)
		var got []string
		for _, f := range r.Failures {
			got = append(got, f.Field)
		}
		if strings.Join(got, ",") != strings.Join(tc.fields, ",") || r.OK != (len(tc.fields) == 0) {
			t.Errorf("%s: failures %+v, ok %v; want fields %v", tc.name, r.Failures, r.OK, tc.fields)
		}
	}
	r := decodeAs[api.SetupReview](t, w.setupCall(http.MethodPost, "/v1/setup/review", good))
	if r.Password != "chosen" || r.Choices.AdminUsername != "ops" || r.Choices.Profile != "edge-1" ||
		r.Choices.Providers["secrets"] != "vault-a" || r.Choices.Providers["networking"] != "net-b" || !r.Fit.Fits {
		t.Errorf("good review = %+v", r)
	}
	// Review writes nothing: no setup row, no capability default changed.
	if s, err := sqlite.Setup(context.Background(), w.db); err != nil || s != nil {
		t.Errorf("review wrote the setup state: %+v %v", s, err)
	}
	// A pod network that can't be told is left out of the choices, never
	// guessed as the default, and naming one is refused.
	wu := newSetupWorld(t, api.WithSetupSources(api.SetupSources{Nodes: setupMachine(1, 8000),
		Found: func(context.Context) (map[string]string, error) { return map[string]string{}, nil }}))
	if err := registry.Seed(context.Background(), sqlite.NewStore[resource.CapabilitySpec, resource.CapabilityStatus](wu.db, resource.KindCapability),
		sqlite.NewStore[resource.ProviderSpec, resource.ProviderStatus](wu.db, resource.KindProvider), setupTestCatalogue); err != nil {
		t.Fatal(err)
	}
	ru := decodeAs[api.SetupReview](t, wu.setupCall(http.MethodPost, "/v1/setup/review", map[string]any{"admin": map[string]any{"generate": true}}))
	if _, ok := ru.Choices.Providers["networking"]; ok || !ru.OK {
		t.Errorf("unknown network: %+v", ru)
	}
	ru = decodeAs[api.SetupReview](t, wu.setupCall(http.MethodPost, "/v1/setup/review", map[string]any{
		"providers": map[string]string{"networking": "net-a"}, "admin": map[string]any{"generate": true}}))
	if ru.OK || len(ru.Failures) != 1 || ru.Failures[0].Field != "providers.networking" {
		t.Errorf("naming an unknown network: %+v", ru)
	}
	// A machine whose memory can't be read: named, and nothing fits. The
	// provider's error is logged, never answered (it can name the API server).
	w0 := newSetupWorld(t, api.WithSetupSources(api.SetupSources{
		Nodes: func(context.Context) ([]reconcile.ClusterNode, error) {
			return nil, errors.New("dial tcp 10.0.0.9:6443: refused")
		}}))
	r0 := decodeAs[api.SetupReview](t, w0.setupCall(http.MethodPost, "/v1/setup/review", map[string]any{"admin": map[string]any{"generate": true}}))
	if r0.OK || len(r0.Failures) == 0 || r0.Failures[0].Field != "machine" || !strings.Contains(r0.Failures[0].Reason, "didn't answer") ||
		strings.Contains(r0.Failures[0].Reason, "10.0.0.9") {
		t.Errorf("unread machine: %+v", r0)
	}
}
