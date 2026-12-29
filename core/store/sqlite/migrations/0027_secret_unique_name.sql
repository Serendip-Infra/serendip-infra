-- Spec 035 (RP-360): a Secret's name is unique where it belongs: its
-- Project, its Application, or the platform when it has no owner. Its key
-- is resource.SecretKey: the first owner's ID (or nothing), "/", the name.
-- As in 0010, of existing duplicates only the oldest is keyed, so the start
-- doesn't fail; the rest are named in migration notes and stay unkeyed (and
-- writable) until someone renames or removes them.

-- A re-run (only ever in tests) replaces its own notes.
DELETE FROM migration_notes WHERE migration = 27;

CREATE TEMP TABLE m27_keys AS
SELECT id, name, key,
       ROW_NUMBER() OVER (PARTITION BY key ORDER BY created_at, id) AS n,
       FIRST_VALUE(id) OVER (PARTITION BY key ORDER BY created_at, id) AS first_id
FROM (SELECT id, name, created_at,
             COALESCE(json_extract(owner_refs, '$[0].id'), '') || '/' || name AS key
      FROM resources
      WHERE kind = 'Secret' AND name != '');

UPDATE resources
SET unique_key = (SELECT key FROM m27_keys k WHERE k.id = resources.id)
WHERE id IN (SELECT id FROM m27_keys WHERE n = 1);

INSERT INTO migration_notes (migration, note, created_at)
SELECT 27, 'Secret ' || id || ' (' || name || ') has the same name as Secret '
       || first_id || ' in the same place; rename or remove one',
       strftime('%Y-%m-%dT%H:%M:%S', 'now') || '.' || substr(strftime('%f', 'now'), 4, 3) || '000000Z'
FROM m27_keys WHERE n > 1 ORDER BY key, n;

DROP TABLE m27_keys;
