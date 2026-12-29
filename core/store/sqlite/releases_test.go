package sqlite_test

import (
	"context"
	"maps"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

func TestReleaseNumbers_GivenOnceAndGoneWithTheComponent(t *testing.T) {
	db := openMigrated(t)
	ctx := context.Background()
	n := sqlite.NewReleaseNumbers(db)
	comps := sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent)
	c, err := comps.Create(ctx, resource.Component{Metadata: resource.Metadata{Name: "web"}})
	if err != nil {
		t.Fatal(err)
	}
	web := c.Metadata.ID
	for _, r := range []struct{ comp, release string }{{web, "r-a"}, {web, "r-b"}, {"other", "r-a"}, {web, "r-a"}, {web, "r-c"}} {
		if err := n.Number(ctx, r.comp, r.release); err != nil {
			t.Fatal(err)
		}
	}
	got, err := n.Of(ctx, []string{web, "unknown"})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]int{"r-a": 1, "r-b": 2, "r-c": 3}; len(got) != 1 || !maps.Equal(got[web], want) {
		t.Errorf("Of = %v, want only %s: %v", got, web, want)
	}
	if err := n.Number(ctx, web, ""); err == nil {
		t.Error("an empty release got a number")
	}
	var in store.ApprovalIntent
	in.Approval.Spec.Action = resource.ApprovalAction{Verb: "delete", Target: resource.Scope{Kind: resource.KindComponent, ID: web}}
	in.Approval.Status.Phase = resource.ApprovalApproved
	del := store.WithApproval(ctx, in)
	if err := comps.Delete(del, web, false); err != nil {
		t.Fatal(err)
	}
	if got, err := n.Of(ctx, []string{web, "other"}); err != nil || len(got) != 1 || got["other"]["r-a"] != 1 {
		t.Errorf("after the delete Of = %v, %v; want only the other Component's", got, err)
	}
}

// An upgraded install numbers what already ran in the order it ran, once.
func TestMigration0021_NumbersWhatRan(t *testing.T) {
	type dep struct {
		running string
		history []string // newest first, as stored
	}
	for name, tc := range map[string]struct {
		deployments []dep
		deliveries  []string // in date order
		want        []string // oldest first
	}{
		// The dev store's shape: production was promoted late to an old
		// release, so delivery dates alone would call that one the newest.
		"rolled back": {
			deployments: []dep{{"r4", []string{"r3", "r2", "r1"}}, {"r1", []string{"r3"}}, {}},
			deliveries:  []string{"r0", "r3", "r1"},
			want:        []string{"r0", "r1", "r2", "r3", "r4"},
		},
		"a new Deployment on a newer release": {
			deployments: []dep{{"r4", []string{"r3", "r2", "r1"}}, {"r5", nil}},
			want:        []string{"r1", "r2", "r3", "r4", "r5"},
		},
		"production behind a full history": {
			deployments: []dep{{"r21", []string{"r20", "r19", "r18", "r17", "r16", "r15", "r14", "r13", "r12", "r11"}}, {"r02", []string{"r01"}}},
			want:        []string{"r01", "r02", "r11", "r12", "r13", "r14", "r15", "r16", "r17", "r18", "r19", "r20", "r21"},
		},
		"one the leader never ran, between two it did": {
			deployments: []dep{{"r4", []string{"r3", "r1"}}, {"r2", []string{"r1"}}},
			want:        []string{"r1", "r2", "r3", "r4"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			db := openMigrated(t)
			ctx := context.Background()
			c, err := sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent).
				Create(ctx, resource.Component{Metadata: resource.Metadata{Name: "web"}})
			if err != nil {
				t.Fatal(err)
			}
			web := c.Metadata.ID
			deploys := sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](db, resource.KindDeployment)
			for _, d := range tc.deployments {
				if _, err := deploys.Create(ctx, resource.Deployment{Metadata: resource.Metadata{Name: "web"}, Spec: resource.DeploymentSpec{Component: web},
					Status: resource.DeploymentStatus{Release: d.running, History: d.history}}); err != nil {
					t.Fatal(err)
				}
			}
			for _, q := range []string{
				`DELETE FROM schema_migrations WHERE version = 21`,
				`DROP TRIGGER release_number_component_gone`,
				`DROP TABLE release_number`,
				`INSERT INTO delivery (id, deployment_id, component_id, environment_id, source, release, requested_at, ready_at) VALUES ('x', 'd', 'gone', 'e', 'live', 'r9', 1, 1)`,
				`INSERT INTO delivery (id, deployment_id, component_id, environment_id, source, release, requested_at) VALUES ('y', 'd', '` + web + `', 'e', 'live', 'never-ran', 1)`,
			} {
				if _, err := db.ExecContext(ctx, q); err != nil {
					t.Fatal(err)
				}
			}
			for i, r := range tc.deliveries {
				if _, err := db.ExecContext(ctx, `INSERT INTO delivery (id, deployment_id, component_id, environment_id, source, release, requested_at, ready_at)
					VALUES (?, 'd', ?, 'e', 'live', ?, ?, 1)`, "z"+r, web, r, 1000+i); err != nil {
					t.Fatal(err)
				}
			}
			if err := sqlite.Migrate(ctx, db); err != nil {
				t.Fatal(err)
			}
			got, err := sqlite.NewReleaseNumbers(db).Of(ctx, []string{web, "gone"})
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]int{}
			for i, r := range tc.want {
				want[r] = i + 1
			}
			if len(got) != 1 || !maps.Equal(got[web], want) {
				t.Errorf("numbers = %v, want only %v", got, want)
			}
		})
	}
}
