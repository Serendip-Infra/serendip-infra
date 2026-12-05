package reconcile_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// The daily pass (spec 030 T012): hours older than 35 days rolled up into
// days at 00:30 UTC, daily rows and delivery records older than 13 months
// deleted.

// purgeCalls records the delivery purges asked for, failing while fail
// is set.
type purgeCalls struct {
	before []time.Time
	limits []int
	fail   bool
}

func (p *purgeCalls) purge(_ context.Context, before time.Time, limit int) (int, error) {
	p.before, p.limits = append(p.before, before), append(p.limits, limit)
	if p.fail {
		return 0, errors.New("store busy")
	}
	return 0, nil
}

// retained is a collector with the daily pass.
func (f *costFixture) retained(p *purgeCalls) *reconcile.CostCollector {
	return reconcile.NewCostCollector(f.sampler, f.costs, noHolders{}, nil).
		Retention(reconcile.CostRetention{PurgeDeliveries: p.purge})
}

// hourly ticks every hour on the 5-minute mark from from to until,
// inclusive, then at the marks in extra.
func (f *costFixture) hourly(c *reconcile.CostCollector, from, until time.Time, extra ...time.Time) {
	f.t.Helper()
	for at := from; !at.After(until); at = at.Add(time.Hour) {
		f.tick(c, at)
	}
	for _, at := range extra {
		f.tick(c, at)
	}
}

// dayTotals reads the hourly and daily CPU request sums for UTC day d
// (Unix days).
func (f *costFixture) dayTotals(d int64) (hourRows, hourCPU, dayRows, dayCPU int64) {
	f.t.Helper()
	if err := f.db.QueryRowContext(f.ctx,
		`SELECT COUNT(*), COALESCE(SUM(cpu_req), 0) FROM cost_hour WHERE hour >= ? AND hour < ?`, d*24, d*24+24).
		Scan(&hourRows, &hourCPU); err != nil {
		f.t.Fatal(err)
	}
	if err := f.db.QueryRowContext(f.ctx,
		`SELECT COUNT(*), COALESCE(SUM(cpu_req), 0) FROM cost_day WHERE day = ?`, d).
		Scan(&dayRows, &dayCPU); err != nil {
		f.t.Fatal(err)
	}
	return
}

func unixDay(t time.Time) int64 { return t.Unix() / 86400 }

// Across 36 days: the pass runs once a day at 00:30; on day 36 the first
// day is rolled up, its daily row equal to its hours, and day 2 is still
// hourly.
func TestCostRetention_RollsUpAfter35Days(t *testing.T) {
	f := newCostFixture(t)
	f.sampler.s = cores(1)
	p := &purgeCalls{}
	c := f.retained(p)
	d0 := ct0.Truncate(24 * time.Hour)
	day36 := d0.AddDate(0, 0, 36)

	f.hourly(c, d0, day36.Add(-time.Hour), day36.Add(-5*time.Minute))
	rows, before, _, _ := f.dayTotals(unixDay(d0))
	if rows == 0 || before == 0 {
		t.Fatalf("day 0 has %d hourly rows, %d core-ms: nothing to roll up", rows, before)
	}
	if hr, _, dr, _ := f.dayTotals(unixDay(d0)); hr == 0 || dr != 0 {
		t.Fatalf("before day 36's pass: day 0 has %d hourly and %d daily rows, want hours only", hr, dr)
	}
	f.tick(c, day36.Add(25*time.Minute)) // not yet
	if hr, _, _, _ := f.dayTotals(unixDay(d0)); hr == 0 {
		t.Fatal("rolled up before 00:30")
	}
	f.tick(c, day36.Add(30*time.Minute))
	hr, _, dr, dayCPU := f.dayTotals(unixDay(d0))
	if hr != 0 || dr == 0 || dayCPU != before {
		t.Errorf("day 0 after the pass: %d hourly rows, %d daily rows with %d core-ms; want 0, some, %d", hr, dr, dayCPU, before)
	}
	if hr, _, dr, _ := f.dayTotals(unixDay(d0) + 1); hr == 0 || dr != 0 {
		t.Errorf("day 1 (35 days old) has %d hourly and %d daily rows, want hours only", hr, dr)
	}
	// One pass a day, day 0 through day 36, each purging with the 13-month
	// cutoff and the bound.
	if len(p.before) != 37 {
		t.Fatalf("%d passes, want 37", len(p.before))
	}
	last := day36.Add(30 * time.Minute)
	if want := reconcile.MonthsBefore(last, 13); !p.before[36].Equal(want) || p.limits[36] != 5000 {
		t.Errorf("last purge before %s limit %d, want %s and 5000", p.before[36], p.limits[36], want)
	}
	// Later samples that day don't run it again.
	f.tick(c, day36.Add(35*time.Minute))
	if len(p.before) != 37 {
		t.Errorf("%d passes after another sample, want 37", len(p.before))
	}
}

// Across 14 months: a day 14 months old is deleted, rolled up and purged
// in one pass; a day 12 months old keeps its daily row.
func TestCostRetention_Keeps13Months(t *testing.T) {
	f := newCostFixture(t)
	f.sampler.s = cores(1)
	d0 := ct0.Truncate(24 * time.Hour)
	d2 := d0.AddDate(0, 2, 0)
	f.hourly(f.retained(&purgeCalls{}), d0, d0.Add(2*time.Hour))
	f.hourly(f.retained(&purgeCalls{}), d2, d2.Add(2*time.Hour))

	// Started again 14 months on, past 00:30: the first sample runs the
	// missed pass.
	p := &purgeCalls{}
	at := d0.AddDate(0, 14, 0).Add(14 * time.Hour)
	f.tick(f.retained(p), at)
	if want := reconcile.MonthsBefore(at, 13); len(p.before) != 1 || !p.before[0].Equal(want) {
		t.Fatalf("purges %v, want one before %s", p.before, want)
	}
	if hr, _, dr, _ := f.dayTotals(unixDay(d0)); hr != 0 || dr != 0 {
		t.Errorf("14 months old: %d hourly and %d daily rows, want none", hr, dr)
	}
	if hr, _, dr, _ := f.dayTotals(unixDay(d2)); hr != 0 || dr == 0 {
		t.Errorf("12 months old: %d hourly and %d daily rows, want its daily rows only", hr, dr)
	}
}

// A failed pass is tried again an hour later, not at every sample.
func TestCostRetention_FailedPassRetriesInAnHour(t *testing.T) {
	f := newCostFixture(t)
	f.sampler.s = cores(1)
	p := &purgeCalls{fail: true}
	c := f.retained(p)
	d0 := ct0.Truncate(24 * time.Hour)
	for at := d0.Add(30 * time.Minute); at.Before(d0.Add(90 * time.Minute)); at = at.Add(reconcile.CostSampleEvery) {
		f.tick(c, at)
	}
	if len(p.before) != 1 {
		t.Fatalf("%d attempts in the first hour, want 1", len(p.before))
	}
	p.fail = false
	f.tick(c, d0.Add(90*time.Minute))
	f.tick(c, d0.Add(95*time.Minute))
	if len(p.before) != 2 {
		t.Errorf("%d attempts, want the retry an hour on and no more that day", len(p.before))
	}
	// After a successful retry, the next pass is the next day's 00:30.
	f.tick(c, d0.Add(24*time.Hour+25*time.Minute))
	f.tick(c, d0.Add(24*time.Hour+30*time.Minute))
	if len(p.before) != 3 {
		t.Errorf("%d attempts, want the next day's at 00:30", len(p.before))
	}
}

// failingRollup is a cost store whose Rollup fails while err is set.
type failingRollup struct {
	store.CostStore
	err   error
	calls int
}

func (s *failingRollup) Rollup(ctx context.Context, before time.Time) (int, error) {
	s.calls++
	if s.err != nil {
		return 0, s.err
	}
	return s.CostStore.Rollup(ctx, before)
}

// A failed rollup skips the purges and is tried again an hour later.
func TestCostRetention_FailedRollupRetriesInAnHour(t *testing.T) {
	f := newCostFixture(t)
	f.sampler.s = cores(1)
	costs := &failingRollup{CostStore: f.costs, err: errors.New("disk full")}
	p := &purgeCalls{}
	c := reconcile.NewCostCollector(f.sampler, costs, noHolders{}, nil).
		Retention(reconcile.CostRetention{PurgeDeliveries: p.purge})
	d0 := ct0.Truncate(24 * time.Hour)
	for at := d0.Add(30 * time.Minute); at.Before(d0.Add(90 * time.Minute)); at = at.Add(reconcile.CostSampleEvery) {
		f.tick(c, at)
	}
	if costs.calls != 1 || len(p.before) != 0 {
		t.Fatalf("rollups %d, purges %d in the first hour; want 1 and 0", costs.calls, len(p.before))
	}
	costs.err = nil
	f.tick(c, d0.Add(90*time.Minute))
	if costs.calls != 2 || len(p.before) != 1 {
		t.Errorf("rollups %d, purges %d after the retry; want 2 and 1", costs.calls, len(p.before))
	}
}

// Samples before 00:30 don't run the pass; a shortened window (the kind check's
// setting) rolls up yesterday; no delivery purge is fine. Rollup takes
// whole days before the cutoff's day, so a 30-minute window at 00:30 cuts
// at midnight; with 1 hour, yesterday would wait for tomorrow's pass.
func TestCostRetention_WaitsFor0030AndHonoursTheWindow(t *testing.T) {
	f := newCostFixture(t)
	f.sampler.s = cores(1)
	d0 := ct0.Truncate(24 * time.Hour)
	d1 := d0.Add(24 * time.Hour)
	c := reconcile.NewCostCollector(f.sampler, f.costs, noHolders{}, nil).
		Retention(reconcile.CostRetention{RollupAfter: 30 * time.Minute})
	f.hourly(c, d0.Add(time.Hour), d0.Add(23*time.Hour), d1, d1.Add(5*time.Minute), d1.Add(25*time.Minute))
	_, before, dr, _ := f.dayTotals(unixDay(d0))
	if before == 0 || dr != 0 {
		t.Fatalf("day 0 before 00:30: %d core-ms hourly, %d daily rows; want hours only", before, dr)
	}
	f.tick(c, d1.Add(30*time.Minute))
	if hr, _, dr, dayCPU := f.dayTotals(unixDay(d0)); hr != 0 || dr == 0 || dayCPU != before {
		t.Errorf("day 0 after the pass: %d hourly rows, %d daily with %d core-ms; want 0, some, %d", hr, dr, dayCPU, before)
	}
	if hr, _, dr, _ := f.dayTotals(unixDay(d1)); hr == 0 || dr != 0 {
		t.Errorf("today: %d hourly and %d daily rows, want hours only", hr, dr)
	}
}

// A sample cut short by shutdown doesn't run the pass; the next sample
// does. A clock stepped back more than a day runs it again at that day's
// 00:30.
func TestCostRetention_CancelledAndClockBack(t *testing.T) {
	f := newCostFixture(t)
	f.sampler.s = cores(1)
	p := &purgeCalls{}
	c := f.retained(p)
	d10 := ct0.Truncate(24*time.Hour).AddDate(0, 0, 10)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	_ = c.Tick(cancelled, d10.Add(time.Hour)) // its error is the cancelled apply's
	if len(p.before) != 0 {
		t.Fatalf("%d passes on a cancelled sample, want 0", len(p.before))
	}
	f.tick(c, d10.Add(time.Hour+5*time.Minute))
	if len(p.before) != 1 {
		t.Fatalf("%d passes at the next sample, want 1", len(p.before))
	}
	_ = c.Tick(f.ctx, d10.AddDate(0, 0, -5).Add(time.Hour))
	if len(p.before) != 2 {
		t.Errorf("%d passes after the clock stepped back 5 days, want 2", len(p.before))
	}
}

func TestMonthsBefore(t *testing.T) {
	at := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 30, 0, 0, time.UTC) }
	for _, tt := range []struct{ in, want time.Time }{
		{at(2027, time.March, 31), at(2026, time.February, 28)},
		{at(2026, time.December, 5), at(2025, time.November, 5)},
		{at(2027, time.January, 31), at(2025, time.December, 31)},
		{at(2029, time.March, 29), at(2028, time.February, 29)}, // a leap year
		{at(2028, time.February, 29), at(2027, time.January, 29)},
	} {
		if got := reconcile.MonthsBefore(tt.in, 13); !got.Equal(tt.want) {
			t.Errorf("MonthsBefore(%s, 13) = %s, want %s", tt.in.Format(time.DateOnly), got.Format(time.DateOnly), tt.want.Format(time.DateOnly))
		}
	}
}
