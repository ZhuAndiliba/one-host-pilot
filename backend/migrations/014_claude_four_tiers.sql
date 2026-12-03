-- Consolidate claude_host_policies permission tiers to 4 levels
-- ('disabled', 'read_only', 'confirm_write', 'full_access'), migrating any
-- existing 'auto_fix' rows to 'full_access'. Strictly idempotent.

UPDATE claude_host_policies
SET permission_tier = 'full_access', updated_at = NOW()
WHERE permission_tier = 'auto_fix';

ALTER TABLE claude_host_policies
    DROP CONSTRAINT IF EXISTS claude_host_policies_permission_tier_check;

ALTER TABLE claude_host_policies
    ADD CONSTRAINT claude_host_policies_permission_tier_check
    CHECK (permission_tier IN ('disabled', 'read_only', 'confirm_write', 'full_access'));
