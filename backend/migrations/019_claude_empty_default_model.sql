-- Remove hardcoded default Claude model on fresh/unconfigured installations.
-- Existing configured installations (api_key_enc <> '') preserve the user's chosen model.
ALTER TABLE claude_config
    ALTER COLUMN default_model SET DEFAULT '';

UPDATE claude_config
SET default_model = ''
WHERE id = 'default'
  AND api_key_enc = ''
  AND default_model = 'claude-sonnet-4-6';
