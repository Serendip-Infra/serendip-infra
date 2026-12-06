package sqlite_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

func openMigrated(t *testing.T) *sql.DB {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "costs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	return db
}

// t0 is an hour's start, 2026-12-01 10:00 UTC.
var t0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

func hourOf(t time.Time) int64 { return t.Unix() / 3600 }

var nodeA = store.CostNodeRef{UID: "uid-a", Name: "node-a"}

// intervalA is node A's amounts: 4 cores, 3 allocatable, one Deployment
// requesting 1 core and 1 GiB with a 10 GiB claim, and the idle and
// non-allocatable lines.
func intervalA() store.CostNodeInterval {
	return store.CostNodeInterval{
		CostNodeRef: nodeA,
		Capacity:    cost.Quantities{CPUMilli: 4000, MemoryBytes: 8 << 30},
		Allocatable: cost.Quantities{CPUMilli: 3000, MemoryBytes: 7 << 30},
		Lines: []store.CostLine{
			{Holder: "dep-1", Requests: cost.Quantities{CPUMilli: 1000, MemoryBytes: 1 << 30, StorageBytes: 10 << 30},
				Shares: cost.Quantities{CPUMilli: 1000, MemoryBytes: 1 << 30}},
			{Holder: cost.HolderIdle, Shares: cost.Quantities{CPUMilli: 2000, MemoryBytes: 6 << 30}},
			{Holder: cost.HolderNonAllocatable, Shares: cost.Quantities{CPUMilli: 1000, MemoryBytes: 1 << 30}},
			{Holder: "dep-empty"}, // nothing requested: no row
		},
	}
}

func sampleA(from, at time.Time) store.CostSample {
	return store.CostSample{
		From: from, At: at,
		Nodes: []store.CostNodeInterval{intervalA()},
		Seen:  []store.CostNodeRef{nodeA},
		Last:  []byte(`{"at":"` + at.Format(time.RFC3339) + `"}`),
		Holders: []store.CostHolder{{
			DeploymentID: "dep-1", ComponentID: "c1", ComponentName: "web", ApplicationID: "a1",
			ApplicationName: "shop", EnvironmentID: "e1", EnvironmentName: "dev", ProjectID: "p1", ProjectName: "retail",
		}},
	}
}

// cpuReq reads dep-1's CPU request seconds per hour.
func cpuReq(t *testing.T, db *sql.DB) map[int64]int64 {
	t.Helper()
	rows, err := db.Query(`SELECT hour, cpu_req FROM cost_hour WHERE holder = 'dep-1' ORDER BY hour`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[int64]int64{}
	for rows.Next() {
		var h, v int64
		if err := rows.Scan(&h, &v); err != nil {
			t.Fatal(err)
		}
		out[h] = v
	}
	return out
}

func apply(t *testing.T, c *sqlite.Costs, s store.CostSample) store.CostApplied {
	t.Helper()
	got, err := c.ApplySample(context.Background(), s)
	if err != nil {
		t.Fatalf("ApplySample: %v", err)
	}
	return got
}

// Criterion 15: the same interval twice changes nothing; a partly
// overlapping one applies only its new part.
func TestApplySample_AppliesOnlyTheUnappliedPart(t *testing.T) {
	db := openMigrated(t)
	c := sqlite.NewCosts(db)
	h := hourOf(t0)

	if got := apply(t, c, sampleA(t0, t0.Add(5*time.Minute))); got.Seconds[nodeA.UID] != 300 {
		t.Fatalf("first apply = %d s, want 300", got.Seconds[nodeA.UID])
	}
	if got := apply(t, c, sampleA(t0, t0.Add(5*time.Minute))); got.Seconds[nodeA.UID] != 0 {
		t.Fatalf("replay = %d s, want 0", got.Seconds[nodeA.UID])
	}
	if got := cpuReq(t, db); got[h] != 1000*300 {
		t.Fatalf("after replay cpu_req = %d, want %d", got[h], 1000*300)
	}
	// [10:02:30, 10:10): only [10:05, 10:10) is new.
	if got := apply(t, c, sampleA(t0.Add(150*time.Second), t0.Add(10*time.Minute))); got.Seconds[nodeA.UID] != 300 {
		t.Fatalf("overlapping apply = %d s, want 300", got.Seconds[nodeA.UID])
	}
	if got := cpuReq(t, db); got[h] != 1000*600 {
		t.Fatalf("cpu_req = %d, want %d", got[h], 1000*600)
	}
	// Every line, the node row and the claim add up per second.
	var idle, nonAlloc, sto, capCPU, covered int64
	q := func(query string, dst *int64) {
		t.Helper()
		if err := db.QueryRow(query, h).Scan(dst); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	q(`SELECT cpu_rec FROM cost_hour WHERE hour = ? AND holder = 'idle'`, &idle)
	q(`SELECT cpu_rec FROM cost_hour WHERE hour = ? AND holder = 'nonallocatable'`, &nonAlloc)
	q(`SELECT sto_claim FROM cost_hour WHERE hour = ? AND holder = 'dep-1'`, &sto)
	q(`SELECT capacity_cpu FROM cost_hour_node WHERE hour = ?`, &capCPU)
	q(`SELECT covered_s FROM cost_hour_node WHERE hour = ?`, &covered)
	if idle != 2000*600 || nonAlloc != 1000*600 || sto != (10<<30)*600 || capCPU != 4000*600 || covered != 600 {
		t.Errorf("idle %d, nonalloc %d, storage %d, capacity %d, covered %d", idle, nonAlloc, sto, capCPU, covered)
	}
	if capCPU != 1000*600+idle+nonAlloc {
		t.Errorf("capacity %d != shares + idle + non-allocatable", capCPU)
	}
	var empty int
	q2 := `SELECT COUNT(*) FROM cost_hour WHERE holder = 'dep-empty'`
	if err := db.QueryRow(q2).Scan(&empty); err != nil || empty != 0 {
		t.Errorf("a holder with nothing requested has %d rows (%v), want 0", empty, err)
	}
}

// Plan decision 8: an interval is split at hour edges, and the first
// sample past an hour's end closes it for a node it saw.
func TestApplySample_SplitsAtHourEdgesAndCloses(t *testing.T) {
	db := openMigrated(t)
	c := sqlite.NewCosts(db)
	h := hourOf(t0)

	apply(t, c, sampleA(t0.Add(50*time.Minute), t0.Add(55*time.Minute)))
	got := apply(t, c, sampleA(t0.Add(55*time.Minute), t0.Add(65*time.Minute)))
	if want := map[int64]int64{h: 1000 * 600, h + 1: 1000 * 300}; !reflect.DeepEqual(cpuReq(t, db), want) {
		t.Errorf("cpu_req = %v, want %v", cpuReq(t, db), want)
	}
	if want := []store.CostHourKey{{Hour: h, NodeUID: nodeA.UID}}; !reflect.DeepEqual(got.Closed, want) {
		t.Errorf("closed = %v, want %v", got.Closed, want)
	}
	rows, err := c.NodeRows(context.Background(), store.CostQuery{From: h, To: h + 2})
	if err != nil || len(rows) != 2 || !rows[0].Closed || rows[1].Closed || rows[0].CoveredSeconds != 600 {
		t.Errorf("node rows = %+v, %v; want hour %d closed with 600 s, hour %d open", rows, err, h, h+1)
	}
}

// A node no longer sampled has its hour closed 10 minutes after the hour.
func TestApplySample_ClosesAGoneNodesHourLater(t *testing.T) {
	db := openMigrated(t)
	c := sqlite.NewCosts(db)
	apply(t, c, sampleA(t0.Add(50*time.Minute), t0.Add(55*time.Minute)))

	gone := func(at time.Time) store.CostApplied {
		return apply(t, c, store.CostSample{At: at, Last: []byte(`{}`)})
	}
	if got := gone(t0.Add(65 * time.Minute)); len(got.Closed) != 0 {
		t.Errorf("closed at 11:05 = %v, want none", got.Closed)
	}
	if got := gone(t0.Add(70 * time.Minute)); len(got.Closed) != 1 {
		t.Errorf("closed at 11:10 = %v, want hour 10", got.Closed)
	}
}

// Criterion 13 (T009 carried): a claim bound to no node is kept, as
// storage on CostNoNode, applied once, with no node checkpoint, and never
// listed as a node.
func TestApplySample_ClaimWithNoNode(t *testing.T) {
	db := openMigrated(t)
	c := sqlite.NewCosts(db)
	h := hourOf(t0)
	s := sampleA(t0, t0.Add(5*time.Minute))
	s.Nodes = append(s.Nodes, store.CostNodeInterval{
		CostNodeRef: store.CostNodeRef{UID: store.CostNoNode},
		Lines:       []store.CostLine{{Holder: "dep-1", Requests: cost.Quantities{StorageBytes: 5 << 30}}},
	})
	if got := apply(t, c, s); got.Seconds[store.CostNoNode] != 300 {
		t.Fatalf("applied %d s to no node, want 300", got.Seconds[store.CostNoNode])
	}
	if got := apply(t, c, s); got.Seconds[store.CostNoNode] != 0 {
		t.Fatalf("replay applied %d s to no node, want 0", got.Seconds[store.CostNoNode])
	}
	var sto int64
	if err := db.QueryRow(`SELECT sto_claim FROM cost_hour WHERE hour = ? AND node_uid = ? AND holder = 'dep-1'`,
		h, store.CostNoNode).Scan(&sto); err != nil || sto != (5<<30)*300 {
		t.Errorf("no-node storage = %d (%v), want %d", sto, err, int64(5<<30)*300)
	}
	var checkpoints int
	if err := db.QueryRow(`SELECT COUNT(*) FROM cost_hour_node WHERE node_uid = ?`, store.CostNoNode).Scan(&checkpoints); err != nil || checkpoints != 0 {
		t.Errorf("no-node checkpoints = %d (%v), want 0", checkpoints, err)
	}
	nodes, err := c.Nodes(context.Background())
	if err != nil || len(nodes) != 1 || nodes[0].UID != nodeA.UID {
		t.Errorf("nodes = %+v, %v; want node A only", nodes, err)
	}
}

// Plan decision 10: a wall clock that went back applies nothing.
func TestApplySample_BackwardsClockAppliesNothing(t *testing.T) {
	db := openMigrated(t)
	c := sqlite.NewCosts(db)
	apply(t, c, sampleA(t0, t0.Add(10*time.Minute)))
	if got := apply(t, c, sampleA(t0.Add(-5*time.Minute), t0.Add(5*time.Minute))); got.Seconds[nodeA.UID] != 0 {
		t.Errorf("applied %d s after the clock went back, want 0", got.Seconds[nodeA.UID])
	}
	nodes, err := c.Nodes(context.Background())
	if err != nil || len(nodes) != 1 || !nodes[0].AppliedTo.Equal(t0.Add(10*time.Minute)) ||
		!nodes[0].FirstSeen.Equal(t0) {
		t.Errorf("nodes = %+v, %v", nodes, err)
	}
}

// Criterion 15: a failure injected mid-transaction leaves nothing
// applied, and a retry applies it once.
func TestApplySample_FailureLeavesNothingAndRetryAppliesOnce(t *testing.T) {
	for _, step := range []string{"applied", "progress", "last", "holders"} {
		t.Run(step, func(t *testing.T) {
			db := openMigrated(t)
			c := sqlite.NewCosts(db)
			ctx := context.Background()
			boom := errors.New("injected")
			restore := sqlite.SetCostStepHook(func(s string) error {
				if s == step {
					return boom
				}
				return nil
			})
			_, err := c.ApplySample(ctx, sampleA(t0, t0.Add(5*time.Minute)))
			restore()
			if !errors.Is(err, boom) {
				t.Fatalf("ApplySample = %v, want the injected error", err)
			}
			for _, table := range []string{"cost_hour", "cost_hour_node", "cost_node_progress", "cost_sample_last", "cost_holder"} {
				if n := countRows(t, db, table); n != 0 {
					t.Errorf("%s has %d rows after the failure, want 0", table, n)
				}
			}
			apply(t, c, sampleA(t0, t0.Add(5*time.Minute)))
			apply(t, c, sampleA(t0, t0.Add(5*time.Minute)))
			if got := cpuReq(t, db); got[hourOf(t0)] != 1000*300 {
				t.Errorf("after the retry cpu_req = %d, want %d", got[hourOf(t0)], 1000*300)
			}
			last, ok, err := c.LastSample(ctx)
			if err != nil || !ok || !last.At.Equal(t0.Add(5*time.Minute)) {
				t.Errorf("last sample = %+v, %v, %v", last, ok, err)
			}
		})
	}
}

// Plan decisions 3 and 12: each row reads the snapshot valid then, and a
// scope filter in SQL leaves out other scopes and the reserved lines.
func TestCostRows_SnapshotsAndScope(t *testing.T) {
	db := openMigrated(t)
	c := sqlite.NewCosts(db)
	ctx := context.Background()
	h := hourOf(t0)

	apply(t, c, sampleA(time.Time{}, t0)) // first sight: the snapshot holds from 0
	apply(t, c, sampleA(t0, t0.Add(5*time.Minute)))
	renamed := sampleA(t0.Add(55*time.Minute), t0.Add(65*time.Minute))
	renamed.Holders[0].ComponentName = "web2"
	apply(t, c, sampleA(t0.Add(5*time.Minute), t0.Add(55*time.Minute)))
	apply(t, c, renamed) // the rename is valid from hour 11
	again := sampleA(t0.Add(65*time.Minute), t0.Add(70*time.Minute))
	again.Holders[0].ComponentName = "web3" // a second change in hour 11 replaces it
	apply(t, c, again)

	all, err := c.Rows(ctx, store.CostQuery{From: h, To: h + 2})
	if err != nil {
		t.Fatal(err)
	}
	names := map[int64]string{}
	lines := 0
	for _, r := range all {
		if r.Snapshot != nil {
			names[r.Period] = r.Snapshot.ComponentName
		} else {
			lines++
		}
	}
	if want := map[int64]string{h: "web", h + 1: "web3"}; !reflect.DeepEqual(names, want) {
		t.Errorf("names = %v, want %v", names, want)
	}
	if lines != 4 {
		t.Errorf("reserved lines = %d, want 4 (idle and non-allocatable, two hours)", lines)
	}
	if n := countRows(t, db, "cost_holder"); n != 2 {
		t.Errorf("cost_holder rows = %d, want 2", n)
	}

	mine, err := c.Rows(ctx, store.CostQuery{From: h, To: h + 2, Filter: store.CostFilter{ProjectID: "p1"}})
	if err != nil || len(mine) != 2 {
		t.Fatalf("project rows = %d, %v; want 2", len(mine), err)
	}
	for _, r := range mine {
		if r.Holder != "dep-1" {
			t.Errorf("project query read %q", r.Holder)
		}
	}
	other, err := c.Rows(ctx, store.CostQuery{From: h, To: h + 2, Filter: store.CostFilter{ProjectID: "p2"}})
	if err != nil || len(other) != 0 {
		t.Errorf("another project's rows = %d, %v; want 0", len(other), err)
	}
}

// Criterion 16: the rollup keeps units and coverage exactly, and running
// it again changes nothing.
func TestRollup_KeepsUnitsAndCoverage(t *testing.T) {
	db := openMigrated(t)
	c := sqlite.NewCosts(db)
	ctx := context.Background()
	day0 := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)

	apply(t, c, sampleA(time.Time{}, day0.Add(3*time.Hour)))
	// Day 0 from 03:00, all of day 1, and 6 hours of day 2, in 10-minute
	// steps with a gap.
	for at := day0.Add(3 * time.Hour); at.Before(day0.Add(54 * time.Hour)); at = at.Add(10 * time.Minute) {
		if at.Equal(day0.Add(20 * time.Hour)) {
			at = at.Add(30 * time.Minute) // uncovered
		}
		apply(t, c, sampleA(at, at.Add(10*time.Minute)))
	}
	// Some hours measured.
	if _, err := db.Exec(`UPDATE cost_hour SET cpu_used = 5, mem_used = 7 WHERE holder = 'dep-1' AND hour % 3 = 0`); err != nil {
		t.Fatal(err)
	}
	type sums struct{ cpuReq, memRec, sto, used, usedN, covered, capCPU int64 }
	hourSums := func(day int64) (s sums) {
		t.Helper()
		if err := db.QueryRow(`SELECT COALESCE(SUM(cpu_req),0), COALESCE(SUM(mem_rec),0), COALESCE(SUM(sto_claim),0),
			COALESCE(SUM(cpu_used),0), COUNT(cpu_used) FROM cost_hour WHERE hour / 24 = ?`, day).
			Scan(&s.cpuReq, &s.memRec, &s.sto, &s.used, &s.usedN); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow(`SELECT COALESCE(SUM(covered_s),0), COALESCE(SUM(capacity_cpu),0) FROM cost_hour_node WHERE hour / 24 = ?`, day).
			Scan(&s.covered, &s.capCPU); err != nil {
			t.Fatal(err)
		}
		return s
	}
	daySums := func(day int64) (s sums) {
		t.Helper()
		if err := db.QueryRow(`SELECT COALESCE(SUM(cpu_req),0), COALESCE(SUM(mem_rec),0), COALESCE(SUM(sto_claim),0),
			COALESCE(SUM(cpu_used),0), COALESCE(SUM(used_n),0) FROM cost_day WHERE day = ?`, day).
			Scan(&s.cpuReq, &s.memRec, &s.sto, &s.used, &s.usedN); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow(`SELECT COALESCE(SUM(covered_s),0), COALESCE(SUM(capacity_cpu),0) FROM cost_day_node WHERE day = ?`, day).
			Scan(&s.covered, &s.capCPU); err != nil {
			t.Fatal(err)
		}
		return s
	}
	d0 := day0.Unix() / 86400
	before := map[int64]sums{d0: hourSums(d0), d0 + 1: hourSums(d0 + 1)}
	if before[d0].covered != 21*3600-1800 || before[d0+1].covered != 86400 {
		t.Fatalf("hour coverage = %d and %d", before[d0].covered, before[d0+1].covered)
	}
	keep := hourSums(d0 + 2)

	n, err := c.Rollup(ctx, day0.Add(50*time.Hour)) // day 2, mid-day: days 0 and 1 roll
	if err != nil || n != 2 {
		t.Fatalf("Rollup = %d, %v; want 2", n, err)
	}
	for d, want := range before {
		if got := daySums(d); got != want {
			t.Errorf("day %d: rolled %+v, hours were %+v", d, got, want)
		}
		if got := hourSums(d); got != (sums{}) {
			t.Errorf("day %d: hours left after the rollup: %+v", d, got)
		}
	}
	if got := hourSums(d0 + 2); got != keep {
		t.Errorf("day 2 hours changed: %+v, want %+v", got, keep)
	}
	n, err = c.Rollup(ctx, day0.Add(50*time.Hour))
	if err != nil || n != 0 {
		t.Errorf("second Rollup = %d, %v; want 0", n, err)
	}
	for d, want := range before {
		if got := daySums(d); got != want {
			t.Errorf("day %d after a re-run: %+v, want %+v", d, got, want)
		}
	}
	rows, err := c.Rows(ctx, store.CostQuery{From: d0, To: d0 + 2, Daily: true, Filter: store.CostFilter{ProjectID: "p1"}})
	if err != nil || len(rows) != 2 || rows[0].Snapshot == nil || rows[0].UsedHours == 0 {
		t.Errorf("daily project rows = %+v, %v", rows, err)
	}
	nodes, err := c.NodeRows(ctx, store.CostQuery{From: d0, To: d0 + 2, Daily: true})
	if err != nil || len(nodes) != 2 || !nodes[0].Closed || nodes[1].CoveredSeconds != 86400 {
		t.Errorf("daily node rows = %+v, %v", nodes, err)
	}

	// Retention: at most limit rows a pass, oldest first.
	if got, err := c.Purge(ctx, day0.Add(24*time.Hour), 2); err != nil || got != 2 {
		t.Errorf("Purge(limit 2) = %d, %v", got, err)
	}
	if got, err := c.Purge(ctx, day0.Add(24*time.Hour), 100); err != nil || got != 2 {
		t.Errorf("Purge = %d, %v; want the rest of day 0 (4 rows in all)", got, err)
	}
	if got := daySums(d0 + 1); got != before[d0+1] {
		t.Errorf("Purge touched day 1: %+v", got)
	}
	// Node rows are never a scope's.
	if _, err := c.NodeRows(ctx, store.CostQuery{From: d0, To: d0 + 2, Daily: true, Filter: store.CostFilter{ProjectID: "p1"}}); !errors.Is(err, sqlite.ErrScopedNodeRows) {
		t.Errorf("scoped NodeRows = %v, want ErrScopedNodeRows", err)
	}
	// Snapshots and progress outlive their rows only until a purge.
	if _, err := db.Exec(`INSERT INTO cost_holder (deployment_id, valid_from, component_id, component_name,
		application_id, application_name, environment_id, environment_name, project_id, project_name)
		VALUES ('dep-gone', 0, '', '', '', '', '', '', '', '')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO cost_node_progress (node_uid, node_name, first_seen, last_seen) VALUES ('uid-gone', 'old', 1, 2)`); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Purge(ctx, day0, 10); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, db, "cost_holder"); n != 1 {
		t.Errorf("cost_holder rows after purge = %d, want dep-1's only", n)
	}
	if n := countRows(t, db, "cost_node_progress"); n != 1 {
		t.Errorf("cost_node_progress rows after purge = %d, want node A's only", n)
	}
}

// A day's node name is the name of its latest hour.
func TestRollup_TakesTheLatestNodeName(t *testing.T) {
	db := openMigrated(t)
	c := sqlite.NewCosts(db)
	ctx := context.Background()
	day0 := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	s := sampleA(day0, day0.Add(time.Hour))
	s.Nodes[0].Name = "zz-old"
	apply(t, c, s)
	s = sampleA(day0.Add(time.Hour), day0.Add(2*time.Hour))
	s.Nodes[0].Name = "aa-new"
	apply(t, c, s)
	if _, err := c.Rollup(ctx, day0.Add(48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	rows, err := c.NodeRows(ctx, store.CostQuery{From: 0, To: 1 << 40, Daily: true})
	if err != nil || len(rows) != 1 || rows[0].NodeName != "aa-new" {
		t.Errorf("daily node rows = %+v, %v; want the name aa-new", rows, err)
	}
}

func TestMigrate_CostAndDeliveryTables(t *testing.T) {
	db := openMigrated(t)
	for _, table := range []string{"cost_hour", "cost_hour_node", "cost_day", "cost_day_node",
		"cost_node_progress", "cost_sample_last", "cost_holder", "delivery"} {
		var name string
		if err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&name); err != nil {
			t.Errorf("table %s missing: %v", table, err)
		}
	}
}

// Spec 030 T011: measured use is split over a holder's node rows by its
// requests there, evenly when it requested nothing, adding up exactly.
func TestSetUsed_SplitsByRequests(t *testing.T) {
	db := openMigrated(t)
	c := sqlite.NewCosts(db)
	ctx := context.Background()
	h := hourOf(t0)
	nodeB := store.CostNodeRef{UID: "uid-b", Name: "node-b"}
	s := sampleA(t0, t0.Add(5*time.Minute))
	s.Nodes[0].Lines = append(s.Nodes[0].Lines, store.CostLine{Holder: "dep-s", Requests: cost.Quantities{StorageBytes: 1 << 30}})
	s.Nodes = append(s.Nodes, store.CostNodeInterval{
		CostNodeRef: nodeB,
		Capacity:    cost.Quantities{CPUMilli: 1000, MemoryBytes: 1 << 30},
		Allocatable: cost.Quantities{CPUMilli: 1000, MemoryBytes: 1 << 30},
		Lines: []store.CostLine{
			// dep-1's claim only: it requested no CPU or memory here.
			{Holder: "dep-1", Requests: cost.Quantities{StorageBytes: 1 << 30}},
			{Holder: "dep-s", Requests: cost.Quantities{StorageBytes: 1 << 30}},
			{Holder: cost.HolderIdle, Shares: cost.Quantities{CPUMilli: 1000, MemoryBytes: 1 << 30}},
		},
	})
	s.Seen = append(s.Seen, nodeB)
	apply(t, c, s)

	if err := c.SetUsed(ctx, h, map[string]cost.Quantities{
		"dep-1":    {CPUMilli: 1001, MemoryBytes: 7},
		"dep-s":    {CPUMilli: 1001, MemoryBytes: 7},
		"dep-gone": {CPUMilli: 5},
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := c.Rows(ctx, store.CostQuery{From: h, To: h + 1})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]cost.Quantities{}
	for _, r := range rows {
		switch {
		case r.Holder == "dep-gone":
			t.Errorf("a row was made for a holder with none")
		case r.Holder == "dep-1" || r.Holder == "dep-s":
			if r.Used == nil || r.UsedHours != 1 {
				t.Fatalf("%s on %s: used = %v (%d h)", r.Holder, r.NodeUID, r.Used, r.UsedHours)
			}
			got[r.Holder+"@"+r.NodeUID] = *r.Used
		case r.Used != nil:
			t.Errorf("%s measured: %+v", r.Holder, *r.Used)
		}
	}
	want := map[string]cost.Quantities{
		"dep-1@uid-a": {CPUMilli: 1001, MemoryBytes: 7}, // all its requests are on A
		"dep-1@uid-b": {},
		"dep-s@uid-a": {CPUMilli: 501, MemoryBytes: 4}, // nothing requested: evenly, the unit left to the first
		"dep-s@uid-b": {CPUMilli: 500, MemoryBytes: 3},
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s used = %+v, want %+v", k, got[k], w)
		}
	}
	// Nothing to write is a no-op.
	if err := c.SetUsed(ctx, h, nil); err != nil {
		t.Error(err)
	}
}
