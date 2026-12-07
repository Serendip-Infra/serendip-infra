package sqlite

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
)

// InstanceID is this store's control-plane instance ID (spec 031 plan
// decision 9): 16 random bytes in hex, made on first use and the same
// ever after, across restarts.
func InstanceID(ctx context.Context, db *sql.DB) (string, error) {
	var id string
	err := db.QueryRowContext(ctx, `SELECT instance_id FROM instance WHERE id = 1`).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("sqlite: instance id: %w", err)
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("sqlite: instance id: random: %w", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO instance (id, instance_id) VALUES (1, ?)`, hex.EncodeToString(b)); err != nil {
		return "", fmt.Errorf("sqlite: instance id: %w", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT instance_id FROM instance WHERE id = 1`).Scan(&id); err != nil {
		return "", fmt.Errorf("sqlite: instance id: %w", err)
	}
	return id, nil
}
