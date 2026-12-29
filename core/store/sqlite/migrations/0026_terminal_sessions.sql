-- Spec 035 T031 (plan decision 15): the terminal sessions that are open now.
-- A row goes when its session ends, in the transaction that writes the end's
-- audit row, so what's left at a start is what a crash left open.
CREATE TABLE IF NOT EXISTS terminal_sessions (
    id          TEXT PRIMARY KEY,
    deployment  TEXT NOT NULL,
    environment TEXT NOT NULL,
    instance    TEXT NOT NULL,
    container   TEXT NOT NULL,
    actor       TEXT NOT NULL,
    subject     TEXT NOT NULL,
    interface   TEXT NOT NULL,
    started_at  TEXT NOT NULL
);
