package reconcile_test

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/core/topology"
)

// Spec 031 T023: every Environment is single-instance, with the reason
// in its HighlyAvailable condition, for 1, 2 and 3 Nodes; a pass with
// nothing changed writes nothing.
func TestEnvironmentReconciler_SingleInstanceWithReason(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "envs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	envs := sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment)
	nodes := sqlite.NewNodeStores(db, nil).Nodes
	r := reconcile.NewEnvironmentReconciler(envs, nodes)
	// A client's claim of ha is overwritten.
	env := mustV(envs.Create(ctx, resource.Environment{Metadata: resource.Metadata{Name: "prod"},
		Status: resource.EnvironmentStatus{Availability: resource.AvailabilityHA}}))
	ref := graph.ResourceRef{Kind: resource.KindEnvironment, ID: env.Metadata.ID}

	addNode := func(name string, primary bool) {
		mustV(nodes.Create(ctx, resource.Node{Metadata: resource.Metadata{Name: name},
			Spec: resource.NodeSpec{Role: resource.NodeRoleControlPlane, Address: "10.0.0.9"},
			Status: resource.NodeStatus{Phase: resource.NodeJoined, Primary: primary, Status: resource.Status{Conditions: []resource.Condition{
				{Type: resource.NodeConditionHealthy, Status: resource.ConditionTrue, Reason: "Test"}}}}}))
	}
	for i, name := range []string{"n1", "n2", "n3"} {
		addNode(name, i == 0)
		if err := r.Reconcile(ctx, ref); err != nil {
			t.Fatal(err)
		}
		got := mustV(envs.Get(ctx, env.Metadata.ID))
		if got.Status.Availability != resource.AvailabilitySingleInstance {
			t.Errorf("%d nodes: availability %q", i+1, got.Status.Availability)
		}
		c := got.Status.Conditions
		if len(c) != 1 || c[0].Type != resource.EnvironmentConditionHighlyAvailable || c[0].Status != resource.ConditionFalse ||
			c[0].Reason != topology.EnvironmentReasonSingleInstance || !strings.Contains(c[0].Message, "single instance on n1") {
			t.Errorf("%d nodes: conditions %+v", i+1, c)
		}
		// Nothing changed: no write.
		if err := r.Reconcile(ctx, ref); err != nil {
			t.Fatal(err)
		}
		if again := mustV(envs.Get(ctx, env.Metadata.ID)); again.Metadata.ResourceVersion != got.Metadata.ResourceVersion {
			t.Errorf("%d nodes: a pass with nothing changed wrote the Environment", i+1)
		}
	}
	// A new primary changes the message: written, with the condition's
	// transition time kept (its status held).
	before := mustV(envs.Get(ctx, env.Metadata.ID))
	for _, id := range []string{"n1", "n3"} {
		list := mustV(nodes.List(ctx, store.ListOptions{}))
		for _, n := range list {
			if n.Metadata.Name == id {
				n.Status.Primary = id == "n3"
				mustV(nodes.Update(ctx, n))
			}
		}
	}
	if err := r.Reconcile(ctx, ref); err != nil {
		t.Fatal(err)
	}
	after := mustV(envs.Get(ctx, env.Metadata.ID))
	if c := after.Status.Conditions; len(c) != 1 || !strings.Contains(c[0].Message, "single instance on n3") ||
		!c[0].LastTransitionTime.Equal(before.Status.Conditions[0].LastTransitionTime) {
		t.Errorf("after the primary moved: conditions %+v (before %+v)", c, before.Status.Conditions)
	}
	// A deleted Environment is no error.
	if err := r.Reconcile(ctx, graph.ResourceRef{Kind: resource.KindEnvironment, ID: "gone"}); err != nil {
		t.Errorf("Reconcile(gone) = %v", err)
	}
}

// A replica is named by its Node; a machine the cluster names like
// another Node (but isn't it) is never counted on that Node.
func TestServiceViews_NamesByNode(t *testing.T) {
	nodes := []resource.Node{
		{Metadata: resource.Metadata{Name: "a"}, Status: resource.NodeStatus{Phase: resource.NodeJoined, ClusterName: "k-a"}},
		{Metadata: resource.Metadata{Name: "b"}, Status: resource.NodeStatus{Phase: resource.NodeJoined}},
		// A removed Node's old cluster name names nothing now.
		{Metadata: resource.Metadata{Name: "old"}, Status: resource.NodeStatus{Phase: resource.NodeRemoved, ClusterName: "k-old"}},
	}
	got := reconcile.ServiceViews([]reconcile.WorkloadPlacement{
		{Packages: []string{"secrets", "storage"}, Workload: "ns/w", Nodes: []string{"k-a", "a", "b", "z", "k-old"}},
	}, nodes)
	want := []string{"a", "a (not a Node)", "b", "z", "k-old"}
	if len(got) != 1 || got[0].Package != "secrets, storage" || got[0].Workload != "ns/w" || !slices.Equal(got[0].Nodes, want) {
		t.Errorf("ServiceViews = %+v, want nodes %v", got, want)
	}
}
