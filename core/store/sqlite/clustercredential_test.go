package sqlite_test

import (
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// One row for each certificate, however often serendipd starts with it.
func TestRecordClusterCredential(t *testing.T) {
	db := openMigrated(t)
	ctx := audit.WithActor(t.Context(), "system:cluster-identity")
	at := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	for _, fp := range []string{"aa", "aa", "bb", "bb", "aa"} {
		if err := sqlite.RecordClusterCredential(ctx, db, fp, at, at.AddDate(1, 0, 0)); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := sqlite.AuditRowsFor(ctx, db, string(audit.KindClusterCredential), "platform", time.Time{}, time.Time{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("%d rows, want 3", len(rows))
	}
	if got, want := string(rows[1].After), `{"certificate":"bb","validFrom":"2026-12-28T00:00:00Z","validUntil":"2027-12-28T00:00:00Z"}`; got != want {
		t.Errorf("after = %s, want %s", got, want)
	}
	if rows[0].Before != nil || string(rows[1].Before) != string(rows[0].After) || rows[1].Actor != "system:cluster-identity" {
		t.Errorf("rows = %+v", rows[:2])
	}
}

// Each time the page is given its look is a row, the same look too.
func TestRecordSignInPage(t *testing.T) {
	db := openMigrated(t)
	ctx := audit.WithActor(t.Context(), "serendipd")
	for range 2 {
		if err := sqlite.RecordSignInPage(ctx, db, "abc"); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := sqlite.AuditRowsFor(ctx, db, string(audit.KindSignInPage), "platform", time.Time{}, time.Time{}, 0)
	if err != nil || len(rows) != 2 || string(rows[1].After) != `{"design":"abc"}` || string(rows[1].Before) != string(rows[0].After) {
		t.Errorf("rows = %+v, %v", rows, err)
	}
}

// Before and after each have a row, which holds no secret. Trying again and
// again doesn't fill Activity.
func TestRecordIdentityCredential(t *testing.T) {
	db := openMigrated(t)
	ctx := audit.WithActor(t.Context(), "serendipd")
	for _, done := range []bool{false, false, false, true} {
		if err := sqlite.RecordIdentityCredential(ctx, db, "its-secret", done); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := sqlite.AuditRowsFor(ctx, db, string(audit.KindIdentityCredential), "platform", time.Time{}, time.Time{}, 0)
	if err != nil || len(rows) != 2 || string(rows[0].After) != `{"secret":"its-secret","state":"being made"}` || string(rows[1].After) != `{"secret":"its-secret","state":"made"}` {
		t.Errorf("rows = %+v, %v", rows, err)
	}
}

// Before and after each have a row, trying again and again doesn't fill
// Activity, and no row says that the one before it was undone.
func TestRecordIdentitySetup(t *testing.T) {
	db := openMigrated(t)
	ctx := audit.WithActor(t.Context(), "serendipd")
	for _, r := range []struct {
		what string
		done bool
	}{{"a", false}, {"a", false}, {"a", true}, {"a", false}, {"a", true}, {"b", false}, {"b", true}} {
		if err := sqlite.RecordIdentitySetup(ctx, db, r.what, r.done); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := sqlite.AuditRowsFor(ctx, db, string(audit.KindIdentitySetup), "platform", time.Time{}, time.Time{}, 0)
	if err != nil || len(rows) != 6 || string(rows[5].After) != `{"state":"changed","what":"b"}` {
		t.Fatalf("rows = %+v, %v", rows, err)
	}
	for _, r := range rows {
		if r.Before != nil {
			t.Errorf("before = %s, want none", r.Before)
		}
	}
}
