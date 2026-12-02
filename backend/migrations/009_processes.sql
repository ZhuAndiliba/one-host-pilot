-- Persist optional read-only process snapshot from ohp-probe as a fallback
-- when live SSH inspection is not configured on a remote node.

ALTER TABLE host_inventory_snapshots
    ADD COLUMN IF NOT EXISTS processes_json JSONB NOT NULL DEFAULT '[]'::jsonb;
