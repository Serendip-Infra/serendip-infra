package sqlite

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// BackupVaultDeleteGuard refuses deleting a vault that Serendip has
// backups in (VaultHoldsBackups), that a backup policy or the platform's
// own (spec 038) sends them to, or that's being searched (spec 032): the search's run holds the vault's
// credentials until it's removed. That counts for a day, so a cluster that's
// gone for good doesn't keep the vault. It's a DeleteGuard. A vault has no
// owner, so no cascade reaches one.
func BackupVaultDeleteGuard(ctx context.Context, q graph.Queryer, id string, _ json.RawMessage) error {
	if err := VaultHoldsBackups(ctx, q, id); err != nil {
		return err
	}
	n, err := countVault(ctx, q, id, `SELECT count(*) FROM resources WHERE kind IN ('BackupPolicy', 'PlatformBackupPolicy') AND json_extract(spec, '$.vault') = ?`)
	if err == nil && n > 0 {
		err = fmt.Errorf("%w: %d backup policies send backups to the vault; change or delete them first", store.ErrInUse, n)
	}
	if err != nil {
		return err
	}
	n, err = countVault(ctx, q, id, `SELECT count(*) FROM resources WHERE kind = 'BackupVault' AND id = ?
		AND json_extract(status, '$.search') IS NOT NULL
		AND NOT coalesce(json_extract(status, '$.search.settled'), 0)
		AND julianday(json_extract(status, '$.search.requestedAt')) > julianday('now', '-1 day')`)
	if err == nil && n > 0 {
		err = fmt.Errorf("%w: the vault is being searched; try again when that's done", store.ErrInUse)
	}
	return err
}

// VaultHoldsBackups answers store.ErrInUse while a vault has backups:
// without its address and key they couldn't be restored. A failed one left
// nothing to restore.
//
// Backups being deleted count for a day. Deleting them needs the vault, but
// a store that's gone for good must not keep its vault for ever.
func VaultHoldsBackups(ctx context.Context, q graph.Queryer, id string) error {
	n, err := countVault(ctx, q, id, `SELECT count(*) FROM resources WHERE kind IN ('RecoveryPoint', 'PlatformRecoveryPoint') AND json_extract(spec, '$.vault') = ? AND coalesce(json_extract(status, '$.phase'), '') <> 'Failed'`)
	if err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("%w: the vault holds %d backups, which couldn't be restored without it", store.ErrInUse, n)
	}
	n, err = countVault(ctx, q, id, `SELECT count(*) FROM resources WHERE kind = 'Approval'
		AND json_extract(spec, '$.action.target.kind') IN ('RecoveryPoint', 'PlatformRecoveryPoint')
		AND json_extract(status, '$.blastRadius[0].lastSpec.vault') = ?
		AND NOT coalesce(json_extract(status, '$.settled'), 0)
		AND julianday(json_extract(status, '$.executedAt')) > julianday('now', '-1 day')`)
	if err == nil && n > 0 {
		err = fmt.Errorf("%w: %d backups are still being deleted from the vault; try again when that's done", store.ErrInUse, n)
	}
	return err
}

func countVault(ctx context.Context, q graph.Queryer, id, query string) (n int, err error) {
	if err := q.QueryRowContext(ctx, query, id).Scan(&n); err != nil {
		return 0, fmt.Errorf("sqlite: count what uses BackupVault %s: %w", id, err)
	}
	return n, nil
}

// RecoveryPointDeleteGuard refuses deleting a backup that's being made
// (spec 032): its app may be stopped for it. Nor one that's being restored,
// into any Volume. It's a DeleteGuard; a cascade
// from the Project takes the app too.
func RecoveryPointDeleteGuard(ctx context.Context, q graph.Queryer, id string, _ json.RawMessage) error {
	var settled bool
	if err := q.QueryRowContext(ctx, `SELECT coalesce(json_extract(status, '$.settled'), 0) FROM resources WHERE kind = 'RecoveryPoint' AND id = ?`, id).Scan(&settled); err != nil {
		return fmt.Errorf("sqlite: read RecoveryPoint %s before its delete: %w", id, err)
	}
	if !settled {
		return fmt.Errorf("%w: the backup hasn't ended; delete it once it has", store.ErrInUse)
	}
	var restoring int
	if err := q.QueryRowContext(ctx, `SELECT count(*) FROM resources WHERE kind = 'Volume' AND json_extract(status, '$.restore.recoveryPoint') = ?
		AND json_extract(status, '$.restore.phase') IN ('Queued', 'Filling')`, id).Scan(&restoring); err != nil {
		return fmt.Errorf("sqlite: find restores of RecoveryPoint %s: %w", id, err)
	}
	if restoring > 0 {
		return fmt.Errorf("%w: the backup is being restored; delete it once that's done", store.ErrInUse)
	}
	return nil
}
