# OH Pilot (One-Host Pilot) 产品与系统架构设计文档

> **文档范围**：记录 **OH Pilot（One-Host Pilot）** 当前生产版本的整体信息架构、领域模型、主题系统、插件机制、四容器部署拓扑（`ohp-web`、`ohp-api`、`ohp-postgres`、`ohp-claude`）、低权限只读探针（`ohp-probe`）以及 Claude AI 运维助手架构。  
> **目标环境**：个人与小团队管理的 Ubuntu 22.04/24.04、Debian 12 等 Linux 多节点服务器集群（典型规模 3–30 台）；同时保留免后端构建的静态 Demo 模式（`bun run dev:demo` / `bun run build:demo`）用于快速体验界面交互。

---

## 1. 产品定位与信息架构

### 1.1 产品定位与核心原则

**OH Pilot**（包名 `one-host-pilot`）是一款面向个人与小团队、由一台主控宿主机统管多台 Linux 服务器的轻量级多机运维控制台：

- **独立采集协议**：吸收紧凑主机卡片高密度巡检体验，但在上报协议、数据模型、凭据管理与后端实现上完全独立，不依赖第三方探针服务端。
- **清晰克制的工程界面**：用等宽对齐读数和明确的状态色阶替代多余装饰，让多机状态在一屏内可快速扫视。
- **只读默认、变更受控**：探针链路纯只读无入站端口；所有主动变更操作与 AI 写操作均经过鉴权、确认或 Diff 审批，并记录只追加审计日志。
- **客观呈现状态边界**：在模型和界面上明确区分“进程存活 vs 业务入口可用”、“DNS 匹配 vs 站点正常”、“单点观测 vs 全网生效”、“指标缺测 vs 数值为 0”、“探针断联 vs 故障恢复”。

### 1.2 一级导航与路由拓扑

系统以 `/`（服务器总览）为默认首页，主要路由与界面入口如下（定义于 `src/router/index.ts`）：

| 导航入口 | 路由路径 | 核心职责 | 归属 |
| :--- | :--- | :--- | :--- |
| **服务器总览**（默认首页） | `/` | 紧凑卡片栅格，一屏扫过多台主机的探针鲜度、CPU/内存/负载/磁盘/网络读数、托管项目标签与异常直达胶囊 | 内核（由插件注入摘要） |
| **单机详情** | `/hosts/:hostId?tab=<tab>&focus=<id>` | 主机基础信息、探针鲜度与凭据状态、4 个常驻栏目（项目/进程/审计/主机设置）以及按已启用插件动态挂载的专题页签（监控/systemd/Docker/网络/多来源「站点」/SSH/Web SSH/宝塔面板/1Panel） | 内核 + 已启用插件 |
| **服务总览** | `/services` | 按 `项目 → 服务 → 部署实例 → 服务器` 呈现业务视角状态、跨机异构部署拓扑、实例状态与入口检查对照及未归并同名进程清单 | 内核业务拓扑层 |
| **域名资产** | `/domains` | 分区管理「注册域台账（续费/到期）」与「主机名入口观测（DNS/TLS/HTTP）」，支持 Cloudflare / 阿里云 DNS / 腾讯云 DNS API 3.0 / DNSPod Token 四云商多账号同步、记录增删改与向服务/主机站点双向跳转 | `domains` 插件 |
| **自动证书** | `/certificates` | 多 CA ACME（Let's Encrypt / Staging / ZeroSSL / GTS / 自定义 HTTPS）DNS-01 签发与续期、CNAME 验证委派、跨插件共享 DNS 账号池、受管主机文件/1Panel/宝塔多目标自动下发与只读 TLS 观测漂移对照 | `certificates` 插件 |
| **插件与设置** | `/plugins`（`?tab=plugins\|settings\|audit`） | 三个标签页：**插件中心**（管理 12 个可开关内置插件及社区插件）、**系统设置**（4 组布局：`常规与外观` / `安全与凭据` / `Claude AI 与权限` / `版本与系统`）、**操作记录**（全局只追加审计日志检索，覆盖 6 种结果状态） | 内核 |
| **初始化引导** | `/onboarding`（完成后支持 `?revisit=1` 重访） | 4 步全屏首次初始化向导（基础与安全 / 接入主机 / 扩展能力 / 就绪总览）；新部署未完成前由路由守卫自动引导进入，存量已有主机部署升级时自动标记完成 | 内核 |
| **复制主控 SSH 公钥** | `/plugins` 页面顶栏（及「系统设置 → 安全与凭据」/「添加主机」/「主机设置」） | 一键复制主控专用 Ed25519 SSH 公钥授权命令，方便快速授权被管机 | 内核 |
| **Claude AI 运维助手** | 全局右侧抽屉（不独占主路由） | 绑定当前上下文（全局/主机/服务/域名）发起排查或受控变更，支持历史会话恢复、Diff 审批卡片与画中画实时终端 | 原生内置核心（`claude`） |

> **异常直达与多来源「站点」约定**：首页卡片上的异常胶囊携带 `{ pluginId, targetTab, targetObjectId }`，点击后直接导航至 `/hosts/:hostId?tab=<targetTab>&focus=<targetObjectId>`，在目标列表（如指定磁盘挂载点、Docker 容器、systemd 单元或站点）自动定位并高亮对象。单机「站点」页签统一汇聚本机 Nginx 与 1Panel OpenResty 两个来源；历史 `?tab=nginx` 链接进入统一站点表，历史 `?tab=one-panel-websites` 链接自动筛选 1Panel 来源（停用 1Panel 时展示停用提示而非静默回退 Nginx）。

### 1.3 响应式布局规范

```text
宽屏 (≥1280px):  [ 左固定导航 216px ] [ 主工作区 1fr (粘性单行顶栏 + 高密度内容) ] [ 可折叠 Claude 抽屉 ]
中屏 (768–1279): [ 左紧凑导航 64px  ] [ 主工作区 1fr                            ] (抽屉与对象详情改为覆盖式 Sheet)
窄屏 (<768px):   [ 顶部紧凑工具栏 (菜单触发左侧导航 Sheet + Claude 唤起按钮) ] + [ 单列堆叠紧凑卡片 ]
```

- 宽屏下右侧 Claude 抽屉默认收起，保证首页默认展示多列服务器紧凑卡片；展开后支持并排固定与自由收起。
- 中屏与窄屏下避免挤压卡片读数导致等宽数字折行，统一采用覆盖式 `Sheet` 与居中确认 `Dialog`。
- 全局顶部栏保持单行上下文条：左侧为当前视图标题/面包屑，右侧集中放置异常计数徽章（非首页且存在异常时显示）、Geist / 纸墨皮肤切换与 Claude AI 唤起入口（含待审批计数）。

---

## 2. 核心领域模型与边界约束

### 2.1 领域实体关系总览

```mermaid
erDiagram
    Project ||--o{ BusinessService : "contains"
    BusinessService ||--o{ DeploymentInstance : "deployed_as"
    ServerNode ||--o{ DeploymentInstance : "hosts"
    ServerNode ||--o{ NginxSite : "serves"
    RegisteredDomain ||--o{ HostnameEndpoint : "owns_records"
    HostnameEndpoint }o--o| BusinessService : "routes_to"
    HostnameEndpoint }o--o| NginxSite : "terminated_by"
    NginxSite }o--o| BusinessService : "proxies_to"
```

### 2.2 业务拓扑模型：`项目 → 服务 → 部署实例 → 服务器`

四层结构解耦“业务归属”与“单机运行时”：

- **`Project`（项目）**：业务归属单元（`id`、`name`、`code`、`owner`、`environment`）。
- **`BusinessService`（业务服务）**：对外提供独立能力的逻辑服务，同时维护聚合运行时状态 `runtimeRollupStatus`（`healthy | degraded | down | unknown`）与独立入口检查 `entryCheck`（`url`、`status`、`httpCode`、`latencyMs`、`checkedAt`）。
- **`DeploymentInstance`（部署实例）**：服务在具体主机上的运行实例（`hostId`、`runtimeType` 如 `docker` / `systemd` / `bt-project` / `bt-site` 或插件扩展类型、`targetObjectId`、`processName`、`status`、`version`、`port`、`managedBy`）。
- **`ServerNode`（服务器节点）**：宿主机档案、探针鲜度状态、系统指标与资源清单。

关键设计边界：

1. **支持跨机异构部署**：同一 `BusinessService` 可同时挂载不同节点的 Docker 容器、systemd 单元或第三方 `RuntimeProvider` 实例，不要求集群同构。
2. **实例状态与入口可用性分离展示**：单实例异常时 `runtimeRollupStatus` 标记为 `degraded`，但若负载均衡已摘除该节点，`entryCheck` 仍可为 `HTTP 200`；界面并排展示两项状态，避免互相掩盖。
3. **同名进程不自动归并**：多台主机上出现同名进程（如 `node`、`worker`）时，系统不按进程名自动合并为同一服务，未绑定进程独立展示，避免把无关脚本误判为多副本集群。

### 2.3 域名资产模型：注册域与主机名入口分离

| 维度 | `RegisteredDomain`（注册域） | `HostnameEndpoint`（主机名入口） |
| :--- | :--- | :--- |
| **管理对象** | 根域名（如 `example.com`） | 具体访问 FQDN（如 `api.example.com`） |
| **核心字段** | `registrar`、`autoRenew`、`registeredAt`、`expiresAt`、`daysUntilExpiry`、`nameservers`、`dnssec` | `recordType (A/AAAA/CNAME)`、`expectedValue`、`observedValue`、`dnsMatch`、`observedFrom`、`observedAt`、`tlsStatus`、`tlsDaysLeft`、`httpStatus`、`httpLatencyMs` |
| **关注重点** | 续费到期、NS 委托与四云商（Cloudflare / 阿里云 DNS / 腾讯云 DNS API 3.0 / DNSPod Token）多账号 DNS 记录管理 | 解析偏差、Cloudflare CDN 代理识别、证书临期、回源 5xx 与延迟 |

关键设计边界：

1. **DNS 匹配不等于站点可用**：解析记录正确仅说明观测点拿到了预期记录，站点仍可能返回 `502/504` 或证书错误，界面分别呈现 DNS、TLS 与 HTTP 状态。
2. **明确单点观测边界**：主控侧发起的 DNS/TLS/HTTP 探测属于单点视角，结果始终展示 `observedFrom`、`observedAt` 与单点观测提示，不宣称全网 TTL 缓存已同步。
3. **域名 ↔ 服务 ↔ 主机站点双向关联**：通过 `linkedServiceId`、`linkedHostId`、`linkedNginxSiteId` 与 `linkedEndpointIds` 维系三方跳转，排障时可一步从异常域名定位至目标主机「站点」页签（本机 Nginx 或 1Panel OpenResty）与后端服务实例。

---

## 3. 主题架构：默认 Vercel Geist 与可选纸墨手绘插件

OH Pilot 将外观拆分为**内置默认主题（Vercel Geist）**与**可选外观插件（`looseleaf-theme`）**两层：

### 3.1 默认内核主题（Vercel Geist，`html[data-skin="geist"]`）

定义于 [`src/styles/theme-geist.css`](../src/styles/theme-geist.css)，作为所有外观插件停用后的默认回退基线：

- **离线自托管字体栈**：通过 `@fontsource-variable/geist` 与 `@fontsource-variable/geist-mono` 本地随 Vite 打包（无外部 CDN 依赖），正文使用 `'Geist Variable'` + 中文系统无衬线字体，数值/IP/端口/日志/指纹统一使用 `'Geist Mono Variable'` 并开启 `tabular-nums`。
- **日间与夜间柔炭灰色阶**：
  - **日间模式**：`#ffffff` 卡片（`--ds-background-100`）/ `#fafafa` 画布（`--ds-background-200`）/ `rgba(0,0,0,0.08)` 细线 / `#171717` 主前景 / `#666666` 次级前景。
  - **夜间模式（柔炭灰，避免刺眼纯黑）**：`#18181b` 卡片（`--ds-background-100`）/ `#111113` 画布（`--ds-background-200`）/ `#202024` 表面块（`--ds-surface-tile`）/ `rgba(255,255,255,0.1)` 细线 / `#e6e6e8` 主前景 / `#9e9ea7` 次级前景。
- **10 阶语义色标与细节**：提供完整的 `--ds-gray-100..1000`、`--ds-gray-alpha-*` 及 `--ds-blue/green/amber/red/teal/purple/pink-*` 色阶，采用 `1px` 细线边框（`--ds-shadow-border`）、双环无障碍焦点（`--ds-focus-ring`）与同极性左侧导航栏（`--sb-*`），不使用霓虹发光装饰。

### 3.2 可选外观插件（`looseleaf-theme`，`html[data-skin="looseleaf"]`）

定义于 [`src/styles/theme-looseleaf.css`](../src/styles/theme-looseleaf.css) 与 [`src/styles/looseleaf.css`](../src/styles/looseleaf.css)，作为 `category: 'appearance'` 内置插件默认关闭（`defaultEnabled: false`），用户可在 `/plugins?tab=settings`（「常规与外观」分组）或主题切换入口随时开启：

- **三层结构**：底层纸面背景 → 中层确定性种子 SVG 墨线（`src/lib/ink.ts`，仅在 `isLooseleaf === true` 时挂载，相同 `seed` 产出一致路径不抖动）→ 前景 `reka-ui` 语义交互控件。
- **状态同步与防闪烁**：`useThemeStore()` 单向读取 `usePluginStore().isEnabled('looseleaf-theme')`，同时管理明暗模式（`light | dark | system`）与皮肤（`geist | looseleaf`），配合 `index.html` 内联首屏脚本预设 `html.dark` 与 `html[data-skin]`，刷新零闪烁；停用插件后立即回退为 Geist 主题。

### 3.3 读数与界面约束

- **缺测与旧样本显示**：`MetricReading.vue` 在指标为 `null | undefined` 时显示 `缺测` / `—`，不以 `0%` 冒充低负载；当样本处于 `stale` 状态时显式标记旧样本并展示最后实质变更时间。
- **界面克制原则**：不堆砌欢迎大 Banner、巨型 KPI 数字块、无意义英文副标题或高饱和霓虹特效，将主要视口面积留给主机卡片与对象明细。

---

## 4. 内核边界与插件清单

### 4.1 内核常驻能力（不可关闭）

1. **主机身份与探针连接**：管理主机档案、每机独立探针凭据签发/轮换/吊销、心跳新鲜度状态机与异常记录。
2. **管理员鉴权与端口隔离**：单密钥管理员登录会话（Cookie / `X-OHP-Admin-Key`，支持通过引导页或系统设置将自定义密钥以 PBKDF2-HMAC-SHA256 哈希落库覆盖环境变量）与 `:19114` 探针隔离监听。
3. **统一确认弹窗、事务性插件设置与 6 态只追加审计日志**：
   - 主动变更操作经前端 `requestConfirm` 确认与后端 `viaConfirmation` 校验，结果写入只追加表 `audit_logs`。
   - **插件设置同事务审计（PR #3）**：`PUT/DELETE /api/v1/plugins/{id}/settings` 通过 `UpsertPluginSettingAudited` / `DeletePluginSettingAudited` 在同一 PostgreSQL 事务中提交配置变更与审计记录；审计写入失败则配置回滚，杜绝静默成功。
   - **分阶段审计结果状态（PR #4）**：在既有 `success`（成功）/ `failed`（失败）/ `blocked`（拦截）之外，新增 `confirmed`（已确认：操作已确认待向上游提交）、`accepted`（已受理：外部面板/异步任务已接收请求但尚未最终确认完成）与 `unconfirmed`（结果未确认：请求已发出但网络/超时导致结果未知，提示核实而非盲目重试），客观区分「指令已受理」与「状态已生效」。
4. **默认 Geist 主题基线、首次初始化引导与原生 Claude AI 核心**：作为底层常驻能力始终可用。

### 4.2 12 个可开关内置插件 + 1 个原生内置核心（Claude AI）

所有插件状态持久化于 PostgreSQL `plugin_configs` 表（静态 Demo 模式下存 `localStorage('sc_plugins_v1')`），前端通过 `src/plugins/registry.ts` 自动发现：

| `PluginId` | 中文名 | 类别 | 可开关 | 默认启用 | 主要扩展点与职责 |
| :--- | :--- | :--- | :---: | :---: | :--- |
| `monitoring` | 监控与磁盘 | `observability` | 是 | 启用 | 首页指标摘要 + 单机「监控与磁盘」页签（去重挂载点） |
| `systemd` | systemd 服务 | `runtime` | 是 | 启用 | 异常 unit 胶囊 + 单机「systemd」页签 + unit 编辑与重载 |
| `docker` | Docker 容器 | `runtime` | 是 | 启用 | 容器运行摘要 + 单机「Docker」页签 + 日志/Inspect/Compose 编排编辑 |
| `network` | 网络与防火墙 | `edge` | 是 | 启用 | 公网暴露端口提示 + 单机「网络与防火墙」页签 + UFW 规则受控管理 |
| `nginx` | Nginx 站点 | `edge` | 是 | 启用 | 5xx / 证书临期提示 + 单机多来源「站点」页签中的本机 Nginx 来源（PR #5） + 域名/服务双向关联 |
| `domains` | 域名资产 | `edge` | 是 | 启用 | 一级导航 `/domains` + Cloudflare / 阿里云 DNS / 腾讯云 DNS API 3.0 / DNSPod Token 四云商多账号同步与记录管理 |
| `certificates` | 自动证书 | `security` | 是 | 启用 | 一级导航 `/certificates` + 共享 DNS 账号池、多 CA ACME DNS-01 自动签发续期、受管主机文件 / 1Panel / 宝塔多目标下发与观测漂移对照（`RegisterPlugin` 自注册） |
| `ssh` | SSH 与公钥 | `security` | 是 | 启用 | 单机「SSH 与公钥」页签 + 授权公钥查看与管理 |
| `web-ssh` | SSH 网页终端 | `security` | 是 | 启用 | 单机「SSH 终端」页签（xterm.js + WebSocket 中继，`RegisterPlugin` 自注册） |
| `bt-panel` | 宝塔面板 | `integration` | 是 | **关闭** | 单机「宝塔面板」页签 + 主机设置卡片 + `RuntimeProvider`（`RegisterPlugin` 自注册） |
| `one-panel` | 1Panel | `integration` | 是 | **关闭** | 按主机接入 1Panel v1/v2 官方 API（PR #6）：应用、防火墙、计划任务与数据库备份；OpenResty 站点纳入单机「站点」页签，写操作受主机写锁、绑定修订校验与双阶段审计约束（`RegisterPlugin` 自注册） |
| `looseleaf-theme` | 纸墨手绘主题 | `appearance` | 是 | **关闭** | 可选纸墨手绘外观层，在「系统设置 → 常规与外观」切换，停用回退默认 Geist |
| `claude` | Claude 排查助手 | `assistant` | **否**（原生内置核心） | 启用 | 全局右侧抽屉 + 35 个内置与官方 API 工具（6 大能力域） + AI 权限与白名单中心 + MCP 端点 |

### 4.3 停用插件时的降级行为

1. **隐藏入口 / 回退主题 / 隐藏关联 MCP 工具**：停用功能插件立即隐藏对应导航、单机页签（或从多来源「站点」移除对应来源）与卡片摘要；停用 `looseleaf-theme` 立即回退至 `geist`；停用 `one-panel` 时其 7 个 AI 工具同步从 MCP `tools/list` 中隐藏。
2. **旧链接提示与后端 403**：通过书签或历史链接访问已停用模块时展示受控停用提示页；后端对应路由返回 `403 plugin_disabled`。
3. **保留数据且不影响宿主机**：停用操作不删除 `plugin_settings` 或业务表中的任何历史记录，也不会停止宿主机上正在运行的容器、服务或面板；开关变更本身写入 `audit_logs`。

### 4.4 插件与设置：4 组系统设置、初始化引导与系统治理

`/plugins?tab=settings`（「系统设置」，`SystemSettingsPane.vue`）按运维关注面拆分为 4 个逻辑分组：

| 分组 | 核心能力与配置项 | 关联接口 / 存储 |
| :--- | :--- | :--- |
| **1. 常规与外观** | 外观主题（默认 Geist / 可选 `looseleaf-theme` 与明暗模式）、默认探针上报地址（DB 覆盖 `OHP_DEFAULT_PROBE_SERVER_URL`）、重新打开 `/onboarding?revisit=1` 初始化引导 | `GET/PUT /api/v1/onboarding/config`、`POST /api/v1/onboarding/reopen`、`system_onboarding` |
| **2. 安全与凭据** | 控制面管理员密钥轮换（PBKDF2-HMAC-SHA256 哈希写入 `system_onboarding.admin_key_hash` 并刷新当前会话）、主控专用 Ed25519 SSH 公钥与授权命令一键复制 | `PUT /api/v1/onboarding/config`、`GET /api/v1/kernel/info` |
| **3. Claude AI 与权限** | 双引擎模型配置与连通性测试、4 级按主机授权策略与全局写急停开关、**AI 权限与白名单中心**（6 大能力域 34 工具三态矩阵、动态 SSH 命令白名单/可读目录/黑名单与规则测试器） | `/api/v1/claude/config*`、`/api/v1/claude/policies`、`/api/v1/claude/permissions*` |
| **4. 版本与系统** | **系统版本检测与升级中心**：检测 GitHub 最新版本、主控 Docker 两阶段安全一键更新（阶段 1 同步拉取镜像并保留 `.env` 备份，失败零中断；阶段 2 脱离容器重启并在完成后执行 `docker image prune -f --filter "until=24h"` 清理旧镜像，跳过 `ohp-postgres`）、受管主机探针单机/批量 SSH `--upgrade-only` 一键升级（保留既有探针凭据）；**数据保留与存储**：配置历史采样保留天数、实时查看库体积/采样表体积/行数与一键分批清理 | `GET /api/v1/system/update-check`、`POST /api/v1/system/self-upgrade`、`POST /api/v1/hosts/{id}/probe/upgrade`、`PUT /api/v1/system/metrics/retention`、`POST /api/v1/system/metrics/prune` |

- **首次初始化引导（`/onboarding`）**：共 4 步（`基础与安全` → `接入主机` → `扩展能力` → `就绪总览`），涵盖探针上报地址、自定义管理密钥、首台主机接入指引以及可选插件与 Claude AI 快速配置；后端接口 `GET /api/v1/onboarding/status`、`PUT /api/v1/onboarding/config`、`POST /api/v1/onboarding/complete`、`POST /api/v1/onboarding/reopen` 均受管理员鉴权保护。

---

## 5. 生产容器拓扑、只读探针与 PostgreSQL 18 存储

### 5.1 四容器生产部署拓扑（`docker-compose.yml`）

```text
[被控节点 Linux]                               [主控宿主机 Docker Compose (ohp-net)]
  ohp-probe (非 root 只读用户)                    ├─ ohp-web (Nginx 静态前端 + 反代, :19113 -> :80, read_only)
   ├─ 读 /proc, /sys, statfs                      ├─ ohp-api (Go ohpd 控制面, cap_drop: ALL)
   ├─ 只读采集 systemd / Docker / Nginx 状态      │    ├─ 127.0.0.1:18090  管理 API / WebSocket / MCP
   ├─ 零入站监听端口 (Outbound-Only)  ──HTTPS──▶  │    ├─ 0.0.0.0:19114    纯探针上报 / health / install
   └─ 不接收、不执行任何远程命令                   │    └─ 挂载 ./data/ssh:/etc/ohp/ssh（主控 Ed25519 密钥与 known_hosts）
                                                  ├─ ohp-postgres (postgres:18-alpine, 仅内网, 挂载 ./data/postgres:/var/lib/postgresql)
  被控节点 sshd  ◀════ 主控受控 SSH ══════════════  └─ ohp-claude (Claude Code CLI Runner, 内网 :18095, 无宿主机端口, mem_limit 768m)
                                                       ├─ 挂载 ./data/claude:/home/claude/.claude
                                                       └─ 通过短时 X-OHP-Run-Token 回连 ohp-api /api/v1/mcp
```

关键安全与运维边界：
- **单目录持久化挂载与端口约定**：`ohp-web` 默认映射 `${OHP_WEB_PORT:-19113}:80`；所有持久化数据收敛至宿主机单目录 `./data/{postgres,ssh,claude}` 绑定挂载，替代早期 Docker 命名卷，便于整体备份与迁移。
- **日志轮转与资源配额**：四个容器统一启用 `json-file` 日志轮转（`max-size: 10m`、`max-file: 3`）；`ohp-claude` 配置 `mem_limit: ${OHP_CLAUDE_MEM_LIMIT:-768m}` 与 `NODE_OPTIONS=--max-old-space-size=384`，防止长会话内存膨胀影响宿主机。
- **探针出站只读**：`ohp-probe` 以非 root 系统用户运行（systemd 启用 `NoNewPrivileges=true`、`ProtectSystem=strict`），不监听任何端口，上报响应不包含命令下发字段。
- **双端口隔离**：`:19114` 仅暴露 `GET /api/v1/health`、`POST /api/v1/probe/report`、`GET /install/probe.sh` 与 `GET /install/bin/{filename}`；管理接口、Web SSH 与 `/api/v1/mcp` 仅挂载在 `:18090` 管理端口。
- **每机独立凭据**：每台节点拥有独立 `credential_id` 与高熵 Token（数据库仅存哈希），支持单机轮换与吊销。
- **AI 容器凭据隔离**：`ohp-claude` 容器不暴露宿主机端口，不挂载 `/etc/ohp/ssh`，也不持有数据库密码或 `OHP_ADMIN_KEY`。

### 5.2 上报口径与采样新鲜度状态机

- **指标采集口径**：CPU 取 `/proc/stat` 窗口差值（无法计算时上报 `null`）；内存按 `MemTotal - MemAvailable` 计算；网络速率过滤 `lo`、`docker*`、`veth*`、`br-*`、`virbr*` 等虚拟网卡；磁盘解析 `/proc/self/mountinfo` 过滤伪文件系统并对同块设备的 bind mount 去重。
- **新鲜度判定（`online | stale | disconnected`）**：
  - **缺测 ≠ 0%**：采集失败或受限时保持 `NULL`，前端显示 `缺测` / `—`。
  - **重复旧样本 ≠ 新采样**：`payload_digest` 连续无变化且超过阈值时，推进 `last_sample_at` 但不推进 `last_sample_changed_at`，标记 `stale`。
  - **断联 ≠ 故障恢复**：超时未上报时置为 `disconnected`，冻结最后快照并保留全部未解除异常，同时拦截该主机的主动写操作并返回 `409 Conflict`。

### 5.3 PostgreSQL 18 生产表结构（`backend/migrations/001`–`025`）

| 领域 | 核心数据表 | 说明 |
| :--- | :--- | :--- |
| **系统引导与保留** | `system_onboarding` | 单例表（迁移 `021` + `025`），记录首次引导状态、DB 级 `probe_server_url` 覆盖、PBKDF2-HMAC-SHA256 管理密钥哈希与 `metric_retention_days` 保留天数覆盖 |
| **主机与探针** | `hosts`、`host_credentials`、`host_metric_snapshots`、`host_inventory_snapshots`、`host_anomalies`、`host_ssh_configs` | 节点主档、独立凭据哈希、指标与资产快照（迁移 `025` 为 `host_metric_snapshots(received_at)` 建立索引以支撑低锁分批清理）、活跃异常及主控 SSH 目标配置 |
| **业务与域名** | `projects`、`business_services`、`deployment_instances`、`registered_domains`、`hostname_endpoints`、`endpoint_observations`、`domain_dns_records`、`dns_provider_accounts` | 四层业务拓扑、注册域与入口单点观测、DNS 记录缓存与加密多账号凭据（迁移 `022` 扩展支持 `cloudflare` / `aliyun` / `tencentcloud` / `dnspod` 四家提供商） |
| **插件与集成** | `plugin_configs`、`plugin_settings`、`host_bt_bindings` | 插件启停开关、按 `(plugin_id, scope_host_id)` 隔离的 AES-256-GCM 加密设置表（承载 `one-panel` 与社区插件按主机配置，保存/清除与审计同事务提交）、宝塔按主机加密绑定表 |
| **审计与 AI** | `audit_logs`、`claude_config`、`claude_host_policies`、`claude_tool_policies`、`claude_command_rules`、`claude_sessions`、`claude_messages`、`claude_approvals` | 只追加审计流水（迁移 `023` 扩展 6 种结果状态 `success \| blocked \| failed \| confirmed \| accepted \| unconfirmed`）、Claude 双引擎配置、4 级主机策略、三态工具权限矩阵与动态 SSH 命令规则（迁移 `024`）、多轮会话与 Diff 审批记录 |

### 5.4 历史采样数据保留与存储治理

- **环境变量与 UI 双层配置**：`OHP_METRIC_RETENTION_DAYS` 默认保留 `30` 天；管理员可在「系统设置 → 版本与系统 → 数据保留与存储」写入 DB 覆盖值（`system_onboarding.metric_retention_days`，支持 `0–3650` 天，`0` 表示关闭自动清理）。
- **低锁分批清理与最新快照保护**：后端 `StartSweeper` 每小时自动运行 `PruneMetricsNow`，结合迁移 `025` 的 `idx_host_metric_snapshots_received_at` 索引按有界批次删除过期 `host_metric_snapshots`，并**始终保留每台主机的最新一条快照**，不中断探针上报与面板查询。
- **实时存储观测与一键清理**：`GET /api/v1/kernel/info` 实时返回数据库总体积（`databaseSizeBytes`）、历史采样表体积（`metricTableSizeBytes`）与采样行数（`metricSnapshotRows`）；管理员可通过 `PUT /api/v1/system/metrics/retention` 调整保留天数，或通过 `POST /api/v1/system/metrics/prune`（需二次确认并记录审计日志）立即执行分批清理。

---

## 6. Claude AI 运维助手架构（原生内置核心）

Claude AI 作为不可关闭的原生内置核心运行于控制面侧，由管理员在 `/plugins?tab=settings`（「Claude AI 与权限」分组）中统一配置模型、主机授权、工具能力矩阵与命令规则，支持排查、受控变更与外部 MCP 接入。

### 6.1 双执行引擎与多模型兼容

`claude_config.runtime_mode` 支持两种运行模式，均兼容 `api_format = 'anthropic'` 与 `api_format = 'openai'`：

| 模式 | 执行路径 | 特点与适用场景 |
| :--- | :--- | :--- |
| **`claude-code`（默认）** | `ohp-api` → 内部请求 `ohp-claude` 容器（`:18095`，内存上限 `768m`）运行 Claude Code CLI → 通过短时 `X-OHP-Run-Token` 回连 `POST /api/v1/mcp` | 具备完整多步推理、工具编排与 CLI 会话持久化（`cli_session_id`）。选择 `openai` 格式时，容器内 `deploy/claude-runner/openai-bridge.mjs` 启动本地协议桥接，将 Anthropic Messages 请求透明转换为 OpenAI Chat Completions，兼容 OpenAI、DeepSeek、Ollama 及各类 OpenAI 兼容网关。 |
| **`direct-api`** | `ohp-api` 直接与上游模型 API 完成多轮工具调用循环 | 不依赖 `ohp-claude` 容器即可运行，部署更轻量，同样支持 Anthropic 与 OpenAI 兼容接口。 |

### 6.2 35 个内置与官方 API 工具清单（6 大能力域）

工具定义于 `backend/internal/ohpd/claude_tools.go` 与 `claude_onepanel_tools.go`，共覆盖 6 大能力域 35 个工具（含限时暴露的 `ssh_debug_exec`）：

| 能力域 | 数量 | 工具名 | 默认策略与执行方式 |
| :--- | :---: | :--- | :--- |
| **主机与服务巡检**（`host_read`） | 15 | `list_hosts`、`get_host_detail`、`list_services`、`list_domains`、`list_certificates`、`read_docker_logs`、`inspect_docker`、`read_compose_file`、`read_systemd_unit`、`read_journalctl`、`list_host_processes`、`get_live_network`、`nginx_test`、`open_web_ssh`、`inspect_host_disk_usage` | 全部默认 `auto`；API 快照或只读 SSH 采集，`read_only` 及以上主机策略可用 |
| **服务与配置运维**（`host_ops`） | 3 | `run_host_action`、`write_compose_file`、`write_systemd_unit` | 全部默认 `confirm`；受主机策略与 `global_write_kill_switch` 约束，写配置前自动校验语法与备份，失败自动回滚 |
| **域名与 DNS**（`dns`） | 5 | 只读（2）：`list_dns_records`、`probe_endpoint`；写入（3）：`create_dns_record`、`update_dns_record`、`delete_dns_record` | 只读默认 `auto`，写入默认 `confirm`；直接经控制面官方云商 API 操作 Cloudflare / 阿里云 / 腾讯云 / DNSPod 解析并同步快照 |
| **宝塔面板联动**（`bt_panel`） | 3 | 只读（1）：`bt_list_sites`；写入（2）：`bt_create_reverse_proxy_site`、`bt_set_site_ssl` | 只读默认 `auto`，写入默认 `confirm`；经宝塔官方 API 操作，绝不向模型暴露宝塔 API Key，`bt_set_site_ssl` 支持服务端 `copyFromSite` 直接复用同机证书（零私钥入上下文） |
| **1Panel 面板联动**（`one_panel`） | 7 | 只读（2）：`onepanel_list_overview`、`onepanel_read_logs`；写入（5）：`onepanel_operate_app`、`onepanel_toggle_website`、`onepanel_operate_cronjob`、`onepanel_manage_firewall`、`onepanel_backup_database` | 只读默认 `auto`，写入默认 `confirm`；经 1Panel v1/v2 官方 API 操作，写工具复用主机写锁、绑定修订校验与分阶段审计，日志返回自动截断与密钥脱敏 |
| **SSH 命令通道**（`ssh`） | 2 | `ssh_readonly_inspect`（默认 `auto`）、`ssh_debug_exec`（默认 `confirm`） | `ssh_readonly_inspect` 受动态命令白名单、可读目录与安全管道校验约束；`ssh_debug_exec` 仅在目标主机显式开启且未过期的临时调试窗口内可用，并受安全红线与黑名单约束 |

**插件感知与策略感知的 MCP 工具隐藏（`visibleClaudeToolCatalog`）**：
- 当 `one-panel` 插件处于停用状态时，7 个 `one_panel` 域工具自动从 MCP `tools/list` 响应中隐藏（零冗余 Token 消耗），直接调用也会被拒绝。
- 当任意工具在权限矩阵中被设为 `deny`（禁用）时，自动从 `tools/list` 中隐藏。
- `ssh_debug_exec` 仅在至少存在一台主机处于有效临时调试窗口时才向 `tools/list` 暴露。

### 6.3 4 级按主机授权策略、AI 权限与白名单中心、Diff 审批与画中画终端

1. **4 级主机权限策略（`claude_host_policies.permission_tier`）** + **全局写操作急停开关（`global_write_kill_switch`）**：
   - `disabled`：禁止 AI 访问该主机（连只读工具也拦截）。
   - `read_only`（默认）：仅允许执行只读类工具与白名单只读命令，拦截所有写工具。
   - `confirm_write`：允许提出受控写操作，但执行前自动创建挂起记录写入 `claude_approvals` 并在抽屉弹出 **Diff 审批卡片**，必须经管理员点击批准（`POST /api/v1/claude/approvals/{id}/decision`）后才真正执行。
   - `full_access`：允许直接执行受控运维动作与配置写入，但仍受能力矩阵中的 `confirm`/`deny` 覆盖、危险命令安全红线、自定义黑名单、`global_write_kill_switch` 与完整审计日志约束。
2. **AI 权限与白名单中心（迁移 `024`，`claude_tool_policies` & `claude_command_rules`）**：
   - **工具三态权限矩阵（`claude_tool_policies`）**：支持按 6 大能力域批量调整或按单工具细粒度配置三态模式——`auto`（自动放行）、`confirm`（审批确认）、`deny`（界面显示「禁用」并从 MCP 工具列表隐藏），支持一键恢复默认。
   - **动态 SSH 命令白名单、可读目录与黑名单（`claude_command_rules`）**：支持四类可启停规则——`builtin_cmd_override`（覆盖内置只读命令开关）、`custom_allow_cmd`（新增自定义允许命令，区分 `allow_auto` / `require_confirm`，L0 安全红线硬性禁止将 `rm` / `mkfs.*` / `dd` / `shutdown` / `reboot` / `sh` / `bash` / `python*` / `nc` / `iptables` / `ufw` 等高危程序设为自动放行）、`readonly_root`（管理允许读取的目录白名单）与 `custom_deny`（自定义黑名单拦截）。
   - **规则测试器（`POST /api/v1/claude/permissions/rules/test`）**：输入任意模拟 SSH 命令即可实时演练判定结果（`allow_auto` / `require_confirm` / `blocked`）与命中的具体规则，降低误拦截或放行过宽风险。
3. **画中画实时终端（PiP Live Terminal，`ClaudeLiveTerminalPip.vue`）**：
   - AI 执行 SSH 工具或通过 `open_web_ssh` 建议打开终端时，可在不遮挡主界面与对话流的前提下通过悬浮画中画窗口实时观察执行输出，或一键切入交互式 Web SSH。
4. **会话作用域冻结与防串台**：
   - 每个 `claude_sessions` 记录在创建时绑定不可变的 `scope`（`global | host | service | domain`）。跨页面切换并恢复历史会话时，上下文严格维持原作用域；若当前页面对象与会话作用域不一致，抽屉顶部给出明确提示并支持一键新建对应作用域会话。

### 6.4 生产后端接口与标准 MCP 端点

- **配置与主机策略**：`GET/PUT /api/v1/claude/config`、`POST /api/v1/claude/config/test`、`POST /api/v1/claude/config/models`、`GET /api/v1/claude/policies`、`GET/PUT /api/v1/claude/hosts/{id}/policy`、`POST /api/v1/claude/hosts/{id}/debug-shell`
- **AI 权限矩阵与命令规则**：`GET /api/v1/claude/permissions`、`PUT /api/v1/claude/permissions/tools`、`POST /api/v1/claude/permissions/tools/reset`、`POST /api/v1/claude/permissions/rules`、`PATCH/DELETE /api/v1/claude/permissions/rules/{id}`、`POST /api/v1/claude/permissions/rules/reset`、`POST /api/v1/claude/permissions/rules/test`
- **会话与审批**：`GET/POST /api/v1/claude/sessions`、`GET/PATCH/DELETE /api/v1/claude/sessions/{id}`、`POST /api/v1/claude/sessions/cleanup`、`POST /api/v1/claude/sessions/{id}/messages`（SSE 流式输出思考过程、工具调用、审批请求与增量回复）、`POST /api/v1/claude/sessions/{id}/cancel`、`POST /api/v1/claude/sessions/{id}/compact`、`POST /api/v1/claude/approvals/{id}/decision`
- **标准 MCP Streamable HTTP（`POST /api/v1/mcp`）**：实现 JSON-RPC 2.0（协议版本 `2025-03-26`，支持 `initialize`、`ping`、`tools/list`、`tools/call`），`tools/list` 按插件启用状态（如 `one-panel`）、工具 `deny` 策略与主机调试窗口动态裁剪；供 `ohp-claude` 容器通过临时 `X-OHP-Run-Token` 调用，也可供外部 MCP 客户端携带 `X-OHP-Admin-Key` 接入，且关闭了单请求 30s 写超时以支持交互式 Diff 审批等待。

---

## 7. 架构验收核对基线

以下基线同时适用于生产部署验收与静态 Demo 回归核对：

1. **多机巡检效率**：默认进入 `/`（服务器总览）一屏扫过多台主机，点击异常胶囊直达 `/hosts/:hostId?tab=<tab>&focus=<id>` 并高亮具体对象；首次部署经 `/onboarding` 4 步引导完成初始化。
2. **探针语义与存储治理**：缺测指标显示 `缺测` / `—` 而非 `0%`，重复旧样本标记 `stale` 并保留 `lastSampleChangedAt`，断联节点保留未解除异常并拦截写操作（`409`）；历史采样按保留策略低锁分批清理并始终保留每机最新快照。
3. **跨机拓扑、统一站点与域名互跳**：支持同一服务跨机异构混布（实例异常与入口状态分离展示）、同名进程不自动归并、单机多来源「站点」页签（本机 Nginx + 1Panel OpenResty）、四云商 DNS 同步，以及域名入口 ↔ 服务 ↔ 主机站点双向跳转与单点观测提示。
4. **插件热开关、事务审计与系统升级**：12 个可开关内置插件 + 1 个原生内置核心（Claude AI）职责清晰；停用插件后入口消失、旧链展示停用提示、后端返回 `403 plugin_disabled`、数据与宿主机服务不受影响；插件设置保存/清除与审计同事务提交，审计日志清晰区分 6 种状态；系统设置按 4 组组织，支持主控两阶段安全更新、探针一键升级与 Geist / `looseleaf-theme` 无刷新切换。
5. **Claude AI 双引擎与权限控制**：支持 `claude-code`（含 Anthropic ↔ OpenAI 桥接）与 `direct-api` 双引擎、6 大能力域 35 个工具、4 级按主机授权、三态能力权限矩阵（`auto`/`confirm`/`deny`）、动态 SSH 命令白名单/黑名单与规则测试器、`one-panel` 停用时 MCP 自动隐藏 7 工具、交互式 Diff 审批、画中画实时终端与标准 `POST /api/v1/mcp` 端点，且绝不暴露在 `:19114` 探针端口。
