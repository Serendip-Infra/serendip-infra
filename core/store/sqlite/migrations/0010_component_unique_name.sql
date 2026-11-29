-- Bug #399 (RP-113): a Component's name is unique within its Application.
-- Its key is resource.ComponentKey: the owning Application's ID, "/", the
-- name. Of existing duplicates only the oldest is keyed, so the start
-- doesn't fail; the rest are named in migration notes and stay unkeyed
-- (and writable) until someone renames or removes them.

-- A re-run (only ever in tests) replaces its own notes.
DELETE FROM migration_notes WHERE migration = 10;

CREATE TEMP TABLE m10_keys AS
SELECT id, name,
       key,
       ROW_NUMBER() OVER (PARTITION BY key ORDER BY created_at, id) AS n,
       FIRST_VALUE(id) OVER (PARTITION BY key ORDER BY created_at, id) AS first_id
FROM (SELECT r.id, r.name, r.created_at,
             (SELECT json_extract(o.value, '$.id') FROM json_each(r.owner_refs) o
              WHERE json_extract(o.value, '$.kind') = 'Application' LIMIT 1) || '/' || r.name AS key
      FROM resources r
      WHERE r.kind = 'Component' AND r.name != '')
WHERE key IS NOT NULL;

UPDATE resources
SET unique_key = (SELECT key FROM m10_keys k WHERE k.id = resources.id)
WHERE id IN (SELECT id FROM m10_keys WHERE n = 1);

INSERT INTO migration_notes (migration, note, created_at)
SELECT 10, 'Component ' || id || ' (' || name || ') has the same name as Component '
       || first_id || ' in its Application; rename or remove one',
       strftime('%Y-%m-%dT%H:%M:%S', 'now') || '.' || substr(strftime('%f', 'now'), 4, 3) || '000000Z'
FROM m10_keys WHERE n > 1 ORDER BY key, n;

DROP TABLE m10_keys;
