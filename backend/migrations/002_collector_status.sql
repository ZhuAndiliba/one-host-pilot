-- Phase 4: persist per-collector readiness/restriction status so missing
-- inventory is reported as 缺测 rather than 0 items.

ALTER TABLE host_inventory_snapshots
    ADD COLUMN IF NOT EXISTS collector_status_json JSONB NOT NULL DEFAULT '{}'::jsonb;
