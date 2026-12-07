-- DB-backed AI capability permission matrix (per-tool auto/confirm/deny overrides)
-- and dynamic SSH command / read-only directory rules for Claude AI operations.
-- Strictly idempotent.

CREATE TABLE IF NOT EXISTS claude_tool_policies (
    tool_name  TEXT PRIMARY KEY,
    mode       TEXT NOT NULL CHECK (mode IN ('auto', 'confirm', 'deny')),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS claude_command_rules (
    id         TEXT PRIMARY KEY,
    rule_type  TEXT NOT NULL CHECK (rule_type IN ('builtin_cmd_override', 'custom_allow_cmd', 'readonly_root', 'custom_deny')),
    pattern    TEXT NOT NULL,
    action     TEXT NOT NULL DEFAULT 'allow_auto' CHECK (action IN ('allow_auto', 'require_confirm', 'deny')),
    enabled    BOOLEAN NOT NULL DEFAULT TRUE,
    note       TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (rule_type, pattern)
);

CREATE INDEX IF NOT EXISTS idx_claude_command_rules_type
    ON claude_command_rules (rule_type, created_at ASC);
