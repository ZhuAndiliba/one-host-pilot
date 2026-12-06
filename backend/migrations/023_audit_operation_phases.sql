-- 扩展审计结果，不改写既有流水。受理成功与实际完成分开记录。
ALTER TABLE audit_logs DROP CONSTRAINT IF EXISTS audit_logs_result_check;
ALTER TABLE audit_logs ADD CONSTRAINT audit_logs_result_check
    CHECK (result IN ('success', 'blocked', 'failed', 'confirmed', 'accepted', 'unconfirmed'));
