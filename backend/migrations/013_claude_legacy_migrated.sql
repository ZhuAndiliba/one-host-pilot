-- Track one-time legacy plugin_settings('claude') migration state on claude_config.
-- Strictly idempotent.

ALTER TABLE claude_config
    ADD COLUMN IF NOT EXISTS legacy_migrated BOOLEAN NOT NULL DEFAULT FALSE;
