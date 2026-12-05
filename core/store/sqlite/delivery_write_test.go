package sqlite_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/delivery"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 030 T013: a Deployment write and its delivery record commit
// together (UpdateIn), and an undeploy supersedes the open records.

func TestUpdateIn_CommitsAndRollsBackWithItsTransaction(t *testing.T) {
	sdb := openMigrated(t)
	ctx := context.Background()
	db := sqlite.NewDB(sdb)
	deps := sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](sdb, resource.KindDeployment)
	d, err := deps.Create(ctx, resource.Deployment{Metadata: resource.Metadata{Name: "web"}, Spec: resource.DeploymentSpec{Component: "c1"}})
	if err != nil {
		t.Fatal(err)
	}

	// Rolled back: nothing changes.
	d.Spec.Release = "r1"
	boom := errors.New("the record failed")
	if err := db.Atomically(ctx, func(tx store.Tx) error {
		if _, err := deps.UpdateIn(ctx, tx, d); err != nil {
			return err
		}
		return boom
	}); !errors.Is(err, boom) {
		t.Fatalf("Atomically = %v, want the fn's error", err)
	}
	if got, _ := deps.Get(ctx, d.Metadata.ID); got.Spec.Release != "" || got.Metadata.ResourceVersion != 1 {
		t.Fatalf("after a rollback: release %q version %d, want unchanged", got.Spec.Release, got.Metadata.ResourceVersion)
	}

	// Committed: the new version, as stored.
	var out resource.Deployment
	if err := db.Atomically(ctx, func(tx store.Tx) error {
		var err error
		out, err = deps.UpdateIn(ctx, tx, d)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if out.Spec.Release != "r1" || out.Metadata.ResourceVersion != 2 {
		t.Errorf("UpdateIn = release %q version %d, want r1 and 2", out.Spec.Release, out.Metadata.ResourceVersion)
	}
	// A stale version is a conflict, as with Update.
	if err := db.Atomically(ctx, func(tx store.Tx) error {
		_, err := deps.UpdateIn(ctx, tx, d)
		return err
	}); !errors.Is(err, store.ErrConflict) {
		t.Errorf("a stale UpdateIn = %v, want ErrConflict", err)
	}
}

func TestDelete_UndeploySupersedesOpenDeliveries(t *testing.T) {
	sdb := openMigrated(t)
	ctx := context.Background()
	db, deliveries := sqlite.NewDB(sdb), sqlite.NewDeliveries(sdb)
	envs := sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](sdb, resource.KindEnvironment)
	deps := sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](sdb, resource.KindDeployment)
	env, err := envs.Create(ctx, resource.Environment{Metadata: resource.Metadata{Name: "dev"}})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, name := range []string{"web", "api"} {
		d, err := deps.Create(ctx, resource.Deployment{
			Metadata: resource.Metadata{Name: name, OwnerRefs: []resource.OwnerRef{{Kind: resource.KindEnvironment, ID: env.Metadata.ID}}},
			Spec:     resource.DeploymentSpec{Component: "c-" + name},
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, d.Metadata.ID)
		openDelivery(t, db, deliveries, deliveryRecord(d.Metadata.ID, time.Now().Add(-time.Minute)))
	}
	cause := func(id string) string {
		t.Helper()
		rs, err := deliveries.Of(ctx, id)
		if err != nil || len(rs) != 1 {
			t.Fatalf("records of %s = %v, %v; want one", id, rs, err)
		}
		if rs[0].SupersededAt.IsZero() {
			return "open"
		}
		return rs[0].SupersedeCause
	}

	// Undeploying web supersedes its record; api's stays open.
	if err := deps.Delete(store.WithApproval(ctx, intent(resource.Scope{Kind: resource.KindDeployment, ID: ids[0]}, false)), ids[0], false); err != nil {
		t.Fatal(err)
	}
	if got := cause(ids[0]); got != delivery.CauseUndeploy {
		t.Errorf("web's record after its undeploy: %q, want %q", got, delivery.CauseUndeploy)
	}
	if got := cause(ids[1]); got != "open" {
		t.Errorf("api's record: %q, want open", got)
	}
	// Removing the Environment undeploys api through the cascade.
	if err := envs.Delete(store.WithApproval(ctx, intent(resource.Scope{Kind: resource.KindEnvironment, ID: env.Metadata.ID}, true)), env.Metadata.ID, true); err != nil {
		t.Fatal(err)
	}
	if got := cause(ids[1]); got != delivery.CauseUndeploy {
		t.Errorf("api's record after the cascade: %q, want %q", got, delivery.CauseUndeploy)
	}
}

// UpdateIn's event goes out only when its transaction commits, its audit
// row goes with the transaction, and it refuses a foreign transaction and
// a missing resource.
func TestUpdateIn_EventsAuditAndRefusals(t *testing.T) {
	sdb := openMigrated(t)
	ctx := context.Background()
	db := sqlite.NewDB(sdb)
	bus := event.NewInProcessBus()
	var events []event.Event
	bus.Subscribe(resource.KindDeployment, func(e event.Event) { events = append(events, e) })
	deps := sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](sdb, resource.KindDeployment).SetBus(bus)
	d, err := deps.Create(ctx, resource.Deployment{Metadata: resource.Metadata{Name: "web"}, Spec: resource.DeploymentSpec{Component: "c1"}})
	if err != nil {
		t.Fatal(err)
	}
	audits := func() int {
		var n int
		if err := sdb.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE resource_id = ?`, d.Metadata.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	events, before := nil, audits()

	d.Spec.Release = "r1"
	_ = db.Atomically(ctx, func(tx store.Tx) error {
		if _, err := deps.UpdateIn(ctx, tx, d); err != nil {
			return err
		}
		if len(events) != 0 {
			t.Errorf("an event before the commit: %+v", events)
		}
		return errors.New("roll back")
	})
	if len(events) != 0 || audits() != before {
		t.Errorf("after a rollback: %d events, %d audit rows; want none", len(events), audits()-before)
	}
	if err := db.Atomically(ctx, func(tx store.Tx) error {
		_, err := deps.UpdateIn(ctx, tx, d)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Type != event.EventUpdated || events[0].ID != d.Metadata.ID || audits() != before+1 {
		t.Errorf("after the commit: events %+v, %d audit rows; want one update and one row", events, audits()-before)
	}

	// Another database's transaction is refused; so is a resource that
	// isn't there.
	other := sqlite.NewDB(openMigrated(t))
	if err := other.Atomically(ctx, func(tx store.Tx) error {
		_, err := deps.UpdateIn(ctx, tx, d)
		return err
	}); !errors.Is(err, sqlite.ErrForeignTx) {
		t.Errorf("UpdateIn in another database's transaction = %v, want ErrForeignTx", err)
	}
	missing := d
	missing.Metadata.ID = "no-such-deployment"
	if err := db.Atomically(ctx, func(tx store.Tx) error {
		_, err := deps.UpdateIn(ctx, tx, missing)
		return err
	}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("UpdateIn of a missing resource = %v, want ErrNotFound", err)
	}
}

// An undeploy leaves a Ready record as it was, and a failed one keeps its
// failure: it's superseded, its outcome still failed.
func TestDelete_UndeployKeepsReadyAndFailedOutcomes(t *testing.T) {
	sdb := openMigrated(t)
	ctx := context.Background()
	db, deliveries := sqlite.NewDB(sdb), sqlite.NewDeliveries(sdb)
	deps := sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](sdb, resource.KindDeployment)
	t0 := time.Now().Add(-time.Hour).UTC().Truncate(time.Millisecond)
	mk := func(name string) string {
		d, err := deps.Create(ctx, resource.Deployment{Metadata: resource.Metadata{Name: name}, Spec: resource.DeploymentSpec{Component: "c-" + name}})
		if err != nil {
			t.Fatal(err)
		}
		return d.Metadata.ID
	}
	ready, failed := mk("ready"), mk("failed")
	r := openDelivery(t, db, deliveries, deliveryRecord(ready, t0))
	r.ReadyAt = t0.Add(time.Minute)
	if err := deliveries.Advance(ctx, r.Record); err != nil {
		t.Fatal(err)
	}
	f := openDelivery(t, db, deliveries, deliveryRecord(failed, t0))
	f.FailedAt = t0.Add(time.Minute)
	if err := deliveries.Advance(ctx, f.Record); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{ready, failed} {
		if err := deps.Delete(store.WithApproval(ctx, intent(resource.Scope{Kind: resource.KindDeployment, ID: id}, false)), id, false); err != nil {
			t.Fatal(err)
		}
	}
	rs, _ := deliveries.Of(ctx, ready)
	if len(rs) != 1 || !rs[0].SupersededAt.IsZero() || rs[0].Outcome() != delivery.OutcomeReady {
		t.Errorf("the Ready record after the undeploy = %+v, want untouched", rs)
	}
	fs, _ := deliveries.Of(ctx, failed)
	if len(fs) != 1 || fs[0].SupersedeCause != delivery.CauseUndeploy || fs[0].Outcome() != delivery.OutcomeFailed {
		t.Errorf("the failed record after the undeploy = %+v (outcome %s), want superseded by the undeploy, still failed", fs, fs[0].Outcome())
	}
}
