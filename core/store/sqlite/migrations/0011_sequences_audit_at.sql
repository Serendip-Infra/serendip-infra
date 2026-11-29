-- Spec 028 T003 (plan decisions 4 and 6).
--
-- sequences: named counters that only go up, so a number handed out is
-- never handed out again, even when the create that took it fails or
-- the resource is later deleted (Incident numbers, INC-<n>).
CREATE TABLE IF NOT EXISTS sequences (
    name  TEXT PRIMARY KEY,
    value INTEGER NOT NULL
);

-- An Incident's timeline reads one resource's audit rows in a time
-- window. The new index serves that range scan; it also covers every
-- lookup the old (kind, resource_id) index did, so that one goes.
CREATE INDEX IF NOT EXISTS idx_audit_log_resource_at ON audit_log (kind, resource_id, at);
DROP INDEX IF EXISTS idx_audit_log_resource;
