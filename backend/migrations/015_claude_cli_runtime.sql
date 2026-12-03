-- Add Claude Code CLI container runtime mode & session CLI persistence metadata.
-- Strictly idempotent.

ALTER TABLE claude_config
    ADD COLUMN IF NOT EXISTS runtime_mode TEXT NOT NULL DEFAULT 'claude-code'
        CHECK (runtime_mode IN ('claude-code', 'direct-api'));

ALTER TABLE claude_sessions
    ADD COLUMN IF NOT EXISTS cli_session_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS last_context_tokens BIGINT NOT NULL DEFAULT 0;
