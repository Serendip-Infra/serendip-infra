package sqlite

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
