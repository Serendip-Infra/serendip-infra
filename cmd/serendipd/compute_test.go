package main

import (
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/provider"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// The cost sampler's namespaces are unchanged by spec 031's move to
// platformPackages, plus the secret-files (spec 036) and replicated storage (spec 032) packages, in a fixed
// order, and a namespace two packages share is named for both.
func TestPlatformPackages(t *testing.T) {
	got := costPlatformNamespaces()
	want := []string{"cert-manager", "kgateway-system", "kube-system", "longhorn-system", "openchoreo-control-plane", "openchoreo-data-plane",
		"openchoreo-observability-plane", "openchoreo-workflow-plane", "serendip-builds", "serendip-identity", "serendip-llm",
		"serendip-secretfiles", "serendip-system", "workflows-serendip-builds"}
	if !slices.Equal(got, want) {
		t.Errorf("costPlatformNamespaces = %v\nwant %v", got, want)
	}
	for range 20 {
		if !slices.Equal(costPlatformNamespaces(), want) {
			t.Fatal("costPlatformNamespaces' order changes between calls")
		}
	}
	if p := platformPackages()["serendip-system"]; !slices.Equal(p, []string{"secrets", "storage"}) {
		t.Errorf("serendip-system's packages = %q", p)
	}
	if p := platformPackages()["kube-system"]; !slices.Equal(p, []string{"cluster"}) {
		t.Errorf("kube-system's packages = %q", p)
	}
	if p := platformPackages()["serendip-secretfiles"]; !slices.Equal(p, []string{"secretfiles"}) {
		t.Errorf("serendip-secretfiles's packages = %q", p)
	}
}

func TestNewComputeRegistersTheCapability(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	client, err := kubernetes.NewClient(kubernetes.Config{Host: srv.URL, CAData: caPEM})
	if err != nil {
		t.Fatal(err)
	}
	registry := provider.NewRegistry()
	c := newCompute(client, registry)
	got, ok := registry.Lookup(capCompute)
	if !ok || got != any(c) {
		t.Fatalf("Lookup(compute) = %v, %t", got, ok)
	}
	if _, ok := got.(reconcile.NodeCluster); !ok {
		t.Error("the compute capability isn't a NodeCluster")
	}
	// The availability report reads both its cluster views from it (T023).
	v := nodeClusterView(nil, c, nil)
	if v.PlatformWorkloads == nil || v.Workloads == nil || v.Pods == nil {
		t.Errorf("nodeClusterView(compute): platform workloads wired %t, Component counts %t, pods %t", v.PlatformWorkloads != nil, v.Workloads != nil, v.Pods != nil)
	}
	if v := nodeClusterView(nil, nil, nil); v.PlatformWorkloads != nil || v.Workloads != nil || v.Pods != nil {
		t.Error("nodeClusterView(nil) reads a cluster")
	}
}
