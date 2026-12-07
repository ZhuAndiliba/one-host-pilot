-- Declarative managed certificates, per-domain DNS-01/CNAME delegation rules,
-- encrypted PEM persistence, and certificate execution run history.
-- Strictly idempotent.

CREATE TABLE IF NOT EXISTS managed_certificates (
    id                      TEXT PRIMARY KEY,
    name                    TEXT NOT NULL,
    acme_account_id         TEXT NOT NULL REFERENCES acme_accounts(id) ON DELETE RESTRICT,
    domains_json            JSONB NOT NULL DEFAULT '[]'::jsonb,
    registered_domain_id    TEXT NOT NULL DEFAULT '',
    hostname_endpoint_id    TEXT NOT NULL DEFAULT '',
    key_algorithm           TEXT NOT NULL DEFAULT 'ec256'
                            CHECK (key_algorithm IN ('ec256', 'rsa2048', 'rsa4096')),
    validation_mode         TEXT NOT NULL DEFAULT 'direct'
                            CHECK (validation_mode IN ('direct', 'cname_delegation')),
    default_dns_account_id  TEXT NOT NULL DEFAULT '',
    delegation_target_fqdn  TEXT NOT NULL DEFAULT '',
    validation_rules_json   JSONB NOT NULL DEFAULT '[]'::jsonb,
    auto_renew              BOOLEAN NOT NULL DEFAULT TRUE,
    renew_before_days       INTEGER NOT NULL DEFAULT 30
                            CHECK (renew_before_days >= 1 AND renew_before_days <= 90),
    status                  TEXT NOT NULL DEFAULT 'pending'
                            CHECK (status IN ('pending', 'issuing', 'issued', 'renew_due', 'failed')),
    cert_serial             TEXT NOT NULL DEFAULT '',
    cert_fingerprint        TEXT NOT NULL DEFAULT '',
    cert_issuer             TEXT NOT NULL DEFAULT '',
    cert_not_before         TIMESTAMPTZ,
    cert_not_after          TIMESTAMPTZ,
    cert_sans_json          JSONB NOT NULL DEFAULT '[]'::jsonb,
    fullchain_pem_enc       TEXT NOT NULL DEFAULT '',
    privkey_pem_enc         TEXT NOT NULL DEFAULT '',
    last_issued_at          TIMESTAMPTZ,
    last_error              TEXT NOT NULL DEFAULT '',
    consecutive_failures    INTEGER NOT NULL DEFAULT 0,
    next_retry_at           TIMESTAMPTZ,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_managed_certificates_acme_account
    ON managed_certificates (acme_account_id);

CREATE INDEX IF NOT EXISTS idx_managed_certificates_status_not_after
    ON managed_certificates (status, cert_not_after ASC);

CREATE TABLE IF NOT EXISTS certificate_runs (
    id                      TEXT PRIMARY KEY,
    certificate_id          TEXT NOT NULL REFERENCES managed_certificates(id) ON DELETE CASCADE,
    target_id               TEXT NOT NULL DEFAULT '',
    target_name             TEXT NOT NULL DEFAULT '',
    action                  TEXT NOT NULL
                            CHECK (action IN ('issue', 'renew', 'deploy', 'catchup_deploy')),
    trigger_source          TEXT NOT NULL DEFAULT 'manual',
    actor                   TEXT NOT NULL DEFAULT 'admin',
    status                  TEXT NOT NULL
                            CHECK (status IN ('running', 'success', 'failed', 'blocked')),
    summary                 TEXT NOT NULL DEFAULT '',
    output                  TEXT NOT NULL DEFAULT '',
    error_message           TEXT NOT NULL DEFAULT '',
    cert_fingerprint        TEXT NOT NULL DEFAULT '',
    started_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    finished_at             TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_certificate_runs_cert_started
    ON certificate_runs (certificate_id, started_at DESC, id DESC);
