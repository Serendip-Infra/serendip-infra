package main

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// volumeCluster answers LocalVolumes by the cluster's machine name.
type volumeCluster struct {
	reconcile.NodeCluster
	asked []string
}

func (c *volumeCluster) LocalVolumes(_ context.Context, name string) ([]reconcile.VolumeRef, error) {
	c.asked = append(c.asked, name)
	switch name {
	case "machine-2":
		return []reconcile.VolumeRef{{Volume: "pvc-a1", ClaimNamespace: "shop", Claim: "data-db-0"}, {Volume: "pvc-b2", ClaimNamespace: "shop", Claim: "cache"}}, nil
	}
	return nil, errors.New("cluster unreachable")
}

// localVolumes reads the cluster by the Node's cluster name and answers
// the volumes with their claims (T019, T017; spec 032 T007).
func TestLocalVolumes_ByClusterName(t *testing.T) {
	if localVolumes(nil, nil, nil) != nil {
		t.Fatal("without a cluster, localVolumes must be nil (every remove refused)")
	}
	db, err := sqlite.Open(t.Context(), filepath.Join(t.TempDir(), "nodes.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	nodes := sqlite.NewNodeStores(db, nil).Nodes
	mk := func(name, clusterName string) string {
		n, err := nodes.Create(t.Context(), resource.Node{Metadata: resource.Metadata{Name: name},
			Status: resource.NodeStatus{Phase: resource.NodeJoined, ClusterName: clusterName}})
		if err != nil {
			t.Fatal(err)
		}
		return n.Metadata.ID
	}
	cluster := &volumeCluster{}
	f := localVolumes(nodes, cluster, nil)

	got, err := f(t.Context(), mk("box-2", "machine-2"))
	if err != nil || len(got) != 2 || got[0] != (reconcile.VolumeRef{Volume: "pvc-a1", ClaimNamespace: "shop", Claim: "data-db-0"}) {
		t.Errorf("box-2: %v %v, want both volumes with their claims", got, err)
	}
	if got, err := f(t.Context(), mk("box-3", "")); err != nil || len(got) != 0 {
		t.Errorf("a Node the cluster has no name for: %v %v, want none", got, err)
	}
	if _, err := f(t.Context(), mk("box-5", "other")); err == nil {
		t.Error("a cluster error was swallowed")
	}
	if !slices.Equal(cluster.asked, []string{"machine-2", "other"}) {
		t.Errorf("asked %v, want the cluster's names", cluster.asked)
	}
}

// PodsOn answers by the cluster's machine name.
func (c *volumeCluster) PodsOn(_ context.Context, name string) ([]string, error) {
	c.asked = append(c.asked, name)
	if name == "machine-2" {
		return []string{"shop/web-1"}, nil
	}
	return nil, errors.New("cluster unreachable")
}

// A drain preview's pods are read by the Node's cluster name (T023).
func TestNodeClusterView_PodsByClusterName(t *testing.T) {
	db, err := sqlite.Open(t.Context(), filepath.Join(t.TempDir(), "nodes.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	nodes := sqlite.NewNodeStores(db, nil).Nodes
	mk := func(name, clusterName string, phase ...resource.NodePhase) string {
		st := resource.NodeStatus{Phase: resource.NodeJoined, ClusterName: clusterName}
		if len(phase) > 0 {
			st.Phase = phase[0]
		}
		n, err := nodes.Create(t.Context(), resource.Node{Metadata: resource.Metadata{Name: name}, Status: st})
		if err != nil {
			t.Fatal(err)
		}
		return n.Metadata.ID
	}
	cluster := &volumeCluster{}
	pods := nodeClusterView(nodes, cluster, nil).Pods
	if got, err := pods(t.Context(), mk("box-2", "machine-2")); err != nil || !slices.Equal(got, []string{"shop/web-1"}) {
		t.Errorf("box-2: %v %v", got, err)
	}
	if got, err := pods(t.Context(), mk("box-3", "", resource.NodeRequested)); err != nil || len(got) != 0 {
		t.Errorf("a Node not in the cluster yet: %v %v, want none", got, err)
	}
	if _, err := pods(t.Context(), mk("box-4", "")); err == nil {
		t.Error("a joined Node without its cluster name read as no pods")
	}
	if _, err := pods(t.Context(), mk("box-5", "other")); err == nil {
		t.Error("a cluster error was swallowed")
	}
	if _, err := pods(t.Context(), "missing"); err == nil {
		t.Error("a missing Node read as no pods")
	}
	if !slices.Equal(cluster.asked, []string{"machine-2", "other"}) {
		t.Errorf("asked %v, want the cluster's names", cluster.asked)
	}
}
