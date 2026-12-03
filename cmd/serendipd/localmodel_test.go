package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/ai"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/providers/ai/llamacpp"
)

// The package sets the connection only when there's none or a removal
// cleared it; a person's change to it, or a connection set by hand, is
// never undone by a reconcile. A removal clears only the package's own.
func TestLocalModelConnection(t *testing.T) {
	db, err := sqlite.Open(t.Context(), filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	conns := sqlite.NewStore[resource.AIConnectionSpec, resource.AIConnectionStatus](db, resource.KindAIConnection)
	p := &localModelPackage{conns: conns}
	ctx := systemCtx(t.Context())
	get := func() resource.AIConnection {
		t.Helper()
		l, err := conns.List(ctx, store.ListOptions{})
		if err != nil || len(l) != 1 {
			t.Fatalf("connections: %v %d", err, len(l))
		}
		return l[0]
	}
	set := func(spec resource.AIConnectionSpec) {
		t.Helper()
		c := get()
		c.Spec = spec
		if _, err := conns.Update(ctx, c); err != nil {
			t.Fatal(err)
		}
	}

	// None yet: the package's is created.
	if kept, err := p.connect(ctx); err != nil || kept || get().Spec != packageConnection() {
		t.Fatalf("first connect: %v %v %+v", kept, err, get().Spec)
	}
	// A person disables it (their PUT keeps source package): it stays so.
	off := packageConnection()
	off.Enabled = false
	set(off)
	if kept, err := p.connect(ctx); err != nil || kept || get().Spec != off {
		t.Errorf("a disabled package connection was reset: %v %v %+v", kept, err, get().Spec)
	}
	// Removal clears it; a reinstall sets it again.
	if err := p.disconnect(ctx); err != nil || get().Spec != clearedConnection() {
		t.Fatalf("disconnect: %v %+v", err, get().Spec)
	}
	if kept, err := p.connect(ctx); err != nil || kept || get().Spec != packageConnection() {
		t.Errorf("reconnect after a removal: %v %v %+v", kept, err, get().Spec)
	}
	// Set by hand: kept by connect and by a removal.
	manual := resource.AIConnectionSpec{Enabled: true, BaseURL: "http://gpu.lan:8080/v1", Model: "qwen", Source: resource.AISourceManual}
	set(manual)
	if kept, err := p.connect(ctx); err != nil || !kept || get().Spec != manual {
		t.Errorf("a manual connection: %v %v %+v", kept, err, get().Spec)
	}
	if err := p.disconnect(ctx); err != nil || get().Spec != manual {
		t.Errorf("a removal touched a manual connection: %v %+v", err, get().Spec)
	}
	// A manual one cleared by hand isn't the package's cleared shape.
	set(resource.AIConnectionSpec{Source: resource.AISourceManual})
	if kept, _ := p.connect(ctx); !kept {
		t.Error("a manual connection cleared by hand was taken over")
	}
	if err := resource.ValidateAIConnection(resource.Metadata{}, clearedConnection()); err != nil {
		t.Errorf("the cleared shape doesn't validate: %v", err)
	}
}

func TestFitsTier(t *testing.T) {
	gpu := llamacpp.Node{Hardware: ai.Hardware{GPUs: 1, GPUMemoryBytes: 8 << 30}, Vendor: llamacpp.VendorNVIDIA}
	if err := fitsTier(gpu); err != nil {
		t.Errorf("an 8 GiB GPU: %v", err)
	}
	unlabelled := llamacpp.Node{Hardware: ai.Hardware{GPUs: 1}, Vendor: llamacpp.VendorNVIDIA}
	if err := fitsTier(unlabelled); err == nil || !strings.Contains(err.Error(), "isn't labelled") {
		t.Errorf("an unlabelled GPU: %v", err)
	}
	if err := fitsTier(llamacpp.Node{Hardware: ai.Hardware{MemoryBytes: 64 << 30}}); err == nil || !strings.Contains(err.Error(), "no node has a GPU") {
		t.Errorf("CPU only: %v", err)
	}
	// The test override is off unless set to exactly 1.
	t.Setenv(tierOverrideEnv, "")
	if tierOverridden() {
		t.Error("the override is on by default")
	}
	t.Setenv(tierOverrideEnv, "true")
	if tierOverridden() {
		t.Error("the override took a value other than 1")
	}
}
