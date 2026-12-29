package sqlite

import (
	"context"
	"database/sql"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
)

// ApprovalsSQL exposes ListApprovals' query to tests that pin its plan.
var ApprovalsSQL = approvalsSQL

// SetCostStepHook makes ApplySample call hook between its steps, so a
// test can fail it mid-transaction (criterion 15). It returns a restore.
func SetCostStepHook(hook func(step string) error) (restore func()) {
	old := costStepHook
	costStepHook = hook
	return func() { costStepHook = old }
}

// NodeOperationsSQL exposes NodeOperationsFor's query to tests that pin
// its plan.
var NodeOperationsSQL = nodeOperationsSQL

// FillActivityIn is FillActivity with its batch and rest chosen.
var FillActivityIn = fillActivity

// FillActivityOnce fills one batch.
func FillActivityOnce(ctx context.Context, db *sql.DB, batch int) (int, error) {
	return fillActivityBatch(ctx, db, batch)
}

// PageScanning is Page looking at no more than scan entries.
func (s *Activity) PageScanning(ctx context.Context, q audit.ActivityQuery, scan int) (audit.ActivityPage, error) {
	return s.page(ctx, q, scan, time.Hour)
}

// PageWithin is Page taking no longer than most, and one look.
func (s *Activity) PageWithin(ctx context.Context, q audit.ActivityQuery, most time.Duration) (audit.ActivityPage, error) {
	return s.page(ctx, q, activityScan, most)
}

// ActivityEntriesSQL exposes the query that reads entries to a test that
// pins its plan.
func ActivityEntriesSQL(q audit.ActivityQuery, ids string) (string, []any) {
	cond, args := entriesWhere(q, ids)
	return entriesSelect + cond, args
}
