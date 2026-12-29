package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// EnvironmentDeleteGuard refuses deleting the first Environment of a
// promotion order when several would then be first (spec 035): which one
// takes new releases is for a person to say, or production might. It runs
// on a direct delete only, so deleting the Project isn't stopped. It's a
// DeleteGuard.
func EnvironmentDeleteGuard(ctx context.Context, q graph.Queryer, id string, _ json.RawMessage) error {
	var raw []byte
	err := q.QueryRowContext(ctx, `
		SELECT p.spec FROM resources p
		JOIN edges e ON e.edge_type = 'owns' AND e.from_kind = 'Project' AND e.from_id = p.id AND e.to_kind = 'Environment' AND e.to_id = ?
		WHERE p.kind = 'Project'`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // no Project, no order
	}
	if err != nil {
		return fmt.Errorf("sqlite: find Environment %s's Project: %w", id, err)
	}
	var spec resource.ProjectSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		return fmt.Errorf("sqlite: read Environment %s's Project before its delete: %w", id, err)
	}
	// One deleted a moment ago may still be in the order: without it, this
	// one may be the first.
	order := spec.Pipeline
	for _, other := range order.Environments() {
		var one int
		err := q.QueryRowContext(ctx, `SELECT 1 FROM resources WHERE kind = 'Environment' AND id = ?`, other).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			order = order.Without(other)
		} else if err != nil {
			return fmt.Errorf("sqlite: read Environment %s of a promotion order: %w", other, err)
		}
	}
	if order.SplitBy(id) {
		return fmt.Errorf("%w: several Environments come right after this one in the promotion order; choose which of them is first, then delete it", store.ErrInUse)
	}
	return nil
}
