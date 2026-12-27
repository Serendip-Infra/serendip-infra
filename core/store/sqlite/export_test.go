package sqlite

import (
	"context"
	"database/sql"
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
