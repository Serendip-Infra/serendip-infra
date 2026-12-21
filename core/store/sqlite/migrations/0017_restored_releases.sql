-- Spec 038 T014a (plan decision 13): the apps' releases a restore brought
-- back from its platform backup. The restore fills it; after the resume each
-- Component's releases are put back on the platform, with their names and
-- content unchanged, before its apps run. content is the release as the
-- application platform keeps it, opaque to the store.
CREATE TABLE IF NOT EXISTS restored_releases (
    component TEXT NOT NULL,
    name      TEXT NOT NULL,
    created   TEXT NOT NULL,
    -- image is the container image the release runs.
    image     TEXT NOT NULL DEFAULT '',
    content   BLOB NOT NULL,
    -- put_at is when it was put back; NULL until then.
    put_at    TEXT,
    PRIMARY KEY (component, name)
) WITHOUT ROWID;
