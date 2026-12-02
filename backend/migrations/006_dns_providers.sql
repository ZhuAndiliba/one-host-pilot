-- Phase 13 / P2 Stage 1: Aliyun DNS & Cloudflare Domain/DNS Provider Integration.
-- All statements are strictly idempotent.

ALTER TABLE registered_domains
    ADD COLUMN IF NOT EXISTS provider TEXT NOT NULL DEFAULT '';

ALTER TABLE registered_domains
    ADD COLUMN IF NOT EXISTS provider_zone_id TEXT NOT NULL DEFAULT '';

ALTER TABLE registered_domains
    ADD COLUMN IF NOT EXISTS last_synced_at TIMESTAMPTZ;

ALTER TABLE registered_domains
    ADD COLUMN IF NOT EXISTS sync_error TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS domain_dns_records (
    id                   TEXT PRIMARY KEY,
    registered_domain_id TEXT NOT NULL REFERENCES registered_domains(id) ON DELETE CASCADE,
    provider             TEXT NOT NULL DEFAULT '',
    provider_record_id   TEXT NOT NULL DEFAULT '',
    fqdn                 TEXT NOT NULL,
    rr                   TEXT NOT NULL DEFAULT '@',
    record_type          TEXT NOT NULL,
    content              TEXT NOT NULL,
    ttl                  INTEGER NOT NULL DEFAULT 600,
    proxied              BOOLEAN,
    priority             INTEGER,
    line                 TEXT NOT NULL DEFAULT '',
    status               TEXT NOT NULL DEFAULT 'active',
    remark               TEXT NOT NULL DEFAULT '',
    synced_at            TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (registered_domain_id, provider, provider_record_id)
);

CREATE INDEX IF NOT EXISTS idx_domain_dns_records_domain
    ON domain_dns_records (registered_domain_id, record_type, fqdn);
