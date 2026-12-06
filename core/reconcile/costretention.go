package reconcile

import (
	"context"
	"errors"
	"log"
	"time"
)

// The daily pass (specs/030 plan decision 8): hourly rows older than 35
// days are rolled up into days, and daily rows and delivery records older
// than 13 months are deleted, a bounded number a pass.

const (
	// CostRollupAfter is how long hourly rows are kept before they're
	// rolled up into days.
	CostRollupAfter = 35 * 24 * time.Hour
	// CostKeepMonths is how long daily rows and delivery records are kept.
	CostKeepMonths = 13
	// CostPassAt is the daily pass's time of day, UTC.
	CostPassAt = 30 * time.Minute
	// costPurgeLimit bounds each purge in one pass, like the incident
	// purge; what's left goes at the next.
	costPurgeLimit = 5000
	// costPassRetry is when a failed pass is tried again.
	costPassRetry = time.Hour
	// costPassTimeout bounds one pass.
	costPassTimeout = 2 * time.Minute
)

// CostRetention configures the collector's daily pass.
type CostRetention struct {
	// RollupAfter is how old an hour must be to be rolled up; 0 means
	// CostRollupAfter. Only tests and the kind check shorten it.
	RollupAfter time.Duration
	// PurgeDeliveries deletes up to limit delivery records requested
	// before before; nil skips them.
	PurgeDeliveries func(ctx context.Context, before time.Time, limit int) (int, error)
}

// Retention turns on the daily pass.
func (c *CostCollector) Retention(r CostRetention) *CostCollector {
	if r.RollupAfter <= 0 {
		r.RollupAfter = CostRollupAfter
	}
	c.retention = &r
	return c
}

// maintain runs the daily pass when it's due at at: at the first sample
// at or after 00:30 UTC each day, and at the first sample after a start
// past that time, so a day missed while stopped is caught up. Every start
// past 00:30 runs it once (the day isn't stored): that's cheap, because
// Rollup and the purges find nothing to do, and they're idempotent.
func (c *CostCollector) maintain(ctx context.Context, at time.Time) {
	r := c.retention
	if r == nil || ctx.Err() != nil {
		return
	}
	day := at.Truncate(24 * time.Hour)
	// The first sample, or the clock stepped back more than a day: due at
	// today's 00:30.
	if c.passDue.IsZero() || c.passDue.Sub(at) > 25*time.Hour {
		c.passDue = day.Add(CostPassAt)
	}
	if at.Before(c.passDue) {
		return
	}
	pctx, cancel := context.WithTimeout(ctx, costPassTimeout)
	defer cancel()
	err := c.pass(pctx, at, r)
	switch {
	case err == nil:
		c.passDue = day.Add(24*time.Hour + CostPassAt)
	case ctx.Err() != nil:
		// Shutting down: the next start runs it.
	default:
		log.Printf("reconcile: costs: daily pass: %v: trying again in an hour", err)
		c.passDue = at.Add(costPassRetry)
	}
}

// pass rolls up and purges as at at. Rollup isn't bounded: after a long
// stop it's one transaction over every day due, within costPassTimeout (a
// timeout retries it). Each purge is bounded by costPurgeLimit, and what's
// left goes at the next pass; at the planned size (about 56 daily rows a
// day expire) a pass never reaches it.
func (c *CostCollector) pass(ctx context.Context, at time.Time, r *CostRetention) error {
	days, err := c.costs.Rollup(ctx, at.Add(-r.RollupAfter))
	if err != nil {
		return err
	}
	keepFrom := MonthsBefore(at, CostKeepMonths)
	rows, err := c.costs.Purge(ctx, keepFrom, costPurgeLimit)
	var records int
	if r.PurgeDeliveries != nil {
		var derr error
		records, derr = r.PurgeDeliveries(ctx, keepFrom, costPurgeLimit)
		err = errors.Join(err, derr)
	}
	if days > 0 || rows > 0 || records > 0 {
		log.Printf("reconcile: costs: daily pass: %d days rolled up, %d daily rows and %d delivery records deleted", days, rows, records)
	}
	return err
}

// MonthsBefore is t moved back n calendar months, the day clamped to the
// month's last: 13 months before 31 March 2027 is 28 February 2026, not
// 3 March (time.AddDate normalises forward).
func MonthsBefore(t time.Time, n int) time.Time {
	y, m, d := t.Date()
	first := time.Date(y, m-time.Month(n), 1, 0, 0, 0, 0, t.Location())
	last := first.AddDate(0, 1, -1).Day()
	hh, mm, ss := t.Clock()
	return time.Date(first.Year(), first.Month(), min(d, last), hh, mm, ss, t.Nanosecond(), t.Location())
}
