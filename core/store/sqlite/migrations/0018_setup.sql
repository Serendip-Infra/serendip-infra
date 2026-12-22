-- Spec 033 (plan decision 1): whether this install has been set up, and what
-- setup chose. One row, written as a document like platform_restore. The
-- setup code is kept only as its hash; no password is ever written here.
CREATE TABLE IF NOT EXISTS setup (
    id      INTEGER PRIMARY KEY CHECK (id = 1),
    setup   TEXT NOT NULL,
    version INTEGER NOT NULL
);
