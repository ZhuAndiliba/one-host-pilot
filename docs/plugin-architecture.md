# OH Pilot 插件系统架构设计文档

> 本文记录 **OH Pilot（One-Host Pilot）** 自注册微内核插件系统的前后端架构、数据持久化模型、运行时提供方（`RuntimeProvider`）调度机制与安全边界。  
> 若需直接动手编写并提交社区插件 PR，请查阅可复制模板指南 [CONTRIBUTING_PLUGIN.md](../CONTRIBUTING_PLUGIN.md)。

---

## 1. 设计目标与核心原则

OH Pilot 的插件体系定位为 **In-tree Self-Registering（仓库内自注册）微内核扩展模型**，在“单二进制 + 静态前端、零运行时动态代码加载”的安全前提下，支持社区通过最小改动贡献第三方集成：

1. **零核心代码侵入**：新增插件只需添加 `src/plugins/<id>/` 与 `backend/internal/ohpd/<id>_plugin.go`，无需修改路由表、硬编码插件列表或单机详情页 `v-else-if` 分支。
2. **严格的权限与端口隔离**：所有插件后端路由自动挂载在 `adminAuthMiddleware` 之后，**绝不暴露**在 `:19114` 探针上报端口（`probeMux`）。
3. **100% 向后兼容与零回归**：原有 `plugin_configs`、`host_bt_bindings`、`dns_provider_accounts` 与 Phase 9 `plugin_settings` 列保持完全兼容，已启用状态与既有配置在升级和同步中严格保留。
4. **停用降级四条铁律**：隐藏入口 / 旧链优雅降级、后端统一返回 `403 plugin_disabled`、绝不删库数据、绝不停宿主机服务。

---

## 2. 总体架构与注册生命周期

```mermaid
flowchart TD
    subgraph FE["前端 (Vue 3 + Vite)"]
        FP["src/plugins/*/index.ts\n(definePlugin)"]
        GLOB["src/plugins/registry.ts\nimport.meta.glob('./*/index.ts', { eager: true })"]
        STORE["src/stores/plugins.ts\nusePluginStore()"]
        PV["PluginsView.vue\n+ PluginDetailSheet.vue"]
        HD["HostDetailView.vue\n+ HostSettingsTab.vue"]
        SV["ServiceAppCard.vue\n+ ServiceDetailPanel.vue"]
        FP --> GLOB
        GLOB --> STORE
        STORE --> PV
        GLOB --> HD
        GLOB --> SV
    end

    subgraph BE["后端控制面 (Go ohpd)"]
        BP["backend/internal/ohpd/*_plugin.go\ninit() -> RegisterPlugin(p)"]
        PREG["plugin_registry.go\npluginRegistry + SyncRegisteredPlugins"]
        RREG["runtime_provider.go\nruntimeProvidersByType / ByID"]
        MUX["server.go: admin mux\n(adminAuthMiddleware)"]
        PMUX["server.go: probeMux (:19114)\n仅 health / probe / install"]
        DISC["discovery.go\n/discover · /actions · /instances/{id}/logs"]
        PSET["plugin_settings_handlers.go\nGET/PUT/DELETE /api/v1/plugins/{id}/settings"]
        BP --> PREG
        PREG -->|"p.RuntimeProvider() != nil"| RREG
        PREG -->|"mountRegisteredPlugins(mux)"| MUX
        RREG --> DISC
        PSET --> MUX
    end

    subgraph DB["PostgreSQL 持久化"]
        PC["plugin_configs\n(ON CONFLICT DO NOTHING 保留用户 enabled)"]
        PS["plugin_settings\nPK (plugin_id, scope_host_id)\nAES-256-GCM encrypted_config"]
        AL["audit_logs\n(只追加审计流水，只记键名不记密文/原文)"]
    end

    STORE <-->|"GET /api/v1/plugins\nPATCH /api/v1/plugins/{id}"| MUX
    HD <-->|"ohpApi.*PluginSettings / requestJson"| MUX
    PREG -->|"Startup SyncRegisteredPlugins"| PC
    PSET --> PS
    PSET --> AL
    DISC --> AL
```

---

## 3. 前端插件 SDK 与自动发现机制

### 3.1 开放领域联合类型（`src/types/domain.ts`）

为保证新增社区插件无需改动核心类型定义文件，同时维持所有内置插件的 TypeScript 自动补全，`src/types/domain.ts` 将以下标识符声明为开放字符串联合类型：

- `PluginId = BuiltinPluginId | (string & {})`（`BuiltinPluginId` 收录 11 个内置 ID）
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
| `scope` | `PluginScope` | 是 | 配置作用域：`'global'`（全局配置）、`'host'`（按主机配置）、`'none'`（无需额外配置） |
| `builtin?` / `toggleable?` | `boolean` | 否 | 归一化默认值均为 `true`。社区插件设为 `builtin: false` 会归类到「可选集成与扩展」；`toggleable: false` 仅用于系统原生核心（如 `claude`） |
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
- `src/stores/plugins.ts`：基于 `ALL_REGISTERED_PLUGINS` 构建响应式 `PluginWithState`（`FrontendPluginDefinition & { enabled: boolean }`），导出 `plugins`、`toggleablePlugins`、`functionalPlugins`、`enabledMap`、`isEnabled`、`setPluginEnabled`、`resetPlugins`、`getDisabledNotice` 等，驱动 `PluginsView.vue` 三标签页（`?tab=plugins|settings|audit`）与 `PluginDetailSheet.vue`。
- `src/components/host/hostFormat.ts` & `src/views/HostDetailView.vue`：将 4 个常驻微内核栏目（`projects`、`processes`、`audit`、`settings`）与所有 `getRegisteredHostTabs()` 动态合并并按分组权重排序；点击页签或访问 `?tab=`（含 `aliases`）时通过 `<component :is="activePluginTab.component" v-bind="activePluginTabProps" @focus-object="handleFocusObject" />` 渲染；插件停用时由 `HostTabDisabledCard.vue`（`src/components/host/HostTabDisabledCard.vue`）接管。
- `src/components/host/HostSettingsTab.vue`：遍历已启用插件的 `getRegisteredHostSettingsSections()` 渲染按主机配置卡片。
- `src/components/services/serviceFormat.ts`、`ServiceAppCard.vue`、`ServiceDetailPanel.vue`：通过 `getRuntimeProviderMeta` / `getManagingPluginIdFromRegistry` 解析运行时徽章、图标、单机跳转页签与日志/操作能力。

---

## 4. 后端插件注册、加密存储与运行时调度

### 4.1 `BackendPlugin` 注册中心（`backend/internal/ohpd/plugin_registry.go`）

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
- `(s *Server) SyncRegisteredPlugins(ctx context.Context) error`：在 `backend/cmd/ohpd/main.go` 启动阶段调用，逐一通过 `s.store.EnsurePluginConfig(ctx, m, now)` 以 `ON CONFLICT (id) DO NOTHING` 语义补齐 `plugin_configs`，确保用户已保存的 `enabled` 开关状态永不被重置。
- `(s *Server) mountRegisteredPlugins(mux *http.ServeMux)`：在 `backend/internal/ohpd/server.go` 的 `NewServer` 中将全部已注册插件路由挂载至管理员鉴权 `mux`（位于 `adminAuthMiddleware` 之后），而 `probeMux`（`:19114`）仅暴露 `GET /api/v1/health`、`POST /api/v1/probe/report`、`GET /install/probe.sh` 与 `GET /install/bin/{filename}`。
- `(s *Server) RequirePluginEnabled(w http.ResponseWriter, r *http.Request, pluginID string) bool`：插件路由统一使用的启停守卫；当插件停用时输出 `HTTP 403` JSON `{"ok":false,"error":"plugin_disabled","pluginId":"<pluginID>"}` 并返回 `false`。

### 4.2 作用域隔离的加密配置表（`backend/migrations/018_plugin_settings.sql`）

`018_plugin_settings.sql` 在不删除、不破坏既有 Phase 9 列（`config_json`、`secrets_enc_json`、`secrets_masked_json`）的前提下，幂等升级 `plugin_settings` 为多作用域全文档加密表：

```sql
PRIMARY KEY (plugin_id, scope_host_id)
-- scope_host_id 默认为 'global'（常量 PluginSettingsScopeGlobal）
-- encrypted_config 存储使用 OHP_SECRET_KEY + AES-256-GCM 加密的完整 JSON 密文
```

对应持久化与 HTTP 接口：
- **Store 接口**（`backend/internal/ohpd/store.go`）：
  - `GetPluginSetting(ctx, pluginID, scopeHostID) (*PluginSettingsRecord, error)`
  - `UpsertPluginSetting(ctx, rec, now) (*PluginSettingsRecord, error)`
  - `DeletePluginSetting(ctx, pluginID, scopeHostID) error`
  - `ListPluginSettings(ctx, pluginID) ([]PluginSettingsRecord, error)`
  - 兼容旧方法：`GetPluginSettings` / `UpsertPluginSettings` 委托至 `"global"` 作用域。
- **REST API**（`backend/internal/ohpd/plugin_settings_handlers.go`）：
  - `GET /api/v1/plugins/{id}/settings?hostId=`
  - `PUT /api/v1/plugins/{id}/settings?hostId=`
  - `DELETE /api/v1/plugins/{id}/settings?hostId=`
  - 均要求管理员鉴权、`plugin_configs` 存在性校验（未知插件返回 `404`）、`hostId` 路径安全校验（拒绝 `..`、斜杠与空白，最长 128 字符），写入与删除均追加 `plugin_settings_save` / `plugin_settings_delete` 审计记录且**仅记录键名、绝不记录值或密钥原文**。

### 4.3 `RuntimeProvider` 调度流（`backend/internal/ohpd/runtime_provider.go` & `discovery.go`）

实现 `RuntimeProvider`（以及可选的 `RuntimeAuditClassifier`）后，控制面将自动把自定义运行时无缝接入「服务总览」：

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

---

## 5. 内置插件清单与试点拆解

### 5.1 全部 11 个自注册前端插件清单（按 `order` 排序）

| `order` | 插件 ID | 名称 | 分类 | 作用域 (`scope`) | 可开关 | 默认启用 | 前端目录 |
| :---: | :--- | :--- | :--- | :--- | :---: | :---: | :--- |
| 10 | `monitoring` | 监控与磁盘 | `observability` | `none` | 是 | 启用 | `src/plugins/monitoring/` |
| 20 | `systemd` | systemd 服务 | `runtime` | `none` | 是 | 启用 | `src/plugins/systemd/` |
| 30 | `docker` | Docker 容器 | `runtime` | `none` | 是 | 启用 | `src/plugins/docker/` |
| 40 | `network` | 网络与防火墙 | `edge` | `none` | 是 | 启用 | `src/plugins/network/` |
| 50 | `nginx` | Nginx 站点 | `edge` | `none` | 是 | 启用 | `src/plugins/nginx/` |
| 60 | `domains` | 域名资产 | `edge` | `global`（`hasGlobalSettings: true`） | 是 | 启用 | `src/plugins/domains/` |
| 70 | `ssh` | SSH 与公钥 | `security` | `none` | 是 | 启用 | `src/plugins/ssh/` |
| 80 | `web-ssh` | SSH 网页终端 | `security` | `none`（后端 `PluginScopeHost`） | 是 | 启用 | `src/plugins/web-ssh/` |
| 90 | `bt-panel` | 宝塔面板 | `integration` | `host` | 是 | **关闭** | `src/plugins/bt-panel/` |
| 95 | `claude` | Claude 排查助手 | `assistant` | `global` | **否**（原生核心） | 启用 | `src/plugins/claude/` |
| 100 | `looseleaf-theme` | 纸墨手绘主题 | `appearance` | `none` | 是 | **关闭** | `src/plugins/looseleaf-theme/` |

### 5.2 两个全栈试点插件对照

1. **`bt-panel`（完整全栈试点，含 `RuntimeProvider`）**
   - **前端**：[`src/plugins/bt-panel/index.ts`](../src/plugins/bt-panel/index.ts) + [`BtHostSettingsCard.vue`](../src/plugins/bt-panel/BtHostSettingsCard.vue)，同时使用了 `hostTab`（aliases: `['bt']`）、`hostSettingsSection` 与 `runtimeProviders`（`bt-project`、`bt-site`，含动态标签解析 `resolveBtProjectLabel`）。
   - **后端**：[`backend/internal/ohpd/btpanel_handlers.go`](../backend/internal/ohpd/btpanel_handlers.go)，通过 `init() -> RegisterPlugin(btPanelPlugin{})` 挂载 7 条 `/api/v1/hosts/{id}/bt/*` 路由，并实现 `btPanelRuntimeProvider`（`RuntimeProvider` + `RuntimeAuditClassifier`），将宝塔项目与站点无缝融入服务总览。
2. **`web-ssh`（纯路由 + 单机页签试点，无 `RuntimeProvider`）**
   - **前端**：[`src/plugins/web-ssh/index.ts`](../src/plugins/web-ssh/index.ts)，仅声明 `hostTab`（规范 ID `terminal`，兼容别名 `['web-ssh']`，归属 `overview` 分组），按需懒加载 `HostTerminalTab.vue`。
   - **后端**：[`backend/internal/ohpd/terminal_ws.go`](../backend/internal/ohpd/terminal_ws.go)，通过 `init() -> RegisterPlugin(webSSHPlugin{})` 挂载 `GET /api/v1/hosts/{id}/terminal/preflight` 与 `GET /api/v1/hosts/{id}/terminal/ws`，`RuntimeProvider()` 返回 `nil`，停用时自动拒绝新建终端会话且不影响宿主机 `sshd`。
