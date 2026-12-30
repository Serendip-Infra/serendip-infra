-- Spec 040 T009: who may still hold a link to set a password, so that giving
-- them a role can cancel it first. Never the link itself.
CREATE TABLE IF NOT EXISTS password_links (
    person     TEXT PRIMARY KEY,
    expires_at TEXT NOT NULL
);
