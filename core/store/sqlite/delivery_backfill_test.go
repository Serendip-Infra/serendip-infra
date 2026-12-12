package sqlite_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/delivery"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 030 T016: earlier deploys rebuilt from the audit log, once.
func TestBackfillDeliveries(t *testing.T) {
	sdb := openMigrated(t)
	ctx := context.Background()
	mk := func(kind resource.Kind, name string, owner *resource.OwnerRef) string {
		st := sqlite.NewStore[map[string]any, resource.Status](sdb, kind)
		m := resource.Metadata{Name: name}
		if owner != nil {
			m.OwnerRefs = []resource.OwnerRef{*owner}
		}
		r, err := st.Create(ctx, resource.Resource[map[string]any, resource.Status]{Metadata: m})
		if err != nil {
			t.Fatal(err)
		}
		return r.Metadata.ID
	}
	proj := mk(resource.KindProject, "p", nil)
	env := mk(resource.KindEnvironment, "dev", &resource.OwnerRef{Kind: resource.KindProject, ID: proj})
	env2 := mk(resource.KindEnvironment, "prod", &resource.OwnerRef{Kind: resource.KindProject, ID: proj})
	app := mk(resource.KindApplication, "shop", &resource.OwnerRef{Kind: resource.KindProject, ID: proj})
	comp := mk(resource.KindComponent, "web", &resource.OwnerRef{Kind: resource.KindApplication, ID: app})

	deps := sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](sdb, resource.KindDeployment)
	create := func(env, release string) resource.Deployment {
		d, err := deps.Create(ctx, resource.Deployment{Metadata: resource.Metadata{Name: "web",
			OwnerRefs: []resource.OwnerRef{{Kind: resource.KindEnvironment, ID: env}}},
			Spec: resource.DeploymentSpec{Component: comp, Release: release}})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	update := func(d resource.Deployment, change func(*resource.Deployment)) resource.Deployment {
		change(&d)
		out, err := deps.Update(ctx, d)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	// Deployment a, in dev: the latest, a status write, an overrides
	// change, r2, r1, then back to r2.
	a := create(env, "")
	a = update(a, func(d *resource.Deployment) { d.Status.Release = "r0" })
	a = update(a, func(d *resource.Deployment) { d.Spec.Overrides.Env = map[string]string{"A": "1"} })
	a = update(a, func(d *resource.Deployment) { d.Spec.Release = "r2" })
	a = update(a, func(d *resource.Deployment) { d.Spec.Release = "r1" })
	update(a, func(d *resource.Deployment) { d.Spec.Release = "r2" })
	// b, in prod: created, then a write that opened a live record at its
	// own UpdatedAt, as the API does: that write isn't rebuilt again.
	b := create(env2, "r1")
	// The live record opens at the next write's time, and only writes
	// strictly before it are rebuilt: let the clock leave the create's
	// millisecond, or the create is skipped as already recorded.
	for time.Now().UnixMilli() <= b.Metadata.UpdatedAt.UnixMilli() {
		time.Sleep(100 * time.Microsecond)
	}
	b = update(b, func(d *resource.Deployment) { d.Spec.Release = "r3" })
	db := sqlite.NewDB(sdb)
	recs := sqlite.NewDeliveries(sdb)
	if err := db.Atomically(ctx, func(tx store.Tx) error {
		_, err := recs.OpenIn(ctx, tx, store.DeliveryRecord{Record: delivery.Record{Deployment: b.Metadata.ID, Component: comp,
			Environment: env2, RequestedAt: b.Metadata.UpdatedAt}, Via: delivery.ViaWrite})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// A rename isn't a deploy.
	update(b, func(d *resource.Deployment) { d.Metadata.Name = "web-renamed" })
	// c, in dev again: the Component ran there before.
	c := create(env, "r9")

	// An unreadable row is skipped and counted, not fatal.
	if _, err := sdb.Exec(`INSERT INTO audit_log (id, actor, interface, kind, resource_id, before, after, at)
		VALUES ('broken', 'x', 'api', 'Deployment', 'gone', NULL, '{not json', '2026-01-01T00:00:00.000000000Z')`); err != nil {
		t.Fatal(err)
	}
	// Two writes of one Deployment at the same instant keep their order.
	tie := create(env2, "t1")
	tie = update(tie, func(d *resource.Deployment) { d.Spec.Release = "t2" })
	if _, err := sdb.Exec(`UPDATE audit_log SET at = (SELECT MIN(at) FROM audit_log WHERE resource_id = ?) WHERE resource_id = ?`,
		tie.Metadata.ID, tie.Metadata.ID); err != nil {
		t.Fatal(err)
	}

	added, ran, err := sqlite.BackfillDeliveries(ctx, sdb)
	if err != nil || !ran {
		t.Fatalf("BackfillDeliveries = %d, %v, %v", added, ran, err)
	}
	kinds := func(id string) []delivery.Kind {
		rs, err := recs.Of(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		var out []delivery.Kind
		for _, r := range rs {
			if r.Source != delivery.SourceAudit {
				continue
			}
			if !r.ReadyAt.IsZero() || r.Environment == "" || r.ApplicationID != app || r.ProjectID != proj {
				t.Errorf("record %+v (app %q, project %q)", r.Record, r.ApplicationID, r.ProjectID)
			}
			out = append(out, r.Kind)
		}
		return out
	}
	for _, tc := range []struct {
		name string
		id   string
		want []delivery.Kind
	}{
		{"a", a.Metadata.ID, []delivery.Kind{delivery.KindInitial, delivery.KindRedeploy, delivery.KindNewRelease, delivery.KindNewRelease, delivery.KindRollback}},
		{"b, up to its live record", b.Metadata.ID, []delivery.Kind{delivery.KindInitial}},
		{"c", c.Metadata.ID, []delivery.Kind{delivery.KindNewRelease}},
		{"a tie in time", tie.Metadata.ID, []delivery.Kind{delivery.KindNewRelease, delivery.KindNewRelease}},
	} {
		if got := kinds(tc.id); !slices.Equal(got, tc.want) {
			t.Errorf("%s: kinds %v, want %v", tc.name, got, tc.want)
		}
	}
	if added != 9 {
		t.Errorf("added %d, want 9", added)
	}
	var note string
	if err := sdb.QueryRow(`SELECT note FROM migration_notes WHERE note LIKE 'delivery backfill:%'`).Scan(&note); err != nil ||
		note != "delivery backfill: 9 earlier deploys rebuilt from the audit log; 1 unreadable rows skipped" {
		t.Errorf("note %q, %v", note, err)
	}

	// Once: a second start does nothing, and with the mark lost a re-run
	// adds nothing.
	if added, ran, err := sqlite.BackfillDeliveries(ctx, sdb); err != nil || ran || added != 0 {
		t.Errorf("second run = %d, %v, %v", added, ran, err)
	}
	if _, err := sdb.Exec(`DELETE FROM migration_notes WHERE note LIKE 'delivery backfill:%'`); err != nil {
		t.Fatal(err)
	}
	if added, ran, err := sqlite.BackfillDeliveries(ctx, sdb); err != nil || !ran || added != 0 {
		t.Errorf("re-run with the mark lost = %d, %v, %v", added, ran, err)
	}
	// dev holds a's records and c's.
	if n, err := recs.List(ctx, store.DeliveryQuery{ComponentID: comp, EnvironmentID: env}); err != nil || len(n) != 6 {
		t.Errorf("dev records = %d, %v", len(n), err)
	}
}
