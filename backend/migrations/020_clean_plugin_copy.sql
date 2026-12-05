-- Clean user-facing plugin descriptions and hostname_endpoints default disclaimer.
-- Strictly idempotent and preserves user-configured plugin enabled states.

UPDATE plugin_configs
SET
    short_desc = '为面板启用手绘双笔 SVG 墨线、活页点阵纸面、硬偏移纸片阴影与荧光笔高亮；停用后自动恢复默认主题。',
    disable_impact_note = '停用后立即恢复默认主题，仅切换界面外观层，不删除任何业务数据或审计记录，也不影响宿主机服务。',
    updated_at = NOW()
WHERE id = 'looseleaf-theme';

UPDATE plugin_configs
SET
    short_desc = '按主机绑定宝塔面板 API，管理站点与 Node/Go/Python 项目、防火墙规则、计划任务及数据库备份，支持启停、查看日志与放行操作。',
    disable_impact_note = '停用后隐藏单机「宝塔面板」页签并阻断桥接接口访问，已加密保存的主机绑定配置保留在数据库中不会删除，也不影响宿主机宝塔面板运行。',
    updated_at = NOW()
WHERE id = 'bt-panel';

UPDATE plugin_configs
SET
    name = 'Claude AI 助手',
    short_desc = '内置 AI 运维助手，支持全局与单机排查，按主机权限等级执行运维操作并保留完整会话与审计记录。',
    updated_at = NOW()
WHERE id = 'claude';

ALTER TABLE hostname_endpoints
    ALTER COLUMN single_point_disclaimer SET DEFAULT '主控单点观测';

UPDATE hostname_endpoints
SET
    single_point_disclaimer = '主控单点观测',
    updated_at = NOW()
WHERE single_point_disclaimer = '仅代表控制面主节点单点观测结果，不代表全球或全部运营商网络视角。';
