-- Declarative certificate deployment targets (managed host files, 1Panel sites,
-- and Baota panel sites) bound to managed certificates with cascade cleanup.
-- Strictly idempotent.

CREATE TABLE IF NOT EXISTS certificate_deploy_targets (
    id                        TEXT PRIMARY KEY,
    managed_certificate_id    TEXT NOT NULL REFERENCES managed_certificates(id) ON DELETE CASCADE,
    name                      TEXT NOT NULL,
    enabled                   BOOLEAN NOT NULL DEFAULT TRUE,
    target_type               TEXT NOT NULL
                              CHECK (target_type IN ('managed_host_file', 'one_panel_site', 'bt_panel_site')),
    host_id                   TEXT NOT NULL,
    config_json               JSONB NOT NULL DEFAULT '{}'::jsonb,
    last_deployed_fingerprint TEXT NOT NULL DEFAULT '',
    status                    TEXT NOT NULL DEFAULT 'idle'
                              CHECK (status IN ('idle', 'synced', 'pending_retry', 'blocked_disconnected', 'failed')),
    last_deployed_at          TIMESTAMPTZ,
    last_error                TEXT NOT NULL DEFAULT '',
    created_at                TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at                TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_cert_deploy_targets_cert_id
    ON certificate_deploy_targets (managed_certificate_id, created_at ASC, id ASC);

CREATE INDEX IF NOT EXISTS idx_cert_deploy_targets_host_status
    ON certificate_deploy_targets (host_id, status);

CREATE INDEX IF NOT EXISTS idx_certificate_runs_cert_target_started
    ON certificate_runs (certificate_id, target_id, started_at DESC, id DESC);
