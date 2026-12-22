-- Spec 038 T002 (plan decisions 7 and 9): what this install knows of each
-- backup vault's owner mark, and the restore it came from. The policy and
-- the recovery points are ordinary resources.

-- One row per vault this install has made platform backups in. mark is a
-- resource.VaultMark.
CREATE TABLE IF NOT EXISTS vault_marks (
    vault_id TEXT PRIMARY KEY,
    mark     TEXT NOT NULL
) WITHOUT ROWID;

-- At most one row: the restore this store came from, a
-- resource.PlatformRestore. No row means it never was restored. Serendip is
-- paused until restore has a resumedAt.
CREATE TABLE IF NOT EXISTS platform_restore (
    id      INTEGER PRIMARY KEY CHECK (id = 1),
    restore TEXT NOT NULL,
    version INTEGER NOT NULL
);
