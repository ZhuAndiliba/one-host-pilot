-- Add optional note (备注) column to dns_provider_accounts. Strictly idempotent.

ALTER TABLE dns_provider_accounts
    ADD COLUMN IF NOT EXISTS note TEXT NOT NULL DEFAULT '';
