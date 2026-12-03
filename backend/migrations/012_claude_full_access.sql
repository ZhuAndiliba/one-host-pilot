-- Allow 'full_access' permission tier on claude_host_policies.
-- Strictly idempotent.

ALTER TABLE claude_host_policies
    DROP CONSTRAINT IF EXISTS claude_host_policies_permission_tier_check;

ALTER TABLE claude_host_policies
    ADD CONSTRAINT claude_host_policies_permission_tier_check
    CHECK (permission_tier IN ('disabled', 'read_only', 'confirm_write', 'auto_fix', 'full_access'));
