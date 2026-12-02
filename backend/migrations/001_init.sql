-- One-Host Pilot (OH Pilot) Phase 2 initial PostgreSQL schema.
-- All statements are idempotent (CREATE TABLE/INDEX IF NOT EXISTS, ON CONFLICT DO NOTHING).

-- ============================================================================
-- 1. Hosts, Per-Host Credentials, Metric & Inventory Snapshots, Anomalies
-- ============================================================================

CREATE TABLE IF NOT EXISTS hosts (
    id                      TEXT PRIMARY KEY,
    name                    TEXT NOT NULL,
    hostname                TEXT NOT NULL DEFAULT '',
    region                  TEXT NOT NULL DEFAULT '',
    provider                TEXT NOT NULL DEFAULT '',
    os                      TEXT NOT NULL DEFAULT '',
    kernel                  TEXT NOT NULL DEFAULT '',
    ip                      TEXT NOT NULL DEFAULT '',
    role                    TEXT NOT NULL DEFAULT '',
    probe_status            TEXT NOT NULL DEFAULT 'disconnected'
                            CHECK (probe_status IN ('online', 'stale', 'disconnected')),
    last_sample_at          TIMESTAMPTZ,
    last_sample_changed_at  TIMESTAMPTZ,
    last_payload_digest     TEXT NOT NULL DEFAULT '',
    is_repeated_sample      BOOLEAN NOT NULL DEFAULT FALSE,
    probe_version           TEXT NOT NULL DEFAULT '',
    boot_id                 TEXT NOT NULL DEFAULT '',
    last_seq                BIGINT NOT NULL DEFAULT 0,
    probe_note              TEXT NOT NULL DEFAULT '',
    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS host_credentials (
    credential_id   TEXT PRIMARY KEY,
    host_id         TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    token_hash      TEXT NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_used_at    TIMESTAMPTZ,
    revoked_at      TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_host_credentials_host_id
    ON host_credentials (host_id);

CREATE INDEX IF NOT EXISTS idx_host_credentials_active
    ON host_credentials (host_id, credential_id)
    WHERE revoked_at IS NULL;

-- Metric columns are intentionally nullable with NO default 0 (缺测 != 0%).
CREATE TABLE IF NOT EXISTS host_metric_snapshots (
    id                  BIGSERIAL PRIMARY KEY,
    host_id             TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    collected_at        TIMESTAMPTZ NOT NULL,
    received_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    seq                 BIGINT NOT NULL DEFAULT 0,
    boot_id             TEXT NOT NULL DEFAULT '',
    payload_digest      TEXT NOT NULL DEFAULT '',
    is_repeated_sample  BOOLEAN NOT NULL DEFAULT FALSE,
    cpu_pct             DOUBLE PRECISION,
    mem_used_gb         DOUBLE PRECISION,
    mem_total_gb        DOUBLE PRECISION,
    load1               DOUBLE PRECISION,
    disk_max_pct        DOUBLE PRECISION,
    net_rx_mbps         DOUBLE PRECISION,
    net_tx_mbps         DOUBLE PRECISION,
    uptime_days         DOUBLE PRECISION
);

CREATE INDEX IF NOT EXISTS idx_host_metric_snapshots_host_received
    ON host_metric_snapshots (host_id, received_at DESC);

CREATE INDEX IF NOT EXISTS idx_host_metric_snapshots_host_collected
    ON host_metric_snapshots (host_id, collected_at DESC);

-- Latest read-only inventory per host; frozen on disconnect.
CREATE TABLE IF NOT EXISTS host_inventory_snapshots (
    host_id                 TEXT PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE,
    collected_at            TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    payload_digest          TEXT NOT NULL DEFAULT '',
    disks_json              JSONB NOT NULL DEFAULT '[]'::jsonb,
    systemd_units_json      JSONB NOT NULL DEFAULT '[]'::jsonb,
    docker_containers_json  JSONB NOT NULL DEFAULT '[]'::jsonb,
    listening_ports_json    JSONB NOT NULL DEFAULT '[]'::jsonb,
    firewall_rules_json     JSONB NOT NULL DEFAULT '[]'::jsonb,
    nginx_sites_json        JSONB NOT NULL DEFAULT '[]'::jsonb,
    ssh_keys_json           JSONB NOT NULL DEFAULT '[]'::jsonb,
    ssh_policy_json         JSONB NOT NULL DEFAULT '{}'::jsonb
);

-- Unresolved anomalies MUST be preserved when a host disconnects (断联 != 故障恢复).
CREATE TABLE IF NOT EXISTS host_anomalies (
    id                          TEXT PRIMARY KEY,
    host_id                     TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    severity                    TEXT NOT NULL CHECK (severity IN ('critical', 'warning', 'info')),
    title                       TEXT NOT NULL,
    brief                       TEXT NOT NULL DEFAULT '',
    plugin_id                   TEXT NOT NULL,
    target_tab                  TEXT NOT NULL,
    target_object_id            TEXT NOT NULL,
    target_label                TEXT NOT NULL DEFAULT '',
    detected_at                 TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_seen_at                TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    acknowledged_at             TIMESTAMPTZ,
    resolved_at                 TIMESTAMPTZ,
    persisted_before_disconnect BOOLEAN NOT NULL DEFAULT FALSE
);

CREATE INDEX IF NOT EXISTS idx_host_anomalies_host_active
    ON host_anomalies (host_id, resolved_at);

CREATE UNIQUE INDEX IF NOT EXISTS idx_host_anomalies_active_target
    ON host_anomalies (host_id, target_tab, target_object_id)
    WHERE resolved_at IS NULL;

-- ============================================================================
-- 2. Projects, Business Services, Deployment Instances
-- ============================================================================

CREATE TABLE IF NOT EXISTS projects (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    code        TEXT NOT NULL UNIQUE,
    owner       TEXT NOT NULL DEFAULT '',
    environment TEXT NOT NULL DEFAULT 'production'
                CHECK (environment IN ('production', 'staging', 'shared-infra')),
    description TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS business_services (
    id                      TEXT PRIMARY KEY,
    project_id              TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    name                    TEXT NOT NULL,
    summary                 TEXT NOT NULL DEFAULT '',
    tier                    TEXT NOT NULL DEFAULT 'standard'
                            CHECK (tier IN ('critical', 'standard', 'edge', 'batch')),
    runtime_rollup_status   TEXT NOT NULL DEFAULT 'unknown'
                            CHECK (runtime_rollup_status IN ('healthy', 'degraded', 'down', 'unknown')),
    entry_check_json        JSONB NOT NULL DEFAULT '{}'::jsonb,
    ops_note                TEXT NOT NULL DEFAULT '',
    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_business_services_project_id
    ON business_services (project_id);

CREATE TABLE IF NOT EXISTS deployment_instances (
    id                  TEXT PRIMARY KEY,
    service_id          TEXT NOT NULL REFERENCES business_services(id) ON DELETE CASCADE,
    host_id             TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    runtime_type        TEXT NOT NULL CHECK (runtime_type IN ('docker', 'systemd')),
    target_object_id    TEXT NOT NULL,
    process_name        TEXT NOT NULL DEFAULT '',
    status              TEXT NOT NULL DEFAULT 'unknown'
                        CHECK (status IN ('running', 'exited', 'restarting', 'failed', 'unknown')),
    version             TEXT NOT NULL DEFAULT '',
    port                INTEGER NOT NULL DEFAULT 0,
    note                TEXT NOT NULL DEFAULT '',
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (host_id, runtime_type, target_object_id)
);

CREATE INDEX IF NOT EXISTS idx_deployment_instances_service_id
    ON deployment_instances (service_id);

CREATE INDEX IF NOT EXISTS idx_deployment_instances_host_id
    ON deployment_instances (host_id);

-- ============================================================================
-- 3. Registered Domains, Hostname Endpoints, Single-Point Observations
-- ============================================================================

CREATE TABLE IF NOT EXISTS registered_domains (
    id                  TEXT PRIMARY KEY,
    domain              TEXT NOT NULL UNIQUE,
    registrar           TEXT NOT NULL DEFAULT '',
    auto_renew          BOOLEAN NOT NULL DEFAULT TRUE,
    registered_at       TIMESTAMPTZ,
    expires_at          TIMESTAMPTZ,
    nameservers_json    JSONB NOT NULL DEFAULT '[]'::jsonb,
    dnssec              BOOLEAN NOT NULL DEFAULT FALSE,
    status              TEXT NOT NULL DEFAULT 'active'
                        CHECK (status IN ('active', 'expiring_soon', 'manual_renew')),
    owner_note          TEXT NOT NULL DEFAULT '',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS hostname_endpoints (
    id                      TEXT PRIMARY KEY,
    fqdn                    TEXT NOT NULL UNIQUE,
    registered_domain_id    TEXT NOT NULL REFERENCES registered_domains(id) ON DELETE CASCADE,
    record_type             TEXT NOT NULL DEFAULT 'A' CHECK (record_type IN ('A', 'AAAA', 'CNAME')),
    expected_value          TEXT NOT NULL DEFAULT '',
    linked_service_id       TEXT REFERENCES business_services(id) ON DELETE SET NULL,
    linked_host_id          TEXT REFERENCES hosts(id) ON DELETE SET NULL,
    linked_nginx_site_id    TEXT,
    single_point_disclaimer TEXT NOT NULL DEFAULT '仅代表控制面主节点单点观测结果，不代表全球或全部运营商网络视角。',
    diagnostic_note         TEXT NOT NULL DEFAULT '',
    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_hostname_endpoints_domain_id
    ON hostname_endpoints (registered_domain_id);

CREATE INDEX IF NOT EXISTS idx_hostname_endpoints_service_id
    ON hostname_endpoints (linked_service_id);

CREATE INDEX IF NOT EXISTS idx_hostname_endpoints_host_id
    ON hostname_endpoints (linked_host_id);

CREATE TABLE IF NOT EXISTS endpoint_observations (
    id              BIGSERIAL PRIMARY KEY,
    endpoint_id     TEXT NOT NULL REFERENCES hostname_endpoints(id) ON DELETE CASCADE,
    observed_value  TEXT,
    dns_match       BOOLEAN NOT NULL DEFAULT FALSE,
    observed_from   TEXT NOT NULL DEFAULT '',
    observed_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    tls_status      TEXT NOT NULL DEFAULT 'none'
                    CHECK (tls_status IN ('valid', 'expiring', 'error', 'none')),
    tls_issuer      TEXT NOT NULL DEFAULT '',
    tls_expires_at  TIMESTAMPTZ,
    tls_days_left   INTEGER,
    http_status     INTEGER,
    http_latency_ms INTEGER,
    endpoint_health TEXT NOT NULL DEFAULT 'unknown'
                    CHECK (endpoint_health IN ('ok', 'degraded', 'error', 'unknown'))
);

CREATE INDEX IF NOT EXISTS idx_endpoint_observations_endpoint_observed
    ON endpoint_observations (endpoint_id, observed_at DESC);

-- ============================================================================
-- 4. Microkernel Plugin Configs, Append-Only Audit Logs, Claude Sessions
-- ============================================================================

CREATE TABLE IF NOT EXISTS plugin_configs (
    id                  TEXT PRIMARY KEY,
    name                TEXT NOT NULL,
    short_desc          TEXT NOT NULL DEFAULT '',
    category            TEXT NOT NULL,
    category_label      TEXT NOT NULL DEFAULT '',
    contributes_json    JSONB NOT NULL DEFAULT '{}'::jsonb,
    default_enabled     BOOLEAN NOT NULL DEFAULT TRUE,
    enabled             BOOLEAN NOT NULL DEFAULT TRUE,
    disable_impact_note TEXT NOT NULL DEFAULT '',
    sort_order          INTEGER NOT NULL DEFAULT 0,
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Seed the 9 built-in plugins: 8 functional (enabled=true) + looseleaf-theme (enabled=false).
INSERT INTO plugin_configs (
    id, name, short_desc, category, category_label,
    contributes_json, default_enabled, enabled, disable_impact_note, sort_order
) VALUES
(
    'monitoring',
    '监控与磁盘',
    '只读探针指标、采样新鲜度判定与去重后的真实挂载点容量监控',
    'observability',
    '可观测性',
    '{"cardSummaries":["CPU / 内存 / 负载等宽读数","最高磁盘使用率","旧样本与缺测状态角标"],"hostTabs":["监控与磁盘"]}'::jsonb,
    TRUE,
    TRUE,
    '停用后隐藏卡片读数摘要与单机「监控与磁盘」页签，不删除历史指标，也不停止宿主机探针上报。',
    1
),
(
    'systemd',
    'systemd 服务',
    '托管单元状态、最近 journald 日志查看与经确认的重载/重启操作',
    'runtime',
    '运行时',
    '{"cardSummaries":["异常 systemd 单元直达"],"hostTabs":["systemd"]}'::jsonb,
    TRUE,
    TRUE,
    '停用后隐藏单机「systemd」页签，不触碰宿主机任何 systemd 单元运行状态。',
    2
),
(
    'docker',
    'Docker 容器',
    '容器状态、健康检查、重启计数、日志预览与经确认的容器重启',
    'runtime',
    '运行时',
    '{"cardSummaries":["退出/重启容器直达"],"hostTabs":["Docker"]}'::jsonb,
    TRUE,
    TRUE,
    '停用后隐藏单机「Docker」页签，不影响宿主机容器编排与现有服务映射数据。',
    3
),
(
    'network',
    '网络与防火墙',
    '监听端口暴露面审计与 UFW / nftables 规则开关管理',
    'edge',
    '网络与边缘',
    '{"hostTabs":["网络与防火墙"]}'::jsonb,
    TRUE,
    TRUE,
    '停用后隐藏单机「网络与防火墙」页签，宿主机现有防火墙规则保持不变。',
    4
),
(
    'nginx',
    'Nginx 站点',
    '反代站点健康状态、上游连通性、TLS 证书剩余天数与配置重载',
    'edge',
    '网络与边缘',
    '{"cardSummaries":["502 异常与证书临期直达"],"hostTabs":["Nginx"]}'::jsonb,
    TRUE,
    TRUE,
    '停用后隐藏单机「Nginx」页签，保留域名入口与服务关联元数据，不影响 Nginx 进程。',
    5
),
(
    'domains',
    '域名资产',
    '分离管理注册域到期续费与主机名入口 DNS 单点观测、TLS 与 HTTP 检查',
    'edge',
    '网络与边缘',
    '{"navItems":["域名资产"]}'::jsonb,
    TRUE,
    TRUE,
    '停用后隐藏侧边栏「域名资产」入口，旧链接将显示已停用提示，不删除域名记录。',
    6
),
(
    'ssh',
    'SSH 与公钥',
    '主机授权公钥生命周期管理与 sshd / fail2ban 安全基线审计',
    'security',
    '安全基线',
    '{"hostTabs":["SSH 与公钥"]}'::jsonb,
    TRUE,
    TRUE,
    '停用后隐藏单机「SSH 与公钥」页签，不修改目标主机的 authorized_keys 与 sshd_config。',
    7
),
(
    'claude',
    'Claude 只读排查',
    '主服务器侧只读排查抽屉，严格按会话绑定作用域隔离上下文，禁止执行写命令',
    'assistant',
    '辅助排查',
    '{"navItems":["快捷排查抽屉"]}'::jsonb,
    TRUE,
    TRUE,
    '停用后隐藏全局快捷排查抽屉与「问 Claude」入口，历史会话记录仍保留在本地。',
    8
),
(
    'looseleaf-theme',
    'Looseleaf 纸墨手绘主题',
    '为面板启用手绘双笔 SVG 墨线、活页点阵纸面、硬偏移纸片阴影与荧光笔高亮；停用后自动回退至内核默认 shadcn/ui 主题。',
    'appearance',
    '外观主题',
    '{"themeLayers":["卡片/控件手绘双笔 SVG 墨线","活页点阵纸面底纹与硬偏移阴影","侧栏装订边与手写体标题","荧光笔高亮与斜纹排线进度条"]}'::jsonb,
    FALSE,
    FALSE,
    '停用后立即回退至内核默认 shadcn/ui（Neutral/Zinc）主题，仅切换界面外观层，不删除任何业务数据或审计记录，也不影响宿主机服务。',
    9
)
ON CONFLICT (id) DO NOTHING;

-- Append-only kernel audit log.
CREATE TABLE IF NOT EXISTS audit_logs (
    id                  TEXT PRIMARY KEY,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    actor               TEXT NOT NULL,
    host_id             TEXT,
    target_type         TEXT NOT NULL,
    target_label        TEXT NOT NULL,
    action              TEXT NOT NULL,
    result              TEXT NOT NULL CHECK (result IN ('success', 'blocked', 'failed')),
    detail              TEXT NOT NULL DEFAULT '',
    via_confirmation    BOOLEAN NOT NULL DEFAULT FALSE
);

CREATE INDEX IF NOT EXISTS idx_audit_logs_created_at
    ON audit_logs (created_at DESC);

CREATE INDEX IF NOT EXISTS idx_audit_logs_host_created
    ON audit_logs (host_id, created_at DESC);

-- Claude host-side read-only assistant sessions (frozen immutable scope per session).
CREATE TABLE IF NOT EXISTS claude_sessions (
    id                  TEXT PRIMARY KEY,
    title               TEXT NOT NULL,
    scope_type          TEXT NOT NULL CHECK (scope_type IN ('global', 'host', 'service', 'domain')),
    scope_target_id     TEXT,
    scope_label         TEXT NOT NULL,
    scope_sublabel      TEXT NOT NULL DEFAULT '',
    scope_route_path    TEXT NOT NULL DEFAULT '',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_claude_sessions_scope
    ON claude_sessions (scope_type, scope_target_id);

CREATE INDEX IF NOT EXISTS idx_claude_sessions_updated
    ON claude_sessions (updated_at DESC);

CREATE TABLE IF NOT EXISTS claude_messages (
    id                          TEXT PRIMARY KEY,
    session_id                  TEXT NOT NULL REFERENCES claude_sessions(id) ON DELETE CASCADE,
    role                        TEXT NOT NULL CHECK (role IN ('user', 'assistant')),
    content                     TEXT NOT NULL,
    citations_json              JSONB NOT NULL DEFAULT '[]'::jsonb,
    read_only_guard_triggered   BOOLEAN NOT NULL DEFAULT FALSE,
    created_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_claude_messages_session_created
    ON claude_messages (session_id, created_at ASC);
