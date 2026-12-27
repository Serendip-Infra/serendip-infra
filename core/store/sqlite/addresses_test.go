package sqlite_test

import (
	"context"
	"maps"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 035 T040: a name is one Deployment's until it's freed.
func TestAppAddresses_OneDeploymentsUntilFreed(t *testing.T) {
	db := openMigrated(t)
	ctx := context.Background()
	book := sqlite.NewAppAddresses(db)
	deployments := sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](db, resource.KindDeployment)
	var ids []string
	for _, name := range []string{"one", "two"} {
		d, err := deployments.Create(ctx, resource.Deployment{Metadata: resource.Metadata{Name: name}})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, d.Metadata.ID)
	}
	take := func(id, port, label string, want bool) {
		t.Helper()
		if got, err := book.Take(ctx, id, port, label); err != nil || got != want {
			t.Errorf("Take(%s, %s) = %v, %v; want %v", port, label, got, err, want)
		}
	}
	take(ids[0], "http", "web-dev", true)
	take(ids[0], "http", "web-dev", true)    // again
	take(ids[0], "http", "other-dev", false) // it keeps the one it has
	take(ids[0], "admin", "web-dev", false)
	take(ids[1], "http", "web-dev", false)
	take("gone", "http", "free-dev", false)
	if err := book.Move(ctx, ids[0], "http", "web"); err != nil {
		t.Fatal(err)
	}
	if got, err := book.Of(ctx, ids[0]); err != nil || !maps.Equal(got, map[string]string{"web": "web-dev"}) {
		t.Errorf("after the move Of = %v, %v; want web-dev on web", got, err)
	}
	if _, err := book.Take(ctx, ids[1], "http", ""); err == nil {
		t.Error("an empty name was taken")
	}
	var in store.ApprovalIntent
	in.Approval.Spec.Action = resource.ApprovalAction{Verb: "delete", Target: resource.Scope{Kind: resource.KindDeployment, ID: ids[0]}}
	in.Approval.Status.Phase = resource.ApprovalApproved
	if err := deployments.Delete(store.WithApproval(ctx, in), ids[0], false); err != nil {
		t.Fatal(err)
	}
	take(ids[1], "http", "web-dev", false) // the platform may still serve it
	if err := book.Free(ctx, ids[0]); err != nil {
		t.Fatal(err)
	}
	take(ids[1], "http", "web-dev", true)
}
