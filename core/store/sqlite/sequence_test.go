package sqlite_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/core/store/storetest"
)

// Incident numbers (spec 028 plan decision 6, criterion 12): unique,
// never reused after a failed create, a delete, or a restart.
func TestNextSequence_NeverReused(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "seq.db")
	db, err := sqlite.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	incidents := sqlite.NewStore[resource.IncidentSpec, resource.IncidentStatus](db, resource.KindIncident).
		SetResourceUniqueKey(resource.IncidentNumberKey)
	create := func(n int64) (resource.Incident, error) {
		return incidents.Create(ctx, resource.Incident{
			Metadata: resource.Metadata{Name: resource.IncidentName(n)},
			Spec:     resource.IncidentSpec{Title: "t", Severity: resource.IncidentLow, Status: resource.IncidentNew},
			Status:   resource.IncidentStatus{Number: n},
		})
	}
	next := func() int64 {
		t.Helper()
		n, err := sqlite.NextSequence(ctx, db, "incident")
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	if n := next(); n != 1 {
		t.Fatalf("first number = %d, want 1", n)
	}
	first, err := create(1)
	if err != nil {
		t.Fatal(err)
	}
	// A number taken by a create that then fails isn't handed out again.
	if n := next(); n != 2 {
		t.Fatalf("second = %d, want 2", n)
	}
	if _, err := create(1); !errors.Is(err, store.ErrDuplicate) {
		t.Fatalf("a second INC-1: %v, want ErrDuplicate", err)
	}
	// Deleting the highest doesn't free its number.
	if err := incidents.Delete(storetest.Approved(ctx, resource.KindIncident, first.Metadata.ID, false), first.Metadata.ID, false); err != nil {
		t.Fatal(err)
	}
	if n := next(); n != 3 {
		t.Fatalf("after a delete = %d, want 3", n)
	}
	// Other sequences are separate.
	if n, err := sqlite.NextSequence(ctx, db, "other"); err != nil || n != 1 {
		t.Fatalf("another sequence = %d, %v; want 1", n, err)
	}
	if _, err := sqlite.NextSequence(ctx, db, ""); err == nil {
		t.Error("a nameless sequence")
	}
	// After a restart it carries on.
	db.Close()
	db, err = sqlite.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	if n := next(); n != 4 {
		t.Fatalf("after a restart = %d, want 4", n)
	}
}

// The timeline's read (plan decision 4): one resource's rows in a window,
// oldest first, through the new index.
func TestAuditRowsFor(t *testing.T) {
	ctx := context.Background()
	orgs, db := newTestStoreAndDB(t)
	o, err := orgs.Create(ctx, resource.Organization{Metadata: resource.Metadata{Name: "acme"}})
	if err != nil {
		t.Fatal(err)
	}
	// Windows' clock is coarse: keep the create and the updates clear of
	// the boundary on both sides.
	time.Sleep(20 * time.Millisecond)
	mid := time.Now().UTC()
	time.Sleep(20 * time.Millisecond)
	for i := 0; i < 3; i++ {
		got, err := orgs.Get(ctx, o.Metadata.ID)
		if err != nil {
			t.Fatal(err)
		}
		got.Metadata.Labels = map[string]string{"n": string(rune('a' + i))}
		if _, err := orgs.Update(ctx, got); err != nil {
			t.Fatal(err)
		}
	}
	other, err := orgs.Create(ctx, resource.Organization{Metadata: resource.Metadata{Name: "other"}})
	if err != nil {
		t.Fatal(err)
	}

	all, err := sqlite.AuditRowsFor(ctx, db, string(resource.KindOrganization), o.Metadata.ID, time.Time{}, time.Time{}, 0)
	if err != nil || len(all) != 4 {
		t.Fatalf("all rows = %d, %v; want 4 (the create and 3 updates)", len(all), err)
	}
	if all[0].Before != nil || all[0].After == nil || all[1].Before == nil {
		t.Error("the create first, with no before; then updates with both")
	}
	for i := 1; i < len(all); i++ {
		if all[i].At.Before(all[i-1].At) {
			t.Errorf("rows out of order at %d", i)
		}
	}
	since, err := sqlite.AuditRowsFor(ctx, db, string(resource.KindOrganization), o.Metadata.ID, mid, time.Time{}, 0)
	if err != nil || len(since) != 3 {
		t.Fatalf("rows since the create = %d, %v; want 3", len(since), err)
	}
	limited, err := sqlite.AuditRowsFor(ctx, db, string(resource.KindOrganization), o.Metadata.ID, time.Time{}, mid, 10)
	if err != nil || len(limited) != 1 {
		t.Fatalf("rows before mid = %d, %v; want the create only", len(limited), err)
	}
	if rows, _ := sqlite.AuditRowsFor(ctx, db, string(resource.KindOrganization), other.Metadata.ID, time.Time{}, time.Time{}, 0); len(rows) != 1 {
		t.Errorf("the other resource's rows = %d, want 1", len(rows))
	}
	var plan string
	if err := db.QueryRow(`EXPLAIN QUERY PLAN SELECT id FROM audit_log WHERE kind = 'x' AND resource_id = 'y' AND at >= 'z'`).Scan(new(int), new(int), new(int), &plan); err != nil {
		t.Fatal(err)
	}
	if want := "idx_audit_log_resource_at"; !contains(plan, want) {
		t.Errorf("query plan %q, want it to use %s", plan, want)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// The audit row's cause (spec 029 plan decision 10, migration 0012):
// written from audit.WithCause and read back; empty without one.
func TestAuditRowsFor_Cause(t *testing.T) {
	ctx := context.Background()
	orgs, db := newTestStoreAndDB(t)
	cause := "investigation:inv-1/recommendation:rec-1"
	o, err := orgs.Create(audit.WithCause(ctx, cause), resource.Organization{Metadata: resource.Metadata{Name: "acme"}})
	if err != nil {
		t.Fatal(err)
	}
	o.Metadata.Labels = map[string]string{"x": "y"}
	if _, err := orgs.Update(ctx, o); err != nil {
		t.Fatal(err)
	}
	rows, err := sqlite.AuditRowsFor(ctx, db, string(resource.KindOrganization), o.Metadata.ID, time.Time{}, time.Time{}, 0)
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows = %d, %v; want 2", len(rows), err)
	}
	if rows[0].Cause != cause || rows[1].Cause != "" {
		t.Errorf("causes = %q, %q; want %q, then none", rows[0].Cause, rows[1].Cause, cause)
	}
}
