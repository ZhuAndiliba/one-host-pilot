-- Phase 14: Extend generic encrypted plugin_settings with multi-scope support
-- (global or per-host) and full-document AES-256-GCM encrypted_config storage.
-- Strictly idempotent and 100% backward compatible with 005_settings_and_credentials.sql.

CREATE TABLE IF NOT EXISTS plugin_settings (
    plugin_id           TEXT NOT NULL,
    scope_host_id       TEXT NOT NULL DEFAULT 'global',
    encrypted_config    TEXT NOT NULL DEFAULT '',
    config_json         JSONB NOT NULL DEFAULT '{}'::jsonb,
    secrets_enc_json    JSONB NOT NULL DEFAULT '{}'::jsonb,
    secrets_masked_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_by          TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (plugin_id, scope_host_id)
);

ALTER TABLE plugin_settings
    ADD COLUMN IF NOT EXISTS scope_host_id TEXT NOT NULL DEFAULT 'global';

ALTER TABLE plugin_settings
    ADD COLUMN IF NOT EXISTS encrypted_config TEXT NOT NULL DEFAULT '';

-- Upgrade legacy single-column PRIMARY KEY (plugin_id) to composite
-- PRIMARY KEY (plugin_id, scope_host_id) without dropping or altering existing rows.
DO $$
DECLARE
    pk_name TEXT;
BEGIN
    SELECT c.conname INTO pk_name
    FROM pg_constraint c
    JOIN pg_class t ON t.oid = c.conrelid
    JOIN pg_namespace n ON n.oid = t.relnamespace
    WHERE n.nspname = current_schema()
      AND t.relname = 'plugin_settings'
      AND c.contype = 'p'
      AND array_length(c.conkey, 1) = 1;

    IF pk_name IS NOT NULL THEN
        EXECUTE format('ALTER TABLE plugin_settings DROP CONSTRAINT %I', pk_name);
        ALTER TABLE plugin_settings ADD CONSTRAINT plugin_settings_pkey PRIMARY KEY (plugin_id, scope_host_id);
    END IF;
END $$;
