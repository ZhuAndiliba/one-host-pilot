-- Singleton table storing first-run onboarding progress, DB-backed default
-- probe server URL override, and optional PBKDF2-HMAC-SHA256 admin key hash.
-- Strictly idempotent: existing instances with >= 1 host are auto-marked
-- completed so upgrades never lock existing deployments into the wizard.

CREATE TABLE IF NOT EXISTS system_onboarding (
    id                   SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    completed_at         TIMESTAMPTZ,
    current_step         INT NOT NULL DEFAULT 1,
    probe_server_url     TEXT NOT NULL DEFAULT '',
    admin_key_hash       TEXT NOT NULL DEFAULT '',
    admin_key_updated_at TIMESTAMPTZ,
    skipped_steps        JSONB NOT NULL DEFAULT '[]'::jsonb,
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO system_onboarding (
    id, completed_at, current_step, probe_server_url, admin_key_hash, skipped_steps, updated_at
)
VALUES (
    1,
    CASE WHEN EXISTS (SELECT 1 FROM hosts LIMIT 1) THEN NOW() ELSE NULL END,
    1,
    '',
    '',
    '[]'::jsonb,
    NOW()
)
ON CONFLICT (id) DO NOTHING;
