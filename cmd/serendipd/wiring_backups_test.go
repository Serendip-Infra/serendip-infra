package main

import (
	"context"
	"encoding/base64"
	"encoding/pem"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/provider"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Everything that needs a cluster is wired at startup, before the cluster
// is reached: a mistake there stops serendipd, whatever the cluster does
// (spec 032 T009 shipped a nil provider to its live check).
func TestWiringWithAnUnreachableCluster(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	// A server that's gone: its address and certificate are still valid.
	srv := httptest.NewTLSServer(nil)
	ca := base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
	srv.Close()
	config := filepath.Join(dir, "kubeconfig")
	if err := os.WriteFile(config, []byte(`apiVersion: v1
kind: Config
current-context: c
contexts: [{name: c, context: {cluster: c, user: u}}]
clusters: [{name: c, cluster: {server: "`+srv.URL+`", certificate-authority-data: "`+ca+`"}}]
users: [{name: u, user: {token: t}}]
`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SERENDIP_OPENBAO_CREDENTIALS_PATH", filepath.Join(dir, "openbao.json"))
	db, err := sqlite.Open(ctx, filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	bus := event.NewInProcessBus()
	engine := newReconcileEngine(db, bus)
	authz, stop := api.NewPolicyEngine(db, bus)
	t.Cleanup(stop)
	kube, err := wireKubernetes(config, provider.NewRegistry(), db, bus, engine, authz, consoleURIs{}, func(string) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	nodes := sqlite.NewNodeStores(db, bus)
	alerts := wireAlerting(db, bus, kube.observability, kube.secretReconciler, func() string { return "http://localhost" }, kube.clusterRanges, kube.network.RequestMetrics, kube.tracing, nodes.Nodes)
	_, forgetPlatform, platform := registerBackups(db, filepath.Join(dir, "test.db"), bus, engine, alerts, kube)
	platform.Close()

	if _, ok := kube.deployments.(reconcile.AppStopper); !ok {
		t.Error("backups can't stop apps through the wired platform")
	}
	if forgetPlatform == nil || kube.cleaners[resource.KindPlatformRecoveryPoint] == nil {
		t.Error("a deleted platform backup has no clean-up")
	}
	clean := kube.cleaners[resource.KindRecoveryPoint]
	if clean == nil {
		t.Fatal("a deleted RecoveryPoint has no clean-up")
	}
	if err := clean(ctx, resource.ApprovalRef{Kind: resource.KindRecoveryPoint, ID: "p1"}); err == nil {
		t.Error("the clean-up reports success without reaching the cluster")
	}
}
