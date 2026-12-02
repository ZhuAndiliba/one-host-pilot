-- Phase 9 (P0): per-host credential labels, per-host SSH target configs, and
-- generic encrypted global plugin settings.

ALTER TABLE host_credentials
    ADD COLUMN IF NOT EXISTS label TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS plugin_settings (
    plugin_id           TEXT PRIMARY KEY,
    config_json         JSONB NOT NULL DEFAULT '{}'::jsonb,
    secrets_enc_json    JSONB NOT NULL DEFAULT '{}'::jsonb,
    secrets_masked_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    updated_by          TEXT NOT NULL DEFAULT '',
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS host_ssh_configs (
    host_id             TEXT PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE,
    ssh_host            TEXT NOT NULL DEFAULT '',
    ssh_port            INTEGER NOT NULL DEFAULT 22,
    ssh_user            TEXT NOT NULL DEFAULT 'root',
    pubkey_installed    BOOLEAN NOT NULL DEFAULT FALSE,
    last_test_status    TEXT NOT NULL DEFAULT 'unknown',
    last_test_error     TEXT NOT NULL DEFAULT '',
    last_tested_at      TIMESTAMPTZ,
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
