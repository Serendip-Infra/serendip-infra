-- Spec 035 T006: a release's number within its Component ("version 14"),
-- given once, the first time the release runs anywhere, and never changed.
-- Counting delivery records instead would renumber every version when old
-- records are purged, and most releases (a Deployment that follows the
-- latest) have no record at all.
CREATE TABLE IF NOT EXISTS release_number (
    component_id TEXT    NOT NULL,
    release      TEXT    NOT NULL,
    number       INTEGER NOT NULL,
    PRIMARY KEY (component_id, release),
    UNIQUE (component_id, number)
) WITHOUT ROWID;

CREATE TRIGGER IF NOT EXISTS release_number_component_gone
AFTER DELETE ON resources WHEN OLD.kind = 'Component'
BEGIN
    DELETE FROM release_number WHERE component_id = OLD.id;
END;

-- What ran before this migration, in the order it ran as far as that can
-- be told (RP-340). A Deployment's history is in order (newest first, at
-- most ten; the running release is newer still). The Component's Deployment
-- with the longest history leads, and another Deployment's releases are
-- fitted into it:
--   - after the newest release both ran before it;
--   - with none, before all of them, when the leader's history is full (it
--     has dropped older releases) or both ran something later;
--   - otherwise after all of them: a Deployment made since, on a release
--     the leader never ran.
-- A release only a delivery record names comes first, by its date.
WITH deployment AS (
    SELECT id, json_extract(spec, '$.component') AS component_id, status,
           COALESCE(json_array_length(status, '$.history'), 0) AS ran
    FROM resources WHERE kind = 'Deployment' AND json_valid(spec) AND json_valid(status)
), placed AS (
    SELECT d.component_id, d.id, d.ran, h.value AS release, d.ran - h.key AS place
    FROM deployment d, json_each(d.status, '$.history') h
    UNION ALL
    SELECT component_id, id, ran, json_extract(status, '$.release'), ran + 1
    FROM deployment WHERE COALESCE(json_extract(status, '$.release'), '') <> ''
), leader AS (
    SELECT component_id, id, ran FROM (
        SELECT component_id, id, ran, ROW_NUMBER() OVER (PARTITION BY component_id ORDER BY ran DESC, id) AS choice
        FROM (SELECT DISTINCT component_id, id, ran FROM placed)
    ) WHERE choice = 1
), led AS (
    SELECT p.component_id, p.release, p.place FROM placed p JOIN leader l ON l.id = p.id
), other AS (
    SELECT p.component_id, p.release, p.id, p.place, l.ran AS leader_ran,
           ROW_NUMBER() OVER (PARTITION BY p.component_id, p.release ORDER BY p.ran DESC, p.id) AS choice
    FROM placed p JOIN leader l ON l.component_id = p.component_id
    WHERE NOT EXISTS (SELECT 1 FROM led WHERE led.component_id = p.component_id AND led.release = p.release)
), known AS (
    SELECT component_id, release, place AS at, 0 AS fitted, '' AS id, 0 AS place FROM led
    UNION ALL
    SELECT o.component_id, o.release, COALESCE(
               (SELECT MAX(led.place) FROM placed p JOIN led ON led.component_id = p.component_id AND led.release = p.release
                WHERE p.id = o.id AND p.place < o.place),
               CASE WHEN o.leader_ran >= 10 OR EXISTS (
                    SELECT 1 FROM placed p JOIN led ON led.component_id = p.component_id AND led.release = p.release WHERE p.id = o.id)
               THEN 0 ELSE 1000 END),
           1, o.id, o.place
    FROM other o WHERE o.choice = 1
    UNION ALL
    SELECT component_id, release, -1, 0, '', MIN(requested_at)
    FROM delivery WHERE release <> '' AND ready_at IS NOT NULL
      AND NOT EXISTS (SELECT 1 FROM placed p WHERE p.component_id = delivery.component_id AND p.release = delivery.release)
    GROUP BY component_id, release
)
INSERT OR IGNORE INTO release_number (component_id, release, number)
SELECT component_id, release, ROW_NUMBER() OVER (PARTITION BY component_id ORDER BY at, fitted, id, place, release)
FROM known
WHERE component_id IN (SELECT id FROM resources WHERE kind = 'Component');
