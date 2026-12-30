package sqlite_test

import (
	"context"
	"fmt"
	"slices"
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
		if got, err := book.Take(ctx, id, port, label, false); err != nil || got != want {
			t.Errorf("Take(%s, %s) = %v, %v; want %v", port, label, got, err, want)
		}
	}
	take(ids[0], "http", "web-dev", true)
	take(ids[0], "http", "web-dev", true) // again
	take(ids[1], "http", "other-dev", true)
	take(ids[0], "http", "other-dev", false)
	take(ids[0], "http", "web-stage", true) // renamed: the old one is still its own
	take(ids[1], "admin", "web-dev", false)
	take(ids[0], "http", "web-dev", true) // and back
	take(ids[0], "admin", "web-dev", false)
	take(ids[1], "http", "web-dev", false)
	take("gone", "http", "free-dev", false)
	if err := book.Move(ctx, ids[0], "http", "web"); err != nil {
		t.Fatal(err)
	}
	if got, err := book.Of(ctx, ids[0]); err != nil || len(got) != 1 || got["web"].Label != "web-dev" || !slices.Equal(got["web"].Former, []string{"web-stage"}) {
		t.Errorf("after the move Of = %v, %v; want web-dev on web", got, err)
	}
	if _, err := book.Take(ctx, ids[1], "http", "", false); err == nil {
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
	// A route takes only so many: the oldest stop working, and stay held.
	for i := range 12 {
		take(ids[1], "http", fmt.Sprintf("web-%d", i), true)
	}
	got, err := book.Of(ctx, ids[1])
	if f := got["http"].Former; err != nil || got["http"].Label != "web-11" || len(f) != 9 || f[0] != "web-10" || f[8] != "web-2" {
		t.Errorf("after many names: %+v, %v", got, err)
	}
	again, err := deployments.Create(ctx, resource.Deployment{Metadata: resource.Metadata{Name: "three"}})
	if err != nil {
		t.Fatal(err)
	}
	take(again.Metadata.ID, "http", "web-0", false)
}
