-- Phase: Semantic DNS observation status for hostname_endpoints (matched, proxied, origin_exposed, unverified, mismatch, unresolved, unknown).
-- Strictly idempotent.

ALTER TABLE endpoint_observations
    ADD COLUMN IF NOT EXISTS dns_status TEXT NOT NULL DEFAULT '';
