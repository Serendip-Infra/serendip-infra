package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// NextSequence hands out the next number of the named sequence (spec 028
// plan decision 6): 1 first, then one more each call, in its own
// statement, so a number is never handed out twice, even if the create
// that took it fails or the resource is deleted.
func NextSequence(ctx context.Context, db *sql.DB, name string) (int64, error) {
	if name == "" {
		return 0, errors.New("sqlite: next sequence: no name")
	}
	var n int64
	err := db.QueryRowContext(ctx, `
		INSERT INTO sequences (name, value) VALUES (?, 1)
		ON CONFLICT (name) DO UPDATE SET value = value + 1
		RETURNING value`, name).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("sqlite: next %s: %w", name, err)
	}
	return n, nil
}
