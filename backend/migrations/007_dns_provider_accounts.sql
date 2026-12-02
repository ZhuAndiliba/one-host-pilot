-- Multi-account Cloudflare & Aliyun DNS provider credentials and per-domain
-- account attribution. Strictly idempotent.

CREATE TABLE IF NOT EXISTS dns_provider_accounts (
    id                  TEXT PRIMARY KEY,
    provider            TEXT NOT NULL CHECK (provider IN ('cloudflare', 'aliyun')),
    name                TEXT NOT NULL,
    enabled             BOOLEAN NOT NULL DEFAULT TRUE,
    secrets_enc_json    JSONB NOT NULL DEFAULT '{}'::jsonb,
    secrets_masked_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    last_tested_at      TIMESTAMPTZ,
    last_test_ok        BOOLEAN,
    last_test_message   TEXT NOT NULL DEFAULT '',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_dns_provider_accounts_provider
    ON dns_provider_accounts (provider, created_at);

ALTER TABLE registered_domains
    ADD COLUMN IF NOT EXISTS provider_account_id TEXT NOT NULL DEFAULT '';

ALTER TABLE registered_domains
    ADD COLUMN IF NOT EXISTS provider_account_name TEXT NOT NULL DEFAULT '';
