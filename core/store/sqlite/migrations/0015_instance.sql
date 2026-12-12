-- Spec 031 T010 (plan decision 9): this control plane's instance ID, made
-- once and kept, so an agent on the same machine can tell serendipd it
-- runs beside it (/healthz answers it) and a restart doesn't change it.
CREATE TABLE IF NOT EXISTS instance (
    id          INTEGER PRIMARY KEY CHECK (id = 1),
    instance_id TEXT NOT NULL
);
