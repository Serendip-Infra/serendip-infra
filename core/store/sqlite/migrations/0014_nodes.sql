-- Spec 031 T007 (plan decisions 2 and 3): node credentials, and the reads
-- the agent channel makes on every poll.

-- A node's agent credential (plan decision 3): the token is "snode_" and
-- 32 random bytes, shown once to the agent; only its hex SHA-256 is kept.
-- A credential resolves until revoked_at is set, and never after. Times are
-- RFC 3339, UTC, like the resources table.
CREATE TABLE IF NOT EXISTS node_credentials (
    token_hash TEXT PRIMARY KEY,
    node_id    TEXT NOT NULL,
    issued_at  TEXT NOT NULL,
    revoked_at TEXT
) WITHOUT ROWID;

-- At most one live credential per node: issuing a new one revokes the
-- old in the same transaction, and this index refuses a second otherwise.
CREATE UNIQUE INDEX IF NOT EXISTS idx_node_credentials_live ON node_credentials (node_id)
    WHERE revoked_at IS NULL;

-- A node's operations by phase: the agent's poll asks for its Pending
-- ones, and the console for a node's history. NodeOperations only grow
-- (no retention yet), so the poll must not scan them. The expressions are
-- repeated exactly in NodeOperationsFor's query so the planner uses it.
CREATE INDEX IF NOT EXISTS idx_node_operations_node_phase
    ON resources (json_extract(owner_refs, '$[0].id'), json_extract(status, '$.phase'), created_at, id)
    WHERE kind = 'NodeOperation';
