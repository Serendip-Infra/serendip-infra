-- Spec 035 item 51: the name each resource's object has on the application
-- platform ("web-4139"), given once and kept for good. A delete only has the
-- ID, and a renamed resource keeps its object, so the name can't be worked
-- out again. Never freed: something of that name may still be going away.
-- Everything made before this has an empty name, which means the one derived
-- from its ID: giving a running app a new name would start another beside it.
CREATE TABLE IF NOT EXISTS platform_name (
    resource_id TEXT NOT NULL PRIMARY KEY,
    name        TEXT NOT NULL,
    code        TEXT UNIQUE
) WITHOUT ROWID;
INSERT INTO platform_name (resource_id, name, code)
    SELECT id, '', NULL FROM resources WHERE kind IN ('Application', 'Component', 'Environment');
