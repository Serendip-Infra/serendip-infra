-- Spec 035 T019 (plan decisions 6 and 7): what the activity log is read by.
--
-- verb is what was done, result how it ended, actor_type who did it, and
-- status_only marks a write that changed nothing but status. owner_path is
-- the resource's owners when the row was written, nearest first, as a JSON
-- array of "Kind/id": a deleted resource's entries stay readable there.
-- A row with no verb is from before this (or from an older Serendip that ran
-- since) and is filled in by the background step (FillActivity).
ALTER TABLE audit_log ADD COLUMN verb TEXT;
ALTER TABLE audit_log ADD COLUMN result TEXT;
ALTER TABLE audit_log ADD COLUMN actor_type TEXT;
ALTER TABLE audit_log ADD COLUMN status_only INTEGER NOT NULL DEFAULT 0;
ALTER TABLE audit_log ADD COLUMN owner_path TEXT;

-- What the background step still has to do: empty once it's done.
CREATE INDEX IF NOT EXISTS idx_audit_log_unfilled ON audit_log (at) WHERE verb IS NULL;

-- One short row per scope an entry belongs to: "/", the resource itself, its
-- owners, and for a Deployment its Component's too. own is 1 for Serendip's
-- own business (audit.Record.Own), most of the log and hidden by default, so a page without them
-- never reads past them.
CREATE TABLE IF NOT EXISTS audit_scopes (
    scope    TEXT    NOT NULL,
    own      INTEGER NOT NULL,
    at       TEXT    NOT NULL,
    audit_id TEXT    NOT NULL,
    PRIMARY KEY (scope, own, at, audit_id)
) WITHOUT ROWID;
