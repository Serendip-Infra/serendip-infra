-- Spec 035 T027 (plan decision 12): whether the cluster refuses changes to
-- the platform's objects that aren't Serendip's ("enforce"), or only warns
-- ("report"). One row, always there.
CREATE TABLE IF NOT EXISTS platform_protection (
    id                  INTEGER PRIMARY KEY CHECK (id = 1),
    mode                TEXT NOT NULL,
    generation          INTEGER NOT NULL DEFAULT 1,
    observed_generation INTEGER NOT NULL DEFAULT 0,
    status              TEXT NOT NULL DEFAULT '{}',
    updated_by          TEXT NOT NULL DEFAULT '',
    updated_at          TEXT NOT NULL DEFAULT ''
);
-- A store that already has an install starts by warning, so an upgrade breaks
-- nobody's scripts. It has one when its setup went past waiting, or, from
-- before setup was recorded (spec 033), when anything was ever done in it.
INSERT INTO platform_protection (id, mode)
SELECT 1, CASE
    WHEN EXISTS (SELECT 1 FROM setup)
        THEN (SELECT CASE json_extract(setup, '$.state') WHEN 'notSetUp' THEN 'enforce' ELSE 'report' END FROM setup)
    WHEN EXISTS (SELECT 1 FROM audit_log) THEN 'report'
    ELSE 'enforce'
END
WHERE NOT EXISTS (SELECT 1 FROM platform_protection);
