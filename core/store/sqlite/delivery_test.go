package sqlite_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/delivery"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

func deliveryRecord(dep string, at time.Time) store.DeliveryRecord {
	return store.DeliveryRecord{
		Record: delivery.Record{Deployment: dep, Component: "c-" + dep, Environment: "e1", RequestedAt: at},
		Via:    delivery.ViaWrite, ApplicationID: "a1", ProjectID: "p1", DeploymentVersion: 3,
	}
}

// open opens r in its own transaction.
func openDelivery(t *testing.T, db *sqlite.DB, d *sqlite.Deliveries, r store.DeliveryRecord) store.DeliveryRecord {
	t.Helper()
	var out store.DeliveryRecord
	if err := db.Atomically(context.Background(), func(tx store.Tx) error {
		var err error
		out, err = d.OpenIn(context.Background(), tx, r)
		return err
	}); err != nil {
		t.Fatalf("OpenIn: %v", err)
	}
	return out
}

// Plan decision 13: opening a record supersedes the Deployment's earlier
// unsettled ones; a failed one keeps its failure, a Ready one is left.
func TestDeliveries_OpenSupersedesUnsettled(t *testing.T) {
	sdb := openMigrated(t)
	db, d := sqlite.NewDB(sdb), sqlite.NewDeliveries(sdb)
	ctx := context.Background()
	at := t0

	ready := openDelivery(t, db, d, deliveryRecord("dep-1", at))
	ready.ReadyAt = at.Add(time.Minute)
	if err := d.Advance(ctx, ready.Record); err != nil {
		t.Fatal(err)
	}
	failed := openDelivery(t, db, d, deliveryRecord("dep-1", at.Add(10*time.Minute)))
	failed.FailedAt = at.Add(11 * time.Minute)
	if err := d.Advance(ctx, failed.Record); err != nil {
		t.Fatal(err)
	}
	other := openDelivery(t, db, d, deliveryRecord("dep-2", at.Add(12*time.Minute)))
	latest := openDelivery(t, db, d, deliveryRecord("dep-1", at.Add(20*time.Minute)))

	recs, err := d.Of(ctx, "dep-1")
	if err != nil || len(recs) != 3 {
		t.Fatalf("Of = %d, %v; want 3", len(recs), err)
	}
	if r := recs[0]; r.ID != ready.ID || !r.SupersededAt.IsZero() || r.Outcome() != delivery.OutcomeReady {
		t.Errorf("the Ready record = %+v; want it untouched", r)
	}
	if r := recs[1]; r.ID != failed.ID || !r.SupersededAt.Equal(latest.RequestedAt) || r.Outcome() != delivery.OutcomeFailed {
		t.Errorf("the failed record = %+v; want failed, superseded at %v", r, latest.RequestedAt)
	}
	if r := recs[2]; r.ID != latest.ID || r.Source != delivery.SourceLive || r.Via != delivery.ViaWrite ||
		r.DeploymentVersion != 3 || r.ProjectID != "p1" || !r.Open() {
		t.Errorf("the new record = %+v", r)
	}
	if recs, _ := d.Of(ctx, "dep-2"); len(recs) != 1 || recs[0].ID != other.ID || !recs[0].SupersededAt.IsZero() {
		t.Errorf("another Deployment's record changed: %+v", recs)
	}
}

// Undeploy supersedes with its cause; a failed write leaves no record.
func TestDeliveries_UndeployAndFailedWrite(t *testing.T) {
	sdb := openMigrated(t)
	db, d := sqlite.NewDB(sdb), sqlite.NewDeliveries(sdb)
	ctx := context.Background()

	openDelivery(t, db, d, deliveryRecord("dep-1", t0))
	if err := db.Atomically(ctx, func(tx store.Tx) error {
		n, err := d.SupersedeIn(ctx, tx, "dep-1", t0.Add(time.Minute), delivery.CauseUndeploy)
		if err == nil && n != 1 {
			t.Errorf("SupersedeIn marked %d, want 1", n)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	recs, _ := d.Of(ctx, "dep-1")
	if len(recs) != 1 || recs[0].SupersedeCause != delivery.CauseUndeploy || recs[0].Outcome() != delivery.OutcomeSuperseded {
		t.Errorf("after undeploy = %+v", recs)
	}

	boom := errors.New("the Deployment write failed")
	err := db.Atomically(ctx, func(tx store.Tx) error {
		if _, err := d.OpenIn(ctx, tx, deliveryRecord("dep-3", t0)); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("Atomically = %v", err)
	}
	if recs, _ := d.Of(ctx, "dep-3"); len(recs) != 0 {
		t.Errorf("a failed write left %d records", len(recs))
	}
	if _, err := d.OpenIn(ctx, &sqlite.Tx{}, deliveryRecord("dep-4", t0)); !errors.Is(err, sqlite.ErrForeignTx) {
		t.Errorf("OpenIn outside a transaction = %v, want ErrForeignTx", err)
	}
}

// Advance sets each field once, and never undoes a supersede.
func TestDeliveries_AdvanceSetsOnce(t *testing.T) {
	sdb := openMigrated(t)
	db, d := sqlite.NewDB(sdb), sqlite.NewDeliveries(sdb)
	ctx := context.Background()

	r := openDelivery(t, db, d, deliveryRecord("dep-1", t0))
	first := r.Record
	first.Kind, first.Release, first.Build = delivery.KindNewRelease, "rel-1", "b-1"
	first.CommittedAt = t0.Add(-time.Hour)
	first.DeadlineAt = t0.Add(15 * time.Minute)
	if err := d.Advance(ctx, first); err != nil {
		t.Fatal(err)
	}
	// A racing supersede, then a pass from a stale copy.
	openDelivery(t, db, d, deliveryRecord("dep-1", t0.Add(20*time.Minute)))
	stale := first
	stale.Kind, stale.Release = delivery.KindRollback, "rel-0"
	stale.DeadlineAt = t0.Add(99 * time.Minute)
	stale.ReadyAt = t0.Add(25 * time.Minute)
	if err := d.Advance(ctx, stale); err != nil {
		t.Fatal(err)
	}
	recs, _ := d.Of(ctx, "dep-1")
	got := recs[0]
	if got.Kind != delivery.KindNewRelease || got.Release != "rel-1" || got.Build != "b-1" ||
		!got.CommittedAt.Equal(t0.Add(-time.Hour)) || !got.DeadlineAt.Equal(t0.Add(15*time.Minute)) {
		t.Errorf("set-once fields changed: %+v", got)
	}
	// A Ready seen after the supersede isn't this deploy's (T017).
	if !got.ReadyAt.IsZero() || !got.SupersededAt.Equal(t0.Add(20*time.Minute)) {
		t.Errorf("readyAt %v, supersededAt %v; want no Ready after the supersede", got.ReadyAt, got.SupersededAt)
	}
	// One reached before it is.
	stale.ReadyAt = t0.Add(19 * time.Minute)
	if err := d.Advance(ctx, stale); err != nil {
		t.Fatal(err)
	}
	recs, _ = d.Of(ctx, "dep-1")
	if got := recs[0]; !got.ReadyAt.Equal(t0.Add(19*time.Minute)) || !got.SupersededAt.Equal(t0.Add(20*time.Minute)) {
		t.Errorf("readyAt %v, supersededAt %v; want Ready at 19m", got.ReadyAt, got.SupersededAt)
	}
	if err := d.Advance(ctx, delivery.Record{ID: "missing"}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Advance(missing) = %v, want ErrNotFound", err)
	}
}

// List filters in SQL by period and scope; Purge deletes the oldest.
func TestDeliveries_ListAndPurge(t *testing.T) {
	sdb := openMigrated(t)
	db, d := sqlite.NewDB(sdb), sqlite.NewDeliveries(sdb)
	ctx := context.Background()

	for i := range 5 {
		r := deliveryRecord("dep-1", t0.Add(time.Duration(i)*time.Hour))
		if i%2 == 1 {
			r.ProjectID, r.Deployment = "p2", "dep-2"
		}
		openDelivery(t, db, d, r)
	}
	if got, err := d.List(ctx, store.DeliveryQuery{From: t0.Add(time.Hour), To: t0.Add(4 * time.Hour)}); err != nil || len(got) != 3 {
		t.Errorf("List(period) = %d, %v; want 3", len(got), err)
	}
	got, err := d.List(ctx, store.DeliveryQuery{From: t0, ProjectID: "p2"})
	if err != nil || len(got) != 2 || got[0].ProjectID != "p2" || !got[0].RequestedAt.Before(got[1].RequestedAt) {
		t.Errorf("List(p2) = %+v, %v", got, err)
	}
	if n, err := d.Purge(ctx, t0.Add(3*time.Hour), 2); err != nil || n != 2 {
		t.Errorf("Purge(limit 2) = %d, %v", n, err)
	}
	if n, err := d.Purge(ctx, t0.Add(3*time.Hour), 10); err != nil || n != 1 {
		t.Errorf("Purge = %d, %v; want 1", n, err)
	}
	if left, _ := d.List(ctx, store.DeliveryQuery{}); len(left) != 2 {
		t.Errorf("left %d records, want 2", len(left))
	}
}

// T021: Limit reads the earliest records only; 0 reads them all.
func TestDeliveries_ListLimit(t *testing.T) {
	sdb := openMigrated(t)
	db, d := sqlite.NewDB(sdb), sqlite.NewDeliveries(sdb)
	ctx := context.Background()
	for i := range 4 {
		openDelivery(t, db, d, deliveryRecord(fmt.Sprintf("dep-%d", i), t0.Add(time.Duration(3-i)*time.Hour)))
	}
	got, err := d.List(ctx, store.DeliveryQuery{From: t0, Limit: 2})
	if err != nil || len(got) != 2 || got[0].Deployment != "dep-3" || got[1].Deployment != "dep-2" {
		t.Fatalf("List(limit 2) = %+v, %v; want dep-3, dep-2", got, err)
	}
	if all, err := d.List(ctx, store.DeliveryQuery{From: t0}); err != nil || len(all) != 4 {
		t.Fatalf("List(no limit) = %d, %v", len(all), err)
	}
}
