package main

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/identity/thunderid"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
	"github.com/serendip-infra/serendip-infra/providers/secrets/openbao"
)

// Stops and starts the Secrets and Identity services of a real cluster 10
// times, as a platform backup does (spec 038 T005). Nobody can sign in
// meanwhile. With SERENDIP_STATE_LIVE=leave-stopped it stops them and ends,
// as a serendipd killed during a backup would: its next start must start
// them.
//
//	SERENDIP_STATE_LIVE=10 SERENDIP_KUBECONFIG=... SERENDIP_OPENBAO_CREDENTIALS_PATH=... \
//	  go test ./cmd/serendipd -run StateKeepers_Live -v
func TestStateKeepers_Live(t *testing.T) {
	mode := os.Getenv("SERENDIP_STATE_LIVE")
	if mode == "" {
		t.Skip("SERENDIP_STATE_LIVE isn't set")
	}
	cfg, err := kubernetes.LoadConfig(os.Getenv("SERENDIP_KUBECONFIG"))
	if err != nil {
		t.Fatal(err)
	}
	client, err := kubernetes.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	bao := openbao.NewProvider(openbao.NewClient(client.HTTPSProxyURL(openbao.Namespace, openbao.ServiceName, openbao.ListenPort), client.HTTPClient())).
		WithCluster(client).WithUnseal(os.Getenv("SERENDIP_OPENBAO_CREDENTIALS_PATH"))
	keepers := map[string]reconcile.StateKeeper{"secrets": bao, "identity": thunderid.NewState(client)}
	ctx, cancel := context.WithTimeout(context.Background(), 9*time.Minute)
	defer cancel()

	each := func(do func(reconcile.StateKeeper) error) {
		t.Helper()
		for name, k := range keepers {
			if err := do(k); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}
	}
	// until waits for all of them, and answers how long that took.
	until := func(what string, ok func(reconcile.StateService) bool) time.Duration {
		t.Helper()
		start := time.Now()
		for name, k := range keepers {
			for {
				s, err := k.State(ctx)
				if err == nil && ok(s) {
					break
				}
				if time.Since(start) > 2*time.Minute {
					t.Fatalf("%s isn't %s: %+v, %v", name, what, s, err)
				}
				time.Sleep(200 * time.Millisecond)
			}
		}
		return time.Since(start).Round(100 * time.Millisecond)
	}
	stop := func() time.Duration {
		each(func(k reconcile.StateKeeper) error { return k.StopState(ctx) })
		return until("stopped", func(s reconcile.StateService) bool { return s.Stopped && !s.Serving })
	}
	serving := func(s reconcile.StateService) bool { return s.Serving && !s.Stopped }

	until("serving at first", serving)
	if mode == "leave-stopped" {
		t.Logf("stopped in %s, and left so", stop())
		return
	}
	for i := range 10 {
		stopped := stop()
		each(func(k reconcile.StateKeeper) error { return k.StartState(ctx) })
		t.Logf("%d: stopped in %s, serving again %s later", i+1, stopped, until("serving", serving))
	}
}
