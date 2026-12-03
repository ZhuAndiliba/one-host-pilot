-- Native Claude AI Control Plane core tables & session/message extensions.
-- All statements are strictly idempotent. Legacy `claude` row in plugin_configs
-- is intentionally preserved for backward compatibility.

ALTER TABLE claude_sessions
    ADD COLUMN IF NOT EXISTS model TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS thinking_effort TEXT NOT NULL DEFAULT 'medium',
    ADD COLUMN IF NOT EXISTS total_input_tokens BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS total_output_tokens BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS tool_call_count INT NOT NULL DEFAULT 0;

ALTER TABLE claude_messages
    ADD COLUMN IF NOT EXISTS thinking_text TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS tool_calls_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS status TEXT NOT NULL DEFAULT 'done',
    ADD COLUMN IF NOT EXISTS error_message TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS model TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS thinking_effort TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS input_tokens BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS output_tokens BIGINT NOT NULL DEFAULT 0;

CREATE TABLE IF NOT EXISTS claude_config (
    id                       TEXT PRIMARY KEY DEFAULT 'default',
    base_url                 TEXT NOT NULL DEFAULT 'https://api.anthropic.com',
    api_key_enc              TEXT NOT NULL DEFAULT '',
    auth_header_mode         TEXT NOT NULL DEFAULT 'x-api-key',
    default_model            TEXT NOT NULL DEFAULT 'claude-sonnet-4-6',
    custom_models_json       JSONB NOT NULL DEFAULT '[]'::jsonb,
    thinking_effort          TEXT NOT NULL DEFAULT 'medium',
    show_thinking            BOOLEAN NOT NULL DEFAULT TRUE,
    max_tokens               INT NOT NULL DEFAULT 8192,
    max_tool_steps           INT NOT NULL DEFAULT 15,
    timeout_sec              INT NOT NULL DEFAULT 120,
    custom_system_prompt     TEXT NOT NULL DEFAULT '',
    global_write_kill_switch BOOLEAN NOT NULL DEFAULT FALSE,
    updated_at               TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO claude_config (id) VALUES ('default') ON CONFLICT (id) DO NOTHING;

CREATE TABLE IF NOT EXISTS claude_host_policies (
    host_id                TEXT PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE,
    permission_tier        TEXT NOT NULL DEFAULT 'read_only'
                           CHECK (permission_tier IN ('disabled', 'read_only', 'confirm_write', 'auto_fix')),
    debug_shell_enabled    BOOLEAN NOT NULL DEFAULT FALSE,
    debug_shell_expires_at TIMESTAMPTZ,
    host_note              TEXT NOT NULL DEFAULT '',
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS claude_approvals (
    id           TEXT PRIMARY KEY,
    session_id   TEXT NOT NULL REFERENCES claude_sessions(id) ON DELETE CASCADE,
    message_id   TEXT NOT NULL,
    tool_call_id TEXT NOT NULL,
    host_id      TEXT NOT NULL,
    host_name    TEXT NOT NULL DEFAULT '',
    tool_name    TEXT NOT NULL,
    summary      TEXT NOT NULL DEFAULT '',
    args_json    JSONB NOT NULL DEFAULT '{}'::jsonb,
    diff_before  TEXT NOT NULL DEFAULT '',
    diff_after   TEXT NOT NULL DEFAULT '',
    status       TEXT NOT NULL DEFAULT 'pending'
                 CHECK (status IN ('pending', 'approved', 'rejected', 'expired')),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    decided_at   TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_claude_approvals_session_status
    ON claude_approvals (session_id, status);
