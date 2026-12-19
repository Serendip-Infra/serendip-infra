package sqlite

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// BackupVaultDeleteGuard refuses deleting a vault that Serendip has
// backups in (spec 032): without its address and key they couldn't be
// restored. A failed one left nothing to restore. It's a DeleteGuard. A vault has no owner, so no cascade
// reaches one.
func BackupVaultDeleteGuard(ctx context.Context, q graph.Queryer, id string, _ json.RawMessage) error {
	rows, err := q.QueryContext(ctx, `SELECT count(*) FROM resources WHERE kind = 'RecoveryPoint' AND json_extract(spec, '$.vault') = ? AND coalesce(json_extract(status, '$.phase'), '') <> 'Failed'`, id)
	if err != nil {
		return fmt.Errorf("sqlite: count BackupVault %s's backups: %w", id, err)
	}
	defer rows.Close()
	var n int
	if rows.Next() {
		if err := rows.Scan(&n); err != nil {
			return fmt.Errorf("sqlite: count BackupVault %s's backups: %w", id, err)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("sqlite: count BackupVault %s's backups: %w", id, err)
	}
	if n > 0 {
		return fmt.Errorf("%w: the vault holds %d backups, which couldn't be restored without it", store.ErrInUse, n)
	}
	return nil
}
