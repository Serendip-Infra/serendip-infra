-- Spec 035 T040: the name each open port of a Deployment is reached at,
-- one label under the apps' domain ("web-development"). Given once, and
-- held by one Deployment at a time. Not freed with the resource's row: the
-- platform still serves the app then. The clean-up that stops it does it.
CREATE TABLE IF NOT EXISTS app_address (
    label         TEXT NOT NULL PRIMARY KEY,
    deployment_id TEXT NOT NULL,
    port          TEXT NOT NULL,
    UNIQUE (deployment_id, port)
) WITHOUT ROWID;
