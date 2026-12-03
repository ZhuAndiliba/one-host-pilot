-- Add built-in toggleable plugin `web-ssh` (SSH 网页终端). Strictly idempotent.

INSERT INTO plugin_configs (
    id, name, short_desc, category, category_label,
    contributes_json, default_enabled, enabled, disable_impact_note, sort_order
) VALUES (
    'web-ssh',
    'SSH 网页终端',
    '复用主控专用 Ed25519 SSH 密钥与主机 SSH 配置，在单机详情页提供交互式浏览器 SSH 终端会话并记录完整连接审计。',
    'security',
    '安全',
    '{"hostTabs":["SSH 终端"]}'::jsonb,
    TRUE,
    TRUE,
    '停用后隐藏单机「SSH 终端」页签并阻断网页终端连接接口，不影响宿主机 sshd 服务与已保存的主机 SSH 配置。',
    11
)
ON CONFLICT (id) DO NOTHING;
