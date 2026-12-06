package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Three simulated days through the real collector: every Deployment gets
// a holder snapshot, hourly rows for each hour, 20 deploys a day recorded,
// used hours filled; the size report reads them back.
func TestYear_ThreeDays(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "s.db")
	db, err := sqlite.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	w, err := seed(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Deployments) != 50 || len(w.Applications) != 5 {
		t.Fatalf("world: %d Deployments, %d Applications", len(w.Deployments), len(w.Applications))
	}

	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	res, err := runYear(ctx, db, w, start, start.Add(72*time.Hour), 1)
	if err != nil {
		t.Fatal(err)
	}
	if res.Ticks != 3*288+1 || res.Deploys != 3*deploysPerDay {
		t.Errorf("ticks %d, deploys %d", res.Ticks, res.Deploys)
	}
	size, err := measure(ctx, db, path)
	if err != nil {
		t.Fatal(err)
	}
	if size.Tables["delivery"] != int64(res.Deploys) || size.Tables["cost_holder"] != 50 {
		t.Errorf("tables = %v", size.Tables)
	}
	// 72 closed hours × (50 Deployments + platform, unattributed, idle,
	// non-allocatable on node a; idle, non-allocatable on node b).
	if got := size.Tables["cost_hour"]; got < 72*50 {
		t.Errorf("cost_hour = %d, want at least %d", got, 72*50)
	}
	var used int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM cost_hour WHERE cpu_used > 0`).Scan(&used); err != nil {
		t.Fatalf("read used: %v", err)
	}
	if used == 0 {
		t.Error("no used hours filled")
	}
	if size.FileBytes == 0 || size.LiveBytes == 0 || size.VacuumedBytes == 0 {
		t.Errorf("size = %+v", size)
	}
}

func TestMedian(t *testing.T) {
	if m := median([]time.Duration{3, 1, 2}); m != 2 {
		t.Errorf("odd: %v", m)
	}
	if m := median([]time.Duration{4, 1, 3, 2}); m != 2 {
		t.Errorf("even: %v", m)
	}
	if median(nil) != 0 {
		t.Error("empty")
	}
}
