package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/ai"
	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 029 T011: serendipd with no AI connection starts no runner
// goroutine, however many automatic investigations arrive; enabling the
// connection lets the runner pick up the one waiting.
func TestBuiltInRunner_NoConnectionNoGoroutine(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "runner.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	bus := event.NewInProcessBus()
	var asked atomic.Int32
	b := wireBuiltInRunner(bus, func(string, string) ai.ChatModel { asked.Add(1); return nil })
	defer b.stop()
	h := api.NewServer(db, bus, map[string]string{"key": "admin"}, nil, nil, nil, nil, b.serverOptions()...).Handler
	b.runner.Start(ctx)

	actx := audit.WithActor(ctx, "rule:r1")
	incs := sqlite.NewStore[resource.IncidentSpec, resource.IncidentStatus](db, resource.KindIncident).SetBus(bus)
	writer := reconcile.NewInvestigationWriter(reconcile.InvestigationWriterOptions{
		Investigations: sqlite.NewStore[resource.InvestigationSpec, resource.InvestigationStatus](db, resource.KindInvestigation).SetBus(bus)})
	for range 3 {
		inc, err := incs.Create(actx, resource.Incident{Metadata: resource.Metadata{Name: "inc"}, Spec: resource.IncidentSpec{Title: "down", Severity: "high"}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Create(actx, resource.Investigation{
			Metadata: resource.Metadata{OwnerRefs: []resource.OwnerRef{{Kind: resource.KindIncident, ID: inc.Metadata.ID}}},
			Spec:     resource.InvestigationSpec{Purpose: resource.PurposeDiagnosis, Trigger: resource.TriggerAutomatic},
			Status:   resource.InvestigationStatus{RequestedBy: "rule:r1"},
		}); err != nil {
			t.Fatal(err)
		}
		if b.runner.Active() {
			t.Fatal("a runner goroutine started with no connection")
		}
	}
	buf := make([]byte, 1<<20)
	if stacks := buf[:runtime.Stack(buf, true)]; bytes.Contains(stacks, []byte("serendip-infra/investigate.")) {
		t.Fatalf("a runner goroutine is running with no connection:\n%s", stacks)
	}
	if asked.Load() != 0 || b.runner.Connected(ctx) {
		t.Fatal("the runner reached for a model with no connection")
	}

	// Enabled, it looks again and takes the work (the model here is nil,
	// so it stops at the connection's key: no Secrets capability).
	req := httptest.NewRequest(http.MethodPut, "/v1/ai/connection",
		bytes.NewBufferString(`{"spec":{"enabled":true,"baseURL":"http://model.invalid/v1","model":"m"}}`))
	req.Header.Set("Authorization", "Bearer key")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("PUT connection: %d %s", rec.Code, rec.Body)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !b.runner.Connected(ctx) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !b.runner.Connected(ctx) {
		t.Fatal("the runner didn't see the connection enabled")
	}
	wctx, done := context.WithTimeout(ctx, 5*time.Second)
	defer done()
	if err := b.runner.Idle(wctx); err != nil {
		t.Fatal(err)
	}
}
