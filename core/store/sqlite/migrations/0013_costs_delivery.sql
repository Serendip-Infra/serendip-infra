-- Spec 030 T007 (plan decisions 1-6, 8 and 13): what Serendip measures.
-- Plain tables, written only by serendipd and read through their own
-- routes, not audited per row: they're high-volume and never edited by a
-- person (decision 1).
--
-- Units are integers (decision 2): CPU in millicore-seconds, memory and
-- storage in byte-seconds. Money is never stored. Hours are Unix seconds
-- / 3600 and days Unix seconds / 86400, UTC (decision 10).

-- One holder's integrated amounts on one node in one hour (decision 4).
-- holder is a Deployment ID, or a line: platform, unattributed, idle,
-- nonallocatable. The *_rec shares are reconciled per sample interval;
-- they equal the requests unless the interval was overcommitted. Use is
-- null until measured.
CREATE TABLE IF NOT EXISTS cost_hour (
    hour      INTEGER NOT NULL,
    node_uid  TEXT    NOT NULL,
    holder    TEXT    NOT NULL,
    cpu_req   INTEGER NOT NULL DEFAULT 0,
    mem_req   INTEGER NOT NULL DEFAULT 0,
    cpu_rec   INTEGER NOT NULL DEFAULT 0,
    mem_rec   INTEGER NOT NULL DEFAULT 0,
    sto_claim INTEGER NOT NULL DEFAULT 0,
    cpu_used  INTEGER,
    mem_used  INTEGER,
    PRIMARY KEY (hour, node_uid, holder)
) WITHOUT ROWID;

-- One node's checkpoint for one hour (decision 5): its time-weighted
-- capacity and allocatable, the overcommitment outside the
-- reconciliation, the seconds covered by samples, and whether the hour
-- is closed.
CREATE TABLE IF NOT EXISTS cost_hour_node (
    hour           INTEGER NOT NULL,
    node_uid       TEXT    NOT NULL,
    node_name      TEXT    NOT NULL,
    capacity_cpu   INTEGER NOT NULL DEFAULT 0,
    capacity_mem   INTEGER NOT NULL DEFAULT 0,
    alloc_cpu      INTEGER NOT NULL DEFAULT 0,
    alloc_mem      INTEGER NOT NULL DEFAULT 0,
    overcommit_cpu INTEGER NOT NULL DEFAULT 0,
    overcommit_mem INTEGER NOT NULL DEFAULT 0,
    covered_s      INTEGER NOT NULL DEFAULT 0,
    closed         INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (hour, node_uid)
) WITHOUT ROWID;

-- Closing hours looks for the open ones only.
CREATE INDEX IF NOT EXISTS idx_cost_hour_node_open ON cost_hour_node (closed, hour) WHERE closed = 0;

-- Daily rollups of hours older than 35 days (decision 8), the same
-- columns summed. used_n counts the hours whose use was measured, so a
-- day keeps its coverage exactly.
CREATE TABLE IF NOT EXISTS cost_day (
    day       INTEGER NOT NULL,
    node_uid  TEXT    NOT NULL,
    holder    TEXT    NOT NULL,
    cpu_req   INTEGER NOT NULL DEFAULT 0,
    mem_req   INTEGER NOT NULL DEFAULT 0,
    cpu_rec   INTEGER NOT NULL DEFAULT 0,
    mem_rec   INTEGER NOT NULL DEFAULT 0,
    sto_claim INTEGER NOT NULL DEFAULT 0,
    cpu_used  INTEGER,
    mem_used  INTEGER,
    used_n    INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (day, node_uid, holder)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS cost_day_node (
    day            INTEGER NOT NULL,
    node_uid       TEXT    NOT NULL,
    node_name      TEXT    NOT NULL,
    capacity_cpu   INTEGER NOT NULL DEFAULT 0,
    capacity_mem   INTEGER NOT NULL DEFAULT 0,
    alloc_cpu      INTEGER NOT NULL DEFAULT 0,
    alloc_mem      INTEGER NOT NULL DEFAULT 0,
    overcommit_cpu INTEGER NOT NULL DEFAULT 0,
    overcommit_mem INTEGER NOT NULL DEFAULT 0,
    covered_s      INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (day, node_uid)
) WITHOUT ROWID;

-- Progress per node (decisions 5 and 11a), in Unix seconds: applied_to is
-- the end of everything applied for that node; first_seen and last_seen
-- are its sighting window, for estimated electricity.
CREATE TABLE IF NOT EXISTS cost_node_progress (
    node_uid   TEXT PRIMARY KEY,
    node_name  TEXT    NOT NULL,
    applied_to INTEGER NOT NULL DEFAULT 0,
    first_seen INTEGER NOT NULL,
    last_seen  INTEGER NOT NULL
);

-- The last sample, one row (decision 8): the next interval's start after
-- a restart, if it's recent enough. at is Unix seconds; sample is the
-- collector's own JSON.
CREATE TABLE IF NOT EXISTS cost_sample_last (
    id     INTEGER PRIMARY KEY CHECK (id = 1),
    at     INTEGER NOT NULL,
    sample TEXT    NOT NULL
);

-- Attribution snapshots (decision 3): a Deployment's Component,
-- Application, Environment and Project, valid from an hour. A row is
-- added only when one of them changes; a holder's first row is valid
-- from 0, so its whole history has one.
CREATE TABLE IF NOT EXISTS cost_holder (
    deployment_id    TEXT    NOT NULL,
    valid_from       INTEGER NOT NULL,
    component_id     TEXT    NOT NULL,
    component_name   TEXT    NOT NULL,
    application_id   TEXT    NOT NULL,
    application_name TEXT    NOT NULL,
    environment_id   TEXT    NOT NULL,
    environment_name TEXT    NOT NULL,
    project_id       TEXT    NOT NULL,
    project_name     TEXT    NOT NULL,
    PRIMARY KEY (deployment_id, valid_from)
) WITHOUT ROWID;

-- Delivery records (decision 13): opened by the API, advanced by the
-- reconciler. Times are Unix milliseconds, UTC; null is "not yet".
CREATE TABLE IF NOT EXISTS delivery (
    id                 TEXT PRIMARY KEY,
    deployment_id      TEXT    NOT NULL,
    component_id       TEXT    NOT NULL,
    environment_id     TEXT    NOT NULL,
    application_id     TEXT    NOT NULL DEFAULT '',
    project_id         TEXT    NOT NULL DEFAULT '',
    via                TEXT    NOT NULL DEFAULT '',
    source             TEXT    NOT NULL,
    kind               TEXT    NOT NULL DEFAULT '',
    requested_release  TEXT    NOT NULL DEFAULT '',
    deployment_version INTEGER NOT NULL DEFAULT 0,
    release            TEXT    NOT NULL DEFAULT '',
    build              TEXT    NOT NULL DEFAULT '',
    requested_at       INTEGER NOT NULL,
    committed_at       INTEGER,
    ready_at           INTEGER,
    deadline_at        INTEGER,
    failed_at          INTEGER,
    superseded_at      INTEGER,
    supersede_cause    TEXT    NOT NULL DEFAULT '',
    rolled_back_by     TEXT    NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_delivery_deployment ON delivery (deployment_id, requested_at);
CREATE INDEX IF NOT EXISTS idx_delivery_requested ON delivery (requested_at);
