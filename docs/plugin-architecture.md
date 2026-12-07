# OH Pilot 插件系统架构设计文档

> 本文记录 **OH Pilot（One-Host Pilot）** 自注册插件系统的前后端架构、数据持久化模型、运行时提供方（`RuntimeProvider`）调度机制、当前后端迁移进度与核心 REST 接口契约。  
> 若需直接动手编写并提交社区插件 PR，请查阅可复制模板指南 [CONTRIBUTING_PLUGIN.md](../CONTRIBUTING_PLUGIN.md)。

---

## 1. 设计目标与核心原则

OH Pilot 的插件体系采用 **In-tree Self-Registering（仓库内自注册）扩展模型**，在“单二进制 + 静态前端、零运行时动态代码加载”的安全前提下，支持社区通过最小改动贡献第三方集成：

1. **零核心代码侵入**：新增社区插件只需添加 `src/plugins/<id>/` 与 `backend/internal/ohpd/<id>_plugin.go`，无需修改核心路由表、硬编码插件列表或单机详情页 `v-else-if` 分支。
2. **严格的权限与端口隔离**：所有插件后端路由均挂载在 `adminAuthMiddleware` 之后，**绝不暴露**在 `:19114` 探针上报端口（`probeMux`）。
3. **向后兼容**：升级时保留既有 `plugin_configs`、`host_bt_bindings`、`dns_provider_accounts` 以及 `plugin_settings` 历史列，已保存的插件启停状态与业务配置不会在启动同步中被覆盖。
4. **可预期的停用降级行为**：停用插件后隐藏前端入口并向旧链接展示停用提示，后端统一返回 `403 plugin_disabled`，同时不删除数据库已有记录、不向宿主机下发停止服务的命令。

---

## 2. 总体架构与注册生命周期

当前前端 14 个内置清单（**13 个可开关内置插件 + 1 个原生内置核心 Claude AI**）全部采用目录自发现；后端控制面中，`bt-panel`、`one-panel`、`web-ssh` 和 `certificates` 使用 `RegisterPlugin` 自注册链路，其余内置模块与原生 Claude AI 核心仍直接挂载于 `server.go`：

```mermaid
flowchart TD
    subgraph FE["前端 (Vue 3 + Vite)"]
        FP["src/plugins/*/index.ts\n(definePlugin)"]
        GLOB["src/plugins/registry.ts\nimport.meta.glob('./*/index.ts', eager)"]
        STORE["src/stores/plugins.ts\nusePluginStore()"]
        PV["PluginsView.vue\n3 页签: 插件中心 / 系统设置(4 组) / 操作记录"]
        HD["HostDetailView.vue\n+ HostSettingsTab.vue"]
        SV["ServiceAppCard.vue\n+ ServiceDetailPanel.vue"]
        FP --> GLOB
        GLOB --> STORE
        STORE --> PV
        GLOB --> HD
        GLOB --> SV
    end

    subgraph BE["后端控制面 (Go ohpd)"]
        BP["自注册试点与社区插件\nbtpanel_handlers.go / one_panel_plugin.go / terminal_ws.go / *_plugin.go\ninit() -> RegisterPlugin(p)"]
        CORE["其余 8 个内置模块路由\n+ 原生 Claude AI 核心与 /api/v1/mcp\n(直接挂载于 server.go)"]
        PREG["plugin_registry.go\npluginRegistry + SyncRegisteredPlugins"]
        RREG["runtime_provider.go\nruntimeProvidersByType / ByID"]
        MUX["server.go: admin mux\n(adminAuthMiddleware)"]
        PMUX["server.go: probeMux (:19114)\n仅 health / probe / install"]
        DISC["discovery.go\n/discover · /actions · /instances/{id}/logs"]
        PSET["plugin_settings_handlers.go\nGET/PUT/DELETE /api/v1/plugins/{id}/settings\n(同事务提交配置与审计)"]
        BP --> PREG
        PREG -->|"p.RuntimeProvider() != nil"| RREG
        PREG -->|"mountRegisteredPlugins(mux)"| MUX
        CORE --> MUX
        RREG --> DISC
        PSET --> MUX
    end

    subgraph DB["PostgreSQL 18 持久化"]
        PC["plugin_configs\n(ON CONFLICT DO NOTHING 保留用户 enabled)"]
        PS["plugin_settings\nPK (plugin_id, scope_host_id)\nAES-256-GCM encrypted_config"]
        AL["audit_logs\n(只追加审计流水，6 种结果状态，只记键名不记密文)"]
    end

    STORE <-->|"GET /api/v1/plugins\nPATCH /api/v1/plugins/{id}"| MUX
    HD <-->|"ohpApi.*PluginSettings / requestJson"| MUX
    PREG -->|"启动时 SyncRegisteredPlugins"| PC
    PSET --> PS
    PSET --> AL
    DISC --> AL
```

---

## 3. 前端插件 SDK 与自动发现机制

### 3.1 开放领域联合类型（`src/types/domain.ts`）

为保证新增社区插件无需改动核心类型定义文件，同时维持所有内置插件的 TypeScript 自动补全，`src/types/domain.ts` 将以下标识符声明为开放字符串联合类型：

- `PluginId = BuiltinPluginId | (string & {})`（`BuiltinPluginId` 收录 13 个可开关内置插件 + 1 个原生内置核心 `claude`，共 14 个内置 ID）
- `HostTabId = BuiltinHostTabId | (string & {})`
- `DeploymentRuntimeType = BuiltinDeploymentRuntimeType | (string & {})`
- `PluginScope = 'global' | 'host' | 'none'`
- `PluginCategory = 'observability' | 'runtime' | 'edge' | 'security' | 'assistant' | 'integration' | 'appearance'`
- 通用加密配置 DTO：`PluginSettingsDTO`（别名 `PluginSettingDTO`）、`UpdatePluginSettingsRequest`、`UpsertPluginSettingRequest`、`DeletePluginSettingsResponse`

### 3.2 `FrontendPluginDefinition` 契约（`src/plugins/types.ts`）

每个插件目录位于 `src/plugins/<id>/index.ts`，通过 `export default definePlugin({ ... })`（亦兼容具名导出 `export const plugin = definePlugin({ ... })`）声明以下结构：

| 字段 | 类型 | 必填 | 说明 |
| :--- | :--- | :---: | :--- |
| `id` | `PluginId` | 是 | 全局唯一插件标识（kebab-case），需与后端 `PluginManifest.ID` 一致 |
| `name` / `shortDesc` / `longDesc?` | `string` | 是 / 是 / 否 | 插件目录卡片与详情抽屉（`PluginDetailSheet.vue`）展示名称与描述 |
| `category` / `categoryLabel` | `PluginCategory` / `string` | 是 | 分类枚举与中文分类胶囊文本 |
| `scope` | `PluginScope` | 是 | 配置作用域：`'global'`（全局配置）、`'host'`（按主机配置）、`'none'`（无需独立配置表单） |
| `builtin?` / `toggleable?` | `boolean` | 否 | 归一化默认值均为 `true`。社区插件设为 `builtin: false` 会归类到「可选集成与扩展」；`toggleable: false` 仅用于原生内置核心（`claude`） |
| `defaultEnabled` / `disableImpactNote` | `boolean` / `string` | 是 | 首次同步默认启停状态与停用降级提示文案 |
| `contributes` | `PluginContributions` | 是 | 能力声明（`cardSummaries`、`navItems`、`hostTabs`、`hostActions`、`runtimeProviders`、`serviceActions`、`themeLayers`） |
| `icon` / `iconTileClass` | `Component` / `string` | 是 | Lucide 图标组件（注册时自动 `markRaw`）与 Tailwind 色块样式 |
| `order?` / `author?` / `version?` | `number` / `string` | 否 | 目录排序权重（默认 `1000`）、作者与版本号 |
| `tags?` / `prerequisites?` | `string[]` | 否 | 目录搜索关键词与启用前提提示 |
| `hasGlobalSettings?` | `boolean` | 否 | 是否在插件中心卡片及详情抽屉展示全局「配置」按钮 |
| `hostTab?` | `PluginHostTabContribution` | 否 | 注册单机详情页签（`id`, `label`, `shortLabel?`, `description?`, `group`, `order?`, `icon`, `aliases?`, `component`, `getProps?`, `countFromDetail?`） |
| `hostSettingsSection?` | `PluginHostSettingsSection` | 否 | 向「主机设置」底部注入按主机配置卡片（`id`, `title`, `order?`, `component`，接收 `{ host: ServerNode }`） |
| `runtimeProviders?` | `PluginRuntimeProviderDefinition[]` | 否 | 向服务总览注册运行时元数据（`runtimeType`, `label`, `shortLabel?`, `hostTabId`, `targetObjectLabel?`, `badgeVariant?`, `icon?`, `category?`, `resolveLabel?`, `supportsActions?`, `supportsLogs?`） |

### 3.3 注册表导出与核心消费方（`src/plugins/registry.ts`）

`src/plugins/registry.ts` 通过 `import.meta.glob<PluginModuleExports>('./*/index.ts', { eager: true })` 在构建期静态发现所有插件，完成去重、`markRaw` 包装与 `(order ASC, id ASC)` 排序，并导出以下查询函数：

- `ALL_REGISTERED_PLUGINS`、`getRegisteredPlugin(id)`
- `getRegisteredHostTabs()`、`getRegisteredHostTabByIdOrAlias(raw)`
- `getRegisteredHostSettingsSections()`
- `getRegisteredRuntimeProviders()`、`getRuntimeProviderMeta(runtimeType)`、`getManagingPluginIdFromRegistry(inst)`

消费链路：
- `src/stores/plugins.ts`：基于 `ALL_REGISTERED_PLUGINS` 构建响应式 `PluginWithState`（`FrontendPluginDefinition & { enabled: boolean }`），导出 `plugins`、`toggleablePlugins`、`functionalPlugins`、`enabledMap`、`isEnabled`、`setPluginEnabled`、`resetPlugins`、`getDisabledNotice` 等，驱动 `PluginsView.vue` 三标签页（`插件中心` / `系统设置` / `操作记录`，对应 `?tab=plugins|settings|audit`）与 `PluginDetailSheet.vue`。
- `src/components/host/hostFormat.ts` & `src/views/HostDetailView.vue`：把常驻栏目与插件注册的页签按分组权重合并。共享的「站点」栏目在 Nginx 或 1Panel 任一来源启用时可用。旧 `nginx` 链接仍进入统一表；旧 `one-panel-websites` 链接直接筛选 1Panel，停用该来源时显示对应提示，不回退到 Nginx。没有启用来源时由 `HostTabDisabledCard.vue` 接管。独立插件页签继续通过注册表动态渲染。
- `src/components/host/HostSettingsTab.vue`：遍历已启用插件的 `getRegisteredHostSettingsSections()` 渲染按主机配置卡片。
- `src/components/services/serviceFormat.ts`、`ServiceAppCard.vue`、`ServiceDetailPanel.vue`：通过 `getRuntimeProviderMeta` / `getManagingPluginIdFromRegistry` 解析运行时徽章、图标、单机跳转页签与日志/操作能力。

---

## 4. 后端插件注册、加密存储与运行时调度

### 4.1 `BackendPlugin` 注册中心与当前迁移状态（`backend/internal/ohpd/plugin_registry.go`）

```go
type PluginScope string

const (
	PluginScopeGlobal PluginScope = "global"
	PluginScopeHost   PluginScope = "host"
	PluginScopeNone   PluginScope = "none"
)

type BackendPlugin interface {
	Manifest() PluginManifest
	RegisterRoutes(mux *http.ServeMux, s *Server)
	RuntimeProvider() RuntimeProvider
}
```

核心注册表函数与 `*Server` 方法：
- `RegisterPlugin(p BackendPlugin)`：写入全局线程安全注册表；若 `p.RuntimeProvider() != nil`，自动联动调用 `RegisterRuntimeProvider(rp)`。
- `UnregisterPlugin(id string)`：从注册表及运行时提供方表中移除指定插件（供单元测试隔离清理使用）。
- `GetRegisteredPlugin(id string) (BackendPlugin, bool)` / `RegisteredPlugins() []BackendPlugin`：按 `(SortOrder ASC, ID ASC)` 确定性返回。
- `(s *Server) SyncRegisteredPlugins(ctx context.Context) error`：在 `backend/cmd/ohpd/main.go` 启动阶段调用，逐一通过 `s.store.EnsurePluginConfig(ctx, m, now)` 以 `ON CONFLICT (id) DO NOTHING` 语义补齐 `plugin_configs`，确保用户已保存的 `enabled` 开关状态不被覆盖。
- `(s *Server) mountRegisteredPlugins(mux *http.ServeMux)`：在 `backend/internal/ohpd/server.go` 的 `NewServer` 中将全部已注册插件路由挂载至管理员鉴权 `mux`（位于 `adminAuthMiddleware` 之后），而 `probeMux`（`:19114`）仅暴露 `GET /api/v1/health`、`POST /api/v1/probe/report`、`GET /install/probe.sh` 与 `GET /install/bin/{filename}`。
- `(s *Server) RequirePluginEnabled(w http.ResponseWriter, r *http.Request, pluginID string) bool`：插件路由统一使用的启停守卫；当插件停用时输出 `HTTP 403` JSON `{"ok":false,"error":"plugin_disabled","pluginId":"<pluginID>"}` 并返回 `false`。

> **当前后端迁移进度**：
> - **已使用 `RegisterPlugin` 自注册**：`bt-panel`（`btpanel_handlers.go`）、`one-panel`（`one_panel_plugin.go`）、`web-ssh`（`terminal_ws.go`）和 `certificates`（`certificates_plugin.go`）在 `init()` 中完成注册，由 `mountRegisteredPlugins(mux)` 动态挂载。
> - **仍在 `server.go` 中直接挂载（其余 8 个内置插件 + 原生核心 Claude AI）**：`monitoring`、`systemd`、`docker`、`network`、`nginx`、`domains`、`ssh`、`looseleaf-theme` 及 `claude` 的路由与配置仍由 `server.go` 与迁移种子直接管理，确保线上接口稳定；**所有新社区插件均应采用 `RegisterPlugin` 自注册方式（`<id>_plugin.go`）实现**。

### 4.2 作用域隔离的加密配置表（`backend/migrations/018_plugin_settings.sql`）

`018_plugin_settings.sql` 在保留早期结构化配置列（`config_json`、`secrets_enc_json`、`secrets_masked_json`）的前提下，幂等将 `plugin_settings` 升级为多作用域全文档加密表：

```sql
PRIMARY KEY (plugin_id, scope_host_id)
-- scope_host_id 默认为 'global'（常量 PluginSettingsScopeGlobal）
-- encrypted_config 存储使用 OHP_SECRET_KEY + AES-256-GCM 加密的完整 JSON 密文（带 "v1:" 前缀）
```

对应持久化与 HTTP 接口：
- **Store 接口**（`backend/internal/ohpd/store.go` & `pg_store.go`）：
  - `GetPluginSetting(ctx, pluginID, scopeHostID) (*PluginSettingsRecord, error)`
  - `UpsertPluginSetting(ctx, rec, now) (*PluginSettingsRecord, error)` / **`UpsertPluginSettingAudited(ctx, rec, now, audit)`**
  - `DeletePluginSetting(ctx, pluginID, scopeHostID) error` / **`DeletePluginSettingAudited(ctx, pluginID, scopeHostID, audit)`**
  - `ListPluginSettings(ctx, pluginID) ([]PluginSettingsRecord, error)`
  - 兼容旧方法：`GetPluginSettings` / `UpsertPluginSettings` 委托至 `"global"` 作用域。
- **同事务保存/清除与审计保障（PR #3）**：
  - `PUT /api/v1/plugins/{id}/settings?hostId=` 与 `DELETE /api/v1/plugins/{id}/settings?hostId=` 均调用 `*Audited` 方法，在**同一 PostgreSQL 事务**内完成 `plugin_settings` 写入/清除与 `audit_logs` 追加；若审计写入失败则整笔事务回滚、原配置保持不变，绝不出现“配置已落库但审计丢失”的静默成功。
  - `DELETE` 在目标作用域原本无配置时也幂等完成并记录本次清除审计；写入与清除审计仍严格遵守**仅记录键名、绝不记录值或密钥原文**的红线。
  - 插件可按需实现设置校验与旧字段裁剪逻辑（如 `one-panel` 仅允许白名单明文字段 `panelUrl` / `apiVersion` / `keyId` 与单一加密密钥 `secrets.apiKey`，更换面板源站地址时强制重新提供 API 密钥）。
- **REST API**（`backend/internal/ohpd/plugin_settings_handlers.go`）：
  - `GET /api/v1/plugins/{id}/settings?hostId=`
  - `PUT /api/v1/plugins/{id}/settings?hostId=`
  - `DELETE /api/v1/plugins/{id}/settings?hostId=`
  - 均要求管理员鉴权、`plugin_configs` 存在性校验（未知插件返回 `404`）、`hostId` 路径安全校验（拒绝 `..`、斜杠与空白，最长 128 字符）。
- **与内核单例设置表（`system_onboarding`）的边界**：
  - `plugin_settings` 专用于插件作用域配置与加密密钥；内核级系统设置统一存储在单例表 `system_onboarding`（迁移 `021` 与 `025`），包括 `/onboarding` 首次初始化进度、DB 级 `probe_server_url` 覆盖、PBKDF2-HMAC-SHA256 管理密钥哈希以及历史采样保留天数覆盖 `metric_retention_days`（配合 `idx_host_metric_snapshots_received_at` 支撑低锁分批清理），不混入 `plugin_settings`。

### 4.3 `RuntimeProvider` 调度流（`backend/internal/ohpd/runtime_provider.go` & `discovery.go`）

实现 `RuntimeProvider`（以及可选的 `RuntimeAuditClassifier`）后，控制面将自动把自定义运行时接入「服务总览」：

```mermaid
sequenceDiagram
    participant UI as 前端 (服务总览 / 单机详情)
    participant API as ohpd (discovery.go)
    participant Store as PostgreSQL Store
    participant RP as Registered RuntimeProvider

    Note over UI,RP: 1. 资产发现与三方自动关联
    UI->>API: POST /api/v1/hosts/{id}/discover
    loop 遍历 ListRuntimeProviders()
        API->>Store: IsPluginEnabled(rp.PluginID())
        alt 已启用
            API->>RP: DiscoverHostServices(ctx, s, host, detail, now)
            RP-->>API: RuntimeDiscoveryResult (Items + MatchPorts/MatchTokens + Warnings)
        end
    end
    API->>Store: ApplyDiscoveryPlan + AppendAuditLog(host_asset_discover)
    API-->>UI: 200 DiscoverySyncResponse

    Note over UI,RP: 2. 实例受控启停/重启
    UI->>API: POST /api/v1/hosts/{id}/actions (instance_start/stop/restart)
    API->>Store: 校验 IsPluginEnabled -> 否则 403 plugin_disabled
    API->>Store: 校验 host.ProbeStatus != disconnected -> 否则 409 Conflict + blocked 审计
    API->>API: 校验 viaConfirmation == true -> 否则 400 + blocked 审计
    API->>RP: ExecuteInstanceAction(ctx, s, req)
    RP-->>API: RuntimeInstanceActionResult (Output, StatusCode)
    API->>Store: UpdateDeploymentInstanceStatus + AppendAuditLog
    API-->>UI: 200 HostActionResponse

    Note over UI,RP: 3. 实例日志拉取
    UI->>API: GET /api/v1/hosts/{id}/instances/{instanceId}/logs?tail=100
    API->>Store: GetDeploymentInstance + RequirePluginEnabled(rp.PluginID())
    API->>RP: FetchInstanceLogs(ctx, s, req)
    RP-->>API: RuntimeInstanceLogsResult
    API-->>UI: 200 JSON (lines, truncated, fetchedAt)
```

### 4.4 核心插件 REST 接口示例

以下请求均需通过管理员 Cookie 会话或 `X-OHP-Admin-Key` 请求头鉴权。

#### 1) 查询全部插件状态：`GET /api/v1/plugins`

响应（`200 OK`）：

```json
[
  {
    "id": "bt-panel",
    "name": "宝塔面板桥接",
    "shortDesc": "可选按主机绑定宝塔面板官方 API，作为运行时提供方纳管项目与站点。",
    "category": "integration",
    "categoryLabel": "第三方桥接",
    "scope": "host",
    "author": "One-Host Pilot",
    "version": "1.0.0",
    "contributes": {
      "hostTabs": ["宝塔面板"],
      "runtimeProviders": ["bt-project", "bt-site"],
      "serviceActions": ["宝塔项目启停/日志"]
    },
    "defaultEnabled": false,
    "enabled": true,
    "disableImpactNote": "停用后隐藏单机「宝塔面板」页签并阻断桥接接口访问，已保存配置保留且不影响宿主机宝塔面板运行。",
    "updatedAt": "2026-12-04T08:00:00Z"
  }
]
```

#### 2) 切换插件开关：`PATCH /api/v1/plugins/{id}`

请求（`PATCH /api/v1/plugins/bt-panel`）：

```json
{
  "enabled": false,
  "actor": "admin"
}
```

响应（`200 OK`，返回更新后的 `PluginConfig` 对象，同时自动写入 `audit_logs`）：

```json
{
  "id": "bt-panel",
  "name": "宝塔面板桥接",
  "shortDesc": "可选按主机绑定宝塔面板官方 API，作为运行时提供方纳管项目与站点。",
  "category": "integration",
  "categoryLabel": "第三方桥接",
  "contributes": {
    "hostTabs": ["宝塔面板"],
    "runtimeProviders": ["bt-project", "bt-site"],
    "serviceActions": ["宝塔项目启停/日志"]
  },
  "defaultEnabled": false,
  "enabled": false,
  "disableImpactNote": "停用后隐藏单机「宝塔面板」页签并阻断桥接接口访问，已保存配置保留且不影响宿主机宝塔面板运行。",
  "updatedAt": "2026-12-04T08:05:12Z"
}
```

#### 3) 保存按主机加密配置：`PUT /api/v1/plugins/{id}/settings?hostId=...`

请求（`PUT /api/v1/plugins/pm2/settings?hostId=hk-prod-01`）：

```json
{
  "settings": {
    "pm2Home": "/opt/pm2"
  },
  "secrets": {
    "apiToken": "pm2-secret-token-example"
  },
  "actor": "admin"
}
```

响应（`200 OK`；`secrets` 永远只回显脱敏掩码 `secretsMasked`，不会返回明文）：

```json
{
  "pluginId": "pm2",
  "scopeHostId": "hk-prod-01",
  "configured": true,
  "settings": {
    "pm2Home": "/opt/pm2"
  },
  "config": {},
  "secretsMasked": {
    "apiToken": "pm2-****mple"
  },
  "updatedBy": "admin",
  "updatedAt": "2026-12-04T08:10:00Z"
}
```

#### 4) 插件已停用拦截响应：`403 plugin_disabled`

当某插件在 `plugin_configs` 中为 `enabled = false` 时，访问该插件任意受保护接口（例如 `GET /api/v1/hosts/hk-prod-01/bt/binding` 或 `GET /api/v1/hosts/hk-prod-01/terminal/preflight`）均由 `RequirePluginEnabled` 返回 `HTTP 403 Forbidden`：

```json
{
  "ok": false,
  "error": "plugin_disabled",
  "pluginId": "bt-panel"
}
```

### 4.5 插件感知的 MCP 工具隐藏与分阶段审计

1. **插件感知与策略感知的 MCP 工具裁剪（`visibleClaudeToolCatalog`）**：
   - 控制面 `POST /api/v1/mcp`（`tools/list`）与 Claude AI 对话循环共用的 35 工具目录受插件状态和权限矩阵（`claude_tool_policies`）双重过滤。
   - 当 `one-panel` 插件处于停用状态时，其 7 个官方 API 工具（`onepanel_list_overview`、`onepanel_read_logs`、`onepanel_operate_app`、`onepanel_toggle_website`、`onepanel_operate_cronjob`、`onepanel_manage_firewall`、`onepanel_backup_database`）自动从 `tools/list` 响应中隐藏（避免向模型注入无效工具定义消耗上下文 Token）；即使外部 MCP 客户端直接发起 `tools/call`，`openClaudeOnePanelSession` 仍会二次校验插件启用状态并拒绝执行。
   - 任意在权限矩阵中设为 `deny` 的工具同样从 `tools/list` 隐藏；`ssh_debug_exec` 仅在至少存在一台主机处于有效临时调试窗口时暴露。
2. **外部集成的分阶段审计结果（PR #4，迁移 `023`）**：
   - `audit_logs.result` 在既有 `success` / `blocked` / `failed` 基础上扩展了 `confirmed`（已确认）、`accepted`（已受理）与 `unconfirmed`（结果未确认）。
   - 以 `one-panel` 为例：写操作经 `WriteGuard` 加锁并核对主机在线与 `bindingRevision` 后，先落库 `*_confirmed`（`confirmed`）记录再向上游提交；若 1Panel 接收异步操作则返回 `accepted`，若已提交但遭遇网络/超时异常则返回 `unconfirmed` 提示人工核查、避免重复提交，数据库备份等可核实类操作在确认记录后记为 `success`。

---

## 5. 内置插件清单与试点拆解

### 5.1 13 个可开关内置插件 + 1 个原生内置核心（Claude AI）

共 14 个前端自注册清单（按 `order` 排序）。宝塔与 1Panel 都是默认关闭的内置集成，在插件中心的「可选集成与扩展」分组按需启用：

| `order` | 插件 ID | 名称 | 分类 | 前端 `scope` / 说明 | 可开关 | 默认启用 | 后端挂载方式 |
| :---: | :--- | :--- | :--- | :--- | :---: | :---: | :--- |
| 10 | `monitoring` | 监控与磁盘 | `observability` | `none` | 是 | 启用 | `server.go` 内置路由 |
| 20 | `systemd` | systemd 服务 | `runtime` | `none` | 是 | 启用 | `server.go` 内置路由 |
| 30 | `docker` | Docker 容器 | `runtime` | `none` | 是 | 启用 | `server.go` 内置路由 |
| 40 | `network` | 网络与防火墙 | `edge` | `none` | 是 | 启用 | `server.go` 内置路由 |
| 50 | `nginx` | Nginx 站点 | `edge` | `none`（并入单机多来源「站点」页签） | 是 | 启用 | `server.go` 内置路由 |
| 60 | `domains` | 域名资产 | `edge` | `global`（`hasGlobalSettings: true`，Cloudflare / 阿里云 DNS / 腾讯云 DNS API 3.0 / DNSPod Token） | 是 | 启用 | `server.go` 内置路由 |
| 65 | `certificates` | 自动证书 | `security` | `global`（`hasGlobalSettings: true`，共享 DNS 账号池、多 CA DNS-01 与多目标自动下发） | 是 | 启用 | `RegisterPlugin`（`certificates_plugin.go`） |
| 70 | `ssh` | SSH 与公钥 | `security` | `none` | 是 | 启用 | `server.go` 内置路由 |
| 80 | `web-ssh` | SSH 网页终端 | `security` | 前端 `none` / 后端 `PluginScopeHost`（见下方说明） | 是 | 启用 | `RegisterPlugin`（`terminal_ws.go`） |
| 90 | `bt-panel` | 宝塔面板 | `integration` | `host` | 是 | **关闭** | `RegisterPlugin`（`btpanel_handlers.go`） |
| 92 | `one-panel` | 1Panel | `integration` | `host`（v1/v2 官方 API：应用、OpenResty 站点并入「站点」、防火墙、计划任务、数据库备份） | 是 | **关闭** | `RegisterPlugin`（`one_panel_plugin.go`） |
| 95 | `claude` | Claude 排查助手 | `assistant` | `global`（35 工具 + 权限与白名单中心，在 `/plugins?tab=settings`「Claude AI 与权限」配置） | **否**（原生内置核心） | 启用 | `server.go` 内置核心路由 + `/api/v1/mcp` |
| 100 | `looseleaf-theme` | 纸墨手绘主题 | `appearance` | `none`（在 `/plugins?tab=settings`「常规与外观」切换） | 是 | **关闭** | 前端主题层 + `plugin_configs` 开关 |

> **关于 `web-ssh` 前后端 `scope` 差异的说明**：  
> `web-ssh` 在前端清单（`src/plugins/web-ssh/index.ts`）中将 `scope` 设为 `'none'`，是因为它直接复用主机通用的 SSH 连接配置（`host_ssh_configs`，在单机「主机设置」中维护），不需要额外渲染插件专属配置卡片；而在后端清单（`backend/internal/ohpd/terminal_ws.go`）中将 `Scope` 声明为 `PluginScopeHost`，用于表达其终端连接能力按目标主机作用域生效。二者语义互补，不构成冲突。

### 5.2 三个后端自注册试点插件对照

1. **`bt-panel`（完整全栈试点，含 `RuntimeProvider`）**
   - **前端**：[`src/plugins/bt-panel/index.ts`](../src/plugins/bt-panel/index.ts) + [`BtHostSettingsCard.vue`](../src/plugins/bt-panel/BtHostSettingsCard.vue)，同时使用了 `hostTab`（aliases: `['bt']`）、`hostSettingsSection` 与 `runtimeProviders`（`bt-project`、`bt-site`，含动态标签解析 `resolveBtProjectLabel`）。
   - **后端**：[`backend/internal/ohpd/btpanel_handlers.go`](../backend/internal/ohpd/btpanel_handlers.go)，通过 `init() -> RegisterPlugin(btPanelPlugin{})` 挂载 7 条 `/api/v1/hosts/{id}/bt/*` 路由，并实现 `btPanelRuntimeProvider`（`RuntimeProvider` + `RuntimeAuditClassifier`），将宝塔项目与站点接入服务总览。
2. **`web-ssh`（纯路由 + 单机页签试点，无 `RuntimeProvider`）**
   - **前端**：[`src/plugins/web-ssh/index.ts`](../src/plugins/web-ssh/index.ts)，仅声明 `hostTab`（规范 ID `terminal`，兼容别名 `['web-ssh']`，归属 `overview` 分组），按需懒加载 `HostTerminalTab.vue`。
   - **后端**：[`backend/internal/ohpd/terminal_ws.go`](../backend/internal/ohpd/terminal_ws.go)，通过 `init() -> RegisterPlugin(webSSHPlugin{})` 挂载 `GET /api/v1/hosts/{id}/terminal/preflight` 与 `GET /api/v1/hosts/{id}/terminal/ws`，`RuntimeProvider()` 返回 `nil`，停用时自动拒绝新建终端会话且不影响宿主机 `sshd`。
3. **`one-panel`（v1/v2 官方 API 集成 + 多来源站点 + 插件感知 MCP 工具，PR #5/#6）**
   - **前端**：[`src/plugins/one-panel/index.ts`](../src/plugins/one-panel/index.ts) 提供单机「1Panel」页签与按主机绑定配置卡片，并将 OpenResty 站点接入统一「站点」栏目（兼容 `?tab=one-panel-websites` 直达筛选）。
   - **后端**：[`backend/internal/ohpd/one_panel_plugin.go`](../backend/internal/ohpd/one_panel_plugin.go) 配合 `one_panel_actions.go` / `one_panel_history.go` / `one_panel_dispatch.go`，通过 `init() -> RegisterPlugin(onePanelPlugin{})` 挂载 `/api/v1/hosts/{id}/one-panel/*` 路由，复用 `plugin_settings` 按主机加密存储与同事务审计，内置每主机写保护锁、`bindingRevision` 并发校验及 6 态分阶段审计；同时在 [`claude_onepanel_tools.go`](../backend/internal/ohpd/claude_onepanel_tools.go) 提供 7 个 AI 工具并在停用时自动从 MCP `tools/list` 隐藏。
