-- Spec 040 T019: an app's address follows its environment's, project's and
-- own name. The ones it had before stay its own, and keep working (former).
-- with_port says the port's name is in it: an app's first open port has the
-- plain name.
CREATE TABLE app_address_new (
    label         TEXT NOT NULL PRIMARY KEY,
    deployment_id TEXT NOT NULL,
    port          TEXT NOT NULL,
    with_port     INTEGER NOT NULL DEFAULT 0,
    former        INTEGER NOT NULL DEFAULT 0, -- 0, or the order it was given up in
    UNIQUE (deployment_id, port, former)
) WITHOUT ROWID;
INSERT INTO app_address_new (label, deployment_id, port, with_port)
SELECT label, deployment_id, port,
       instr(label || '-', '-' || port || '-') > 0
       AND EXISTS (SELECT 1 FROM app_address b WHERE b.deployment_id = a.deployment_id AND b.port <> a.port)
FROM app_address a;
DROP TABLE app_address;
ALTER TABLE app_address_new RENAME TO app_address;
