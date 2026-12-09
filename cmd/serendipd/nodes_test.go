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
// the volumes' names, which a remove's acknowledgement uses (T019, T017).
func TestLocalVolumes_ByClusterNameAnsweringVolumeNames(t *testing.T) {
	if localVolumes(nil, nil) != nil {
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
	f := localVolumes(nodes, cluster)

	got, err := f(t.Context(), mk("box-2", "machine-2"))
	if err != nil || !slices.Equal(got, []string{"pvc-a1", "pvc-b2"}) {
		t.Errorf("box-2: %v %v, want the volume names", got, err)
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
