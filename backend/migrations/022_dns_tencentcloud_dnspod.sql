-- Expand dns_provider_accounts.provider CHECK constraint to support Tencent Cloud
-- DNS (API 3.0) and legacy DNSPod Token accounts. Strictly idempotent.

ALTER TABLE dns_provider_accounts
    DROP CONSTRAINT IF EXISTS dns_provider_accounts_provider_check;

ALTER TABLE dns_provider_accounts
    ADD CONSTRAINT dns_provider_accounts_provider_check
    CHECK (provider IN ('cloudflare', 'aliyun', 'tencentcloud', 'dnspod'));
