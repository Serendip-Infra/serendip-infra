-- Spec 034 (plan decision 4): the platform's HTTPS setting. One row; none
-- means the localhost default. Secrets (a DNS token, an uploaded key, the
-- ACME account key) are never here: only the name of the Secret that holds
-- the DNS provider's credentials. imported is a resource.ImportedCertificate
-- (names, fingerprint and dates); status a resource.HTTPSStatus (conditions,
-- the served certificates, the identity issuer last made current).
CREATE TABLE IF NOT EXISTS platform_https (
    id                          INTEGER PRIMARY KEY CHECK (id = 1),
    domain                      TEXT NOT NULL DEFAULT '',
    domain_source               TEXT NOT NULL,
    certificate_source          TEXT NOT NULL DEFAULT '',
    acme_directory              TEXT NOT NULL DEFAULT '',
    acme_email                  TEXT NOT NULL DEFAULT '',
    acme_dns_provider           TEXT NOT NULL DEFAULT '',
    acme_dns_credentials_secret TEXT NOT NULL DEFAULT '',
    acme_dns_settings           TEXT NOT NULL DEFAULT '{}',
    imported                    TEXT,
    generation                  INTEGER NOT NULL DEFAULT 0,
    observed_generation         INTEGER NOT NULL DEFAULT 0,
    status                      TEXT NOT NULL DEFAULT '{}',
    updated_by                  TEXT NOT NULL DEFAULT '',
    updated_at                  TEXT NOT NULL DEFAULT ''
);
