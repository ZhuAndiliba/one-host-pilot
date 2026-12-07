-- Support fast batched retention pruning on host_metric_snapshots by received_at,
-- and persist optional UI-configured retention override (NULL = follow env default).
CREATE INDEX IF NOT EXISTS idx_host_metric_snapshots_received_at
    ON host_metric_snapshots (received_at);

ALTER TABLE system_onboarding
    ADD COLUMN IF NOT EXISTS metric_retention_days INT;
