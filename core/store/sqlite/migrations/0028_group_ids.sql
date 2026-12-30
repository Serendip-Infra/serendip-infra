-- Spec 040 T006 (plan decision 5): role assignments name a group by its ID.
-- The names in older ones are turned into IDs once the identity provider's
-- directory can be asked (MoveGroupAssignments), so not here. The one row
-- says that's done: after it, a name never becomes a group again.
CREATE TABLE IF NOT EXISTS group_ids (
    id       INTEGER PRIMARY KEY CHECK (id = 1),
    moved_at TEXT NOT NULL,
    moved    INTEGER NOT NULL,
    missing  INTEGER NOT NULL
);
