-- Add api_format ('anthropic' | 'openai') to claude_config.
-- Strictly idempotent.

ALTER TABLE claude_config
    ADD COLUMN IF NOT EXISTS api_format TEXT NOT NULL DEFAULT 'anthropic'
        CHECK (api_format IN ('anthropic', 'openai'));
