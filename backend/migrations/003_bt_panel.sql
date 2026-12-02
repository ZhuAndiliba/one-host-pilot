-- Phase 6: 10th built-in plugin `bt-panel` (宝塔面板桥接) and per-host
-- encrypted Baota API bindings.

INSERT INTO plugin_configs (
    id, name, short_desc, category, category_label,
    contributes_json, default_enabled, enabled, disable_impact_note, sort_order
) VALUES (
    'bt-panel',
    '宝塔面板桥接',
    '可选按主机绑定宝塔面板官方 API，查看站点、带中文备注的防火墙规则、计划任务与托管数据库，并经内核确认执行受控启停/放行/备份操作。',
    'integration',
    '第三方桥接',
    '{"hostTabs":["宝塔面板"]}'::jsonb,
    FALSE,
    FALSE,
    '停用后隐藏单机「宝塔面板」页签并阻断桥接接口访问，已加密保存的主机绑定配置保留在数据库中不会删除，也不影响宿主机宝塔面板运行。',
    10
)
ON CONFLICT (id) DO NOTHING;

CREATE TABLE IF NOT EXISTS host_bt_bindings (
    host_id         TEXT PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE,
    panel_url       TEXT NOT NULL,
    api_key_enc     TEXT NOT NULL,
    api_key_masked  TEXT NOT NULL,
    skip_tls_verify BOOLEAN NOT NULL DEFAULT FALSE,
    bt_version      TEXT NOT NULL DEFAULT '',
    last_status     TEXT NOT NULL DEFAULT 'unknown',
    last_error      TEXT NOT NULL DEFAULT '',
    last_checked_at TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
