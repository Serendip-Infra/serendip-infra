package main

import (
	"context"
	"errors"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
)

type nodesCluster struct {
	reconcile.NodeCluster
	nodes []reconcile.ClusterNode
	err   error
}

func (c nodesCluster) Nodes(context.Context) ([]reconcile.ClusterNode, error) { return c.nodes, c.err }

// Spec 033 T009: the wizard's sources from the composition root.
func TestSetupSources(t *testing.T) {
	src, err := setupSources(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if src.Nodes != nil || src.Found != nil {
		t.Error("without a cluster, the machines must be unknown, not guessed")
	}
	if len(src.Profiles) == 0 || src.Profiles[0].Name != "edge-1" || len(src.Profiles[0].Lacks) == 0 {
		t.Errorf("profiles = %+v", src.Profiles)
	}
	if src.PlatformMiB != platformIdleMiB() || src.PerNodeMiB <= 0 || src.PerNodeMiB >= src.PlatformMiB {
		t.Errorf("platform %d MiB, per node %d MiB", src.PlatformMiB, src.PerNodeMiB)
	}

	detect := func(context.Context) (detectedNetwork, error) { return detectedNetwork{name: "cilium"}, nil }
	k3s := nodesCluster{nodes: []reconcile.ClusterNode{{Name: "a", Version: "v1.36.4+k3s1"}}}
	got, err := foundAtBootstrap(context.Background(), k3s, detect)
	if err != nil || got[capCompute] != "k3s" || got[capNetworking] != "cilium" {
		t.Errorf("k3s with cilium: %v %v", got, err)
	}
	// Another distribution (kind): the cluster software can't be told.
	kind := nodesCluster{nodes: []reconcile.ClusterNode{{Name: "a", Version: "v1.36.1"}}}
	if got, err := foundAtBootstrap(context.Background(), kind, detect); err != nil || got[capCompute] != "" {
		t.Errorf("kind: %v %v", got, err)
	}
	if _, err := foundAtBootstrap(context.Background(), nodesCluster{err: errors.New("down")}, detect); err == nil {
		t.Error("an unread cluster must be an error")
	}
}
