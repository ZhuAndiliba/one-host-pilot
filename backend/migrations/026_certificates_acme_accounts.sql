-- Encrypted multi-ACME account persistence and shared DNS account certificate
-- reference tracking for the certificates plugin. Strictly idempotent.

CREATE TABLE IF NOT EXISTS acme_accounts (
    id                  TEXT PRIMARY KEY,
    name                TEXT NOT NULL,
    ca_provider         TEXT NOT NULL CHECK (ca_provider IN (
                            'letsencrypt',
                            'letsencrypt_staging',
                            'zerossl',
                            'google',
                            'custom'
                        )),
    directory_url       TEXT NOT NULL,
    email               TEXT NOT NULL,
    eab_kid             TEXT NOT NULL DEFAULT '',
    eab_hmac_key_enc    TEXT NOT NULL DEFAULT '',
    eab_hmac_key_masked TEXT NOT NULL DEFAULT '',
    account_key_enc     TEXT NOT NULL,
    account_key_masked  TEXT NOT NULL DEFAULT '',
    account_uri         TEXT NOT NULL DEFAULT '',
    is_default          BOOLEAN NOT NULL DEFAULT FALSE,
    status              TEXT NOT NULL DEFAULT 'ready'
                        CHECK (status IN ('ready', 'registered', 'error')),
    last_error          TEXT NOT NULL DEFAULT '',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_acme_accounts_provider_created
    ON acme_accounts (ca_provider, created_at ASC);

CREATE UNIQUE INDEX IF NOT EXISTS idx_acme_accounts_single_default
    ON acme_accounts (is_default)
    WHERE is_default = TRUE;

CREATE TABLE IF NOT EXISTS dns_account_certificate_refs (
    account_id          TEXT NOT NULL REFERENCES dns_provider_accounts(id) ON DELETE RESTRICT,
    certificate_id      TEXT NOT NULL,
    certificate_name    TEXT NOT NULL DEFAULT '',
    usage               TEXT NOT NULL DEFAULT 'default'
                        CHECK (usage IN ('default', 'direct', 'cname_delegation')),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (account_id, certificate_id, usage)
);

CREATE INDEX IF NOT EXISTS idx_dns_account_certificate_refs_cert
    ON dns_account_certificate_refs (certificate_id);
