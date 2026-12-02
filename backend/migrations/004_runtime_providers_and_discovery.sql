-- Phase 8: Runtime provider support (bt-project, bt-site) and real-host
-- asset discovery metadata columns.

ALTER TABLE deployment_instances
    DROP CONSTRAINT IF EXISTS deployment_instances_runtime_type_check;

ALTER TABLE deployment_instances
    ADD CONSTRAINT deployment_instances_runtime_type_check
    CHECK (runtime_type IN ('docker', 'systemd', 'bt-project', 'bt-site'));

ALTER TABLE deployment_instances
    ADD COLUMN IF NOT EXISTS managed_by TEXT NOT NULL DEFAULT '';

ALTER TABLE deployment_instances
    ADD COLUMN IF NOT EXISTS provider_meta_json JSONB NOT NULL DEFAULT '{}'::jsonb;

ALTER TABLE projects
    ADD COLUMN IF NOT EXISTS source TEXT NOT NULL DEFAULT 'manual';

ALTER TABLE business_services
    ADD COLUMN IF NOT EXISTS source TEXT NOT NULL DEFAULT 'manual';

ALTER TABLE registered_domains
    ADD COLUMN IF NOT EXISTS source TEXT NOT NULL DEFAULT 'manual';

ALTER TABLE hostname_endpoints
    ADD COLUMN IF NOT EXISTS source TEXT NOT NULL DEFAULT 'manual';

-- Update bt-panel plugin metadata to reflect its runtime provider & service
-- action contributions WITHOUT changing the user's current `enabled` state.
UPDATE plugin_configs
SET
    short_desc = '可选按主机绑定宝塔面板官方 API，作为运行时提供方纳管 Node/Go/Python 项目与站点，查看防火墙规则、计划任务与托管数据库，并经内核确认执行受控启停/日志/放行/备份操作。',
    contributes_json = '{"hostTabs":["宝塔面板"],"runtimeProviders":["bt-project","bt-site"],"serviceActions":["宝塔项目启停/日志"]}'::jsonb,
    updated_at = NOW()
WHERE id = 'bt-panel';
