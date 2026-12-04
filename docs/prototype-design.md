# OH Pilot (One-Host Pilot) 产品与系统架构设计文档

> **文档范围**：面向多服务器运维面板原型阶段（Vue 3 前端交互验证）与后续生产演进（Go `ohpd` + PostgreSQL + 低权限只读探针 `ohp-probe` + 主控侧 Claude 只读集成）的统一技术基线。  
> **目标环境**：个人与小团队管理的 Ubuntu 22.04/24.04、Debian 12 多节点服务器集群（典型规模 3–30 台）。

---

## 1. 产品定位与信息架构

### 1.1 产品定位与核心原则

**OH Pilot**（全称 One-Host Pilot，包名 `one-host-pilot`）是一款面向个人与小团队、由一台主宿主机统管多台服务器的微内核运维面板，定位于 **“高频巡检 + 清晰拓扑 + 克制变更 + 只读辅助排查”**：

- **参考哪吒，但不依赖哪吒**：吸收哪吒探针在「首页紧凑卡片一眼扫过多台机器」上的高信息密度优势与合理采集口径，但在通信协议、数据模型、权限边界与后端实现上完全独立，不绑定任何第三方探针服务端。
- **高密度与低噪声并存**：科技感来自对齐的等宽读数、克制的纸墨层次和无歧义的状态语义，而非视觉装饰。
- **只读默认安全**：采集链路纯只读、AI 排查纯只读；所有写入/变更动作必须经过微内核统一确认与审计。
- **事实与推断分离**：严格区分“进程存活 vs 业务入口可用”、“DNS 匹配 vs 站点正常”、“单点观测 vs 全网生效”、“指标缺测 vs 数值为 0”、“探针断联 vs 故障恢复”。

### 1.2 一级导航与路由拓扑

系统以「服务器总览」为默认首页，所有核心资产形成可互跳的闭环路由：

| 导航入口 | 路由路径 | 核心职责 | 归属 |
| :--- | :--- | :--- | :--- |
| **服务器总览**（默认首页） | `/servers` | 紧凑卡片栅格，一屏扫过多台主机的探针鲜度、CPU/内存/负载/磁盘/网络读数、托管项目标签与异常直达胶囊 | 内核（由插件注入摘要） |
| **单机详情** | `/servers/:hostId?tab=<tab>&target=<id>` | 主机基础信息、探针鲜度与凭据状态、异常对象定位、以及按已启用插件挂载的专题标签（监控/systemd/Docker/网络/Nginx/SSH/审计） | 内核 + 6 个主机插件 |
| **项目与服务总览** | `/services`、`/services/:serviceId` | 按 `项目 → 服务 → 部署实例 → 服务器` 呈现业务视角状态、跨机异构部署拓扑、实例状态与入口检查对照及未归并同名进程清单 | 内核业务拓扑层 |
| **域名资产** | `/domains` | 分区管理「注册域台账（续费/到期）」与「主机名入口观测（DNS/TLS/HTTP）」，支持向服务与主机 Nginx 双向跳转 | `domains` 插件 |
| **插件中心** | `/plugins` | 9 个内置插件（8 个运维功能插件 + 1 个外观主题插件）的开关、扩展点说明、停用影响预览与配置审计入口 | 内核 |
| **Claude 快捷排查** | 全局右侧抽屉（不独占主路由） | 绑定当前上下文（全局/主机/服务/域名）发起只读排查，或跨页恢复历史会话（保留原作用域） | `claude` 插件 |

> **异常直达约定**：首页卡片上的每一条异常胶囊均携带 `{ pluginId, targetTab, targetObjectId }`，点击后直接导航至 `/servers/:hostId?tab=<targetTab>&target=<targetObjectId>`，并在目标列表（如 `/var/lib/docker` 挂载点、指定容器、systemd 单元或 Nginx 站点）自动高亮并展开详情。

### 1.3 响应式布局规范（三栏 / 双栏 / 移动端抽屉）

```text
宽屏 (≥1280px):  [ 左固定导航 216px ] [ 主工作区 1fr (粘性单行顶栏 + 高密度内容) ] [ 可折叠排查抽屉 380px ]
中屏 (768–1279): [ 左紧凑导航 64px  ] [ 主工作区 1fr                            ] (排查/详情改为覆盖式 Sheet)
窄屏 (<768px):   [ 顶部紧凑工具栏 (菜单触发左侧导航 Sheet + 排查按钮触发右侧 Sheet) ] + [ 单列堆叠紧凑卡片 ]
```

1. **宽屏三栏**：右侧 Claude 排查面板默认收起，保证首页默认可横向排布 2–3 列服务器紧凑卡片；展开后主区自适应收缩而不遮挡数据；用户可在「并排固定」与「收起」间切换。
2. **中屏双栏**：侧栏与排查面板均避免挤压卡片宽度，防止等宽数字折行错位，因此排查面板和单机对象详情统一使用覆盖式 `Sheet` 抽屉。
3. **窄屏/移动端**：左侧导航收进 `Sheet` 抽屉；卡片保持单列紧凑排布，核心指标采用 2×2 等宽网格保证可读性；操作确认使用居中模态 `Dialog`。
4. **顶部栏约束**：主区顶部仅保留单行上下文栏（高度 `44px–48px`）：左侧为当前视图标题/面包屑，右侧为筛选条件、主题切换与 Claude 唤起按钮，禁止堆叠多层工具栏。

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

四层结构解耦了“业务意图”与“机器运维”：

- **`Project`（项目）**：团队业务归属单元（`id`、`name`、`code`、`owner`、`environment`）。
- **`BusinessService`（业务服务）**：对外提供独立能力的逻辑服务（如 `prod-api`），同时持有聚合运行时状态 `runtimeRollupStatus`（`healthy | degraded | down | unknown`）与独立入口检查 `entryCheck`（`url`、`status`、`httpCode`、`latencyMs`、`checkedAt`）。
- **`DeploymentInstance`（部署实例）**：服务在具体主机上的落地承载（`hostId`、`runtimeType: 'docker' | 'systemd'`、`targetObjectId`、`processName`、`status: 'running' | 'exited' | 'restarting' | 'failed' | 'unknown'`、`version`、`port`）。
- **`ServerNode`（服务器节点）**：物理/虚拟宿主机（OS、内核、IP、探针状态、系统指标、宿主资源）。

#### 关键边界约束

1. **原生支持跨机混合部署**  
   同一 `BusinessService` 允许跨地域、跨运行时混布。例如「生产 API (`prod-api`)」同时包含香港节点 `hk-prod-01` 上的 Docker 容器实例与东京节点 `tyo-prod-01` 上的 systemd 原生进程实例。模型通过 `DeploymentInstance.runtimeType` 与 `targetObjectId` 指向不同插件域内的具体对象，不要求集群同构。
2. **实例运行状态与入口检查严格分离**  
   - 实例层反映后端冗余度（如 2 个实例中香港容器 `exited`、东京 systemd `running`，则 `runtimeRollupStatus = 'degraded'`）。
   - 入口层反映真实外部可用性（若上游已摘除异常节点，`entryCheck` 仍为 `HTTP 200 / ok`）。
   - UI 必须将两列并排展示：**实例退出不等于整体服务不可用**，同时**入口 200 绝不能掩盖单实例故障**。
3. **同名进程不自动归并**  
   多台机器上出现同名进程（例如 `hk-prod-01` 与 `sg-app-01` 均存在 `node` 或 `worker` 进程）时，系统**严禁按进程名自动合并为同一服务**。未经人工显式绑定的进程独立列示于 `unmappedHostProcesses`（未归属进程列表），避免将毫无关联的脚本、临时任务或不同项目误判为高可用集群。

### 2.3 域名资产模型：注册域与主机名入口分离

域名问题分属“资产续费风险”与“线上访问链路”，模型强制拆分为两个实体：

| 维度 | `RegisteredDomain`（注册域） | `HostnameEndpoint`（主机名入口） |
| :--- | :--- | :--- |
| **管理对象** | 根域名（如 `nebulaops.cn`、`edgecraft.dev`） | 具体访问 FQDN（如 `api.nebulaops.cn`、`admin.edgecraft.dev`） |
| **核心字段** | `registrar`、`autoRenew`、`registeredAt`、`expiresAt`、`daysUntilExpiry`、`nameservers`、`dnssec` | `recordType (A/AAAA/CNAME)`、`expectedValue`、`observedValue`、`dnsMatch`、`observedFrom`、`observedAt`、`tlsStatus`、`tlsDaysLeft`、`httpStatus`、`httpLatencyMs` |
| **告警关注点** | 域名过期导致解析全断、未开启自动续费的手动续费提醒 | 解析偏差、证书临期/不匹配、回源 502/504、延迟抖动 |

#### 关键边界约束

1. **DNS 正确 ≠ 站点正常**  
   `dnsMatch === true` 仅证明观测点解析到了预期 IP/CNAME，不代表业务可访问。例如 `api.nebulaops.cn` 的 A 记录完全匹配，但后端 Nginx 上游超时返回 `502`，界面必须明确呈现出「DNS 匹配」与「HTTP 502 异常」的分离状态，并给出诊断摘要。
2. **单点观测 ≠ 全网生效**  
   主服务器或单个探针发起的 DNS/HTTP 检查本质上是单点视图（受本地递归 DNS 缓存与地理位置影响）。所有观测结果必须展示 `observedFrom`、`observedAt` 与显式免责标识 `singlePointDisclaimer`（如“单点观测结果，不代表全网 TTL 缓存已同步生效”），绝不宣称“全球已生效”。
3. **域名 ↔ 服务 ↔ 主机 Nginx 三方互跳**  
   通过三组显式外键维系无歧义跳转闭环：
   - `HostnameEndpoint` 持有 `linkedServiceId`、`linkedHostId`、`linkedNginxSiteId`；
   - `BusinessService` 持有 `linkedEndpointIds`；
   - `NginxSite` 持有 `linkedServiceId`、`linkedEndpointIds`。  
   排障路径可在 1 次点击内完成：`域名入口 502` → `主机 Nginx 对应站点配置与证书状态` → `关联业务服务的跨机实例状态`。

---

## 3. 主题架构：默认 Vercel Geist 内核基线与 Looseleaf 外观主题插件

OH Pilot 将视觉外观拆分为 **「不可移除的默认内核主题」** 与 **「可开关的内置外观主题插件」** 两层，既保证开箱即用的现代极简工程默认观感，也允许用户随时按需切换至手绘纸墨风格：

### 3.0 默认内核主题（Vercel Geist，`html[data-skin="geist"]`）与主题插件化机制

1. **默认内核主题（`html[data-skin="geist"]`）**：
   - 遵循 [Vercel Geist Design System](https://vercel.com/geist/introduction) 极简高对比工程语言，作为内核内置默认主题常驻，**始终作为所有外观主题插件停用后的回退基线**。
   - **Geist 自托管字体栈**：通过 `@fontsource-variable/geist` 与 `@fontsource-variable/geist-mono` 随 Vite 本地打包（零外部 CDN 依赖），正文采用 `'Geist Variable'` + 中文无衬线回退栈，所有读数与代码统一采用 `'Geist Mono Variable'` 并开启 `tabular-nums`。
   - **10 阶中性色与语义色标**：定义完整的 `--ds-background-100/200`、`--ds-gray-100..1000`、`--ds-gray-alpha-100..1000` 及 `--ds-blue/green/amber/red/teal/purple/pink-*` 语义色阶。日间采用 `#ffffff` 卡片 / `#fafafa` 画布 / `#eaeaea`（`rgba(0,0,0,0.08)`）细线 / `#171717` 主前景 / `#666666` 次级前景；夜间采用 `#0a0a0a` 卡片 / `#000000` 纯黑画布 / `rgba(255,255,255,0.14)` 细线 / `#ededed` 主前景 / `#a1a1a1` 次级前景；所有语义色均满足 WCAG AA+ 对比度且零霓虹发光。
   - **Materials 细线边框与克制圆角**：以 `1px` 半透明细线（`--ds-shadow-border` / `--ds-gray-alpha-400`）替代厚重阴影或高饱和描边，阶梯圆角收敛为控件 `6px`（`0.375rem`）、卡片 `8px`（`0.5rem`）、浮层/弹窗 `12px`（`0.75rem`），并配套 `--ds-shadow-small/medium/menu/modal/tooltip` 纯中性微阴影。
   - **Double-Ring Focus（双环无障碍焦点）**：交互控件 `:focus-visible` 统一使用 `box-shadow: var(--ds-focus-ring)`（`0 0 0 2px var(--ds-background-100), 0 0 0 4px var(--ds-blue-700)`），兼顾高对比辨识度与零布局抖动。
   - **同极性左侧导航栏（Same-Polarity Left Rail）**：左侧导航通过 `--sb-*` Token 与主工作区保持同一明暗极性（日间 `#ffffff`/`#fafafa` + 细线分割 + `#171717` 激活指示条；夜间 `#000000`/`#0a0a0a` + 细线分割 + `#ededed` 激活指示条），消除深浅拼接割裂感。不渲染手绘抖动 SVG 边框、点阵纸面或荧光笔装饰。
2. **可选内置外观主题插件（`looseleaf-theme`，`html[data-skin="looseleaf"]`）**：
   - 作为 `category: 'appearance'` 内置插件随主控一同发行，**默认关闭（`defaultEnabled: false`）**，确保首次访问直接呈现标准 Vercel Geist 主题。
   - 在插件中心（或侧栏主题快捷入口）开启后即时切换为 Looseleaf 纸墨手绘外观层；停用后立即无刷新回退至内核默认 Vercel Geist 主题，且每次启停切换同样写入内核审计日志（不删任何数据、不影响宿主机服务）。
3. **状态联动与首屏零闪烁**：
   - `useThemeStore()` 单向读取 `usePluginStore().isEnabled('looseleaf-theme')`（避免 store 循环依赖），导出响应式 `activeSkin: ComputedRef<'geist' | 'looseleaf'>`、`activeThemeChoice: ComputedRef<ThemeSkin>`、`isLooseleaf: ComputedRef<boolean>` 及 `selectTheme(choice)` / `toggleLooseleafTheme()`。
   - `activeSkin` 变更时实时同步 `document.documentElement.dataset.skin` 并写入轻量缓存 `localStorage('sc_theme_skin')`；`index.html` 默认声明 `<html lang="zh-CN" data-skin="geist">`，内联首屏脚本在页面挂载前同步依据 `sc_theme_mode`（暗色模式）与 `sc_plugins_v1['looseleaf-theme']`（外观皮肤）预设 `html.dark`、`html[data-theme]` 与 `html[data-skin]`，彻底杜绝刷新闪烁。

### 3.1 Looseleaf (`kevintngo/looseleaf`) 纸墨主题插件三平面架构

`kevintngo/looseleaf` 原为基于 React 与 shadcn/ui 的手绘纸墨组件系统。本项目将其核心架构思想移植并封装为可插拔的 **`looseleaf-theme` 外观主题插件**，在 **Vue 3 + `reka-ui` + Tailwind CSS** 的高密度运维场景中按需启用：

```text
Layer 3 (前景)  Semantic DOM Controls     reka-ui 语义化交互控件（两种主题共用键盘导航、ARIA 与无障碍焦点环）
Layer 2 (中层)  Deterministic SVG Ink     仅在 looseleaf-theme 启用时由 src/lib/ink.ts 渲染固定种子手绘墨线（pointer-events: none）
Layer 1 (底层)  Theme CSS Surface         默认 Vercel Geist 10 阶中性表面与 Materials 细线，或启用插件后切换为温暖宣纸/深炭笔记纸面
```

1. **Paper Surface（纸面层）**：在 `looseleaf-theme` 启用时使用低饱和度纸张底色层级区分画布、卡片与浮层，提供极克制的微纸纹（噪声不透明度控制在 `2%–4%`，不影响文字对比度）；停用后自动回退为干净锐利的 Vercel Geist 背景与 Materials 表面层。
2. **Deterministic Seeded SVG Ink（确定性墨线层）**：
   - `src/lib/ink.ts` 采用确定性伪随机算法（如基于 `seed` 字符串哈希驱动 Mulberry32），根据容器尺寸与 `seed` 生成圆角矩形边框、水平/垂直分割线与轻微标记路径。
   - **确定性约束**：相同 `seed` 在重渲染、切路由、刷新页面后永远产出完全一致的 SVG 路径，避免画面“抖动闪烁”。
   - **运维克制约束**：线条宽度控制在 `1px–1.25px`，路径微扰振幅 `≤ 0.8px`，仅在 `isLooseleaf === true` 时挂载；严格尊重 `@media (prefers-reduced-motion: reduce)`，关闭非必要的描边或状态过渡动画。
3. **Semantic DOM Controls（语义化控件层）**：按钮、开关、输入框、标签页、确认弹框、抽屉均使用原生语义或 `reka-ui` 原语构建，确保两种主题下高密度表格与弹框均具备完整的 Tab 焦点顺序、`Esc` 关闭与无障碍属性。

### 3.2 设计 Token 与明暗切换（Light / Dark / System）

核心语义变量在默认主题（`html[data-skin="geist"]`，定义于 `src/styles/theme-geist.css`）与外观插件（`html[data-skin="looseleaf"]`，定义于 `src/styles/theme-looseleaf.css`）下共用统一 Token 契约，通过 `useThemeStore()` 同时管理明暗模式 `'light' | 'dark' | 'system'`（持久化于 `localStorage('sc_theme_mode')`，监听 `prefers-color-scheme` 并同步 `html.dark`）与外观皮肤 `'geist' | 'looseleaf'`（由插件开关驱动并同步 `html[data-skin]`）：

| Token 类别 | 核心变量 | 默认内核主题（`geist` 日 / 夜） | Looseleaf 插件主题（温暖宣纸 / 深炭笔记） |
| :--- | :--- | :--- | :--- |
| **背景与表面** | `--ds-background-200` / `--ds-background-100`（映射 `--ll-paper` / `--ll-surface`） | `#fafafa` 画布 / `#ffffff` 卡片（夜 `#000000` 纯黑画布 / `#0a0a0a` 卡片） | 暖米白画布、浅宣纸卡片（夜深炭蓝黑画布、炭灰卡片，禁纯 `#000`） |
| **前景文字** | `--ds-gray-1000` / `--ds-gray-900` / `--ds-gray-700`（映射 `--ll-ink` / `--ll-ink-muted`） | `#171717` / `#666666` 极简高对比（夜 `#ededed` / `#a1a1a1`） | 深炭墨黑、中墨灰、淡铅灰（夜柔和暖粉笔白、浅灰墨） |
| **边框与 Materials** | `--ds-gray-alpha-400` / `--ds-shadow-border` / `--ll-border` | `1px` 透明叠加细线（日 `#eaeaea` / `rgba(0,0,0,0.08)`，夜 `rgba(255,255,255,0.14)`）与纯中性微阴影 | 细腻钢笔墨线与双笔 SVG 描边（夜柔和银灰粉笔线） |
| **左侧导航（同极性）** | `--sb-bg` / `--sb-border` / `--sb-active-bg` / `--sb-active-bar` | 同极性浅灰/白侧栏 + `#171717` 激活条（夜 `#000000`/`#0a0a0a` + `#ededed` 激活条） | 纸张侧边活页装订栏与墨线分隔 |
| **焦点环与状态语义** | `--ds-focus-ring` / `--ds-green/amber/red-*`（映射 `--ll-ok/warn/danger`） | Double-Ring Focus（`2px` 表面隔离 + `4px` `--ds-blue-700`）与 Geist 10 阶无发光语义色 | 钢笔轮廓焦点环与松墨绿 / 赭石琥珀 / 朱砂红 / 褪色茶褐 |

### 3.3 高密度对齐读数规范

- **字体栈**：主界面采用自托管 `'Geist Variable'` 搭配中文系统无衬线字体栈（`PingFang SC` / `Hiragino Sans GB` / `Noto Sans SC` / `Microsoft YaHei`）；所有数值、百分比、IP、端口、时间戳、容器 ID、公钥指纹强制使用自托管 `'Geist Mono Variable'`（`@fontsource-variable/geist-mono`）并开启 `font-variant-numeric: tabular-nums`。
- **标准化读数单元（`MetricReading.vue`）**：
  - 统一“短中文标签 + 右对齐等宽读数 + 极细水平墨条（可选）”结构，确保跨卡片纵向扫视时小数点与单位对齐。
  - **缺测渲染铁律**：当指标为 `null | undefined` 时必须显示 `缺测` 或 `—`（配合 muted 样式），**严禁渲染 `0%` 或空进度条冒充低负载**。
  - **旧样本提示**：当 `isRepeatedSample` 或 `probeStatus === 'stale'` 时，读数旁叠加褪色/虚线状态标记，并支持悬浮查看 `lastSampleChangedAt`。

### 3.4 UI 反模式清单（严格禁止）

| 禁止项 | 反模式表现 | 正确做法 |
| :--- | :--- | :--- |
| **无大 Banner** | 顶部铺设欢迎横幅、插画头图或营销口号 | 页面打开首屏即进入可扫视的「服务器总览」紧凑卡片 |
| **无装饰性英文** | 为凑设计感堆砌无意义英文副标题（如 `SYSTEM TELEMETRY HUB`） | 全界面采用准确、简练的中文专业术语，仅保留必要技术专有名词（systemd、Docker、Nginx、TLS、HTTP、SSH） |
| **无霓虹与发光** | 暗黑模式使用高饱和青/紫霓虹边框、玻璃拟态重模糊与彩色发光投影 | 默认 Geist 夜间采用 `#000000` / `#0a0a0a` 高对比与 `1px` 细线层次，Looseleaf 启用时延续深炭纸墨隐喻，均靠清晰色阶区分状态 |
| **无大数字卡片** | 首屏摆放 4 个巨型 KPI 方块（如 64px 字号显示“在线 5 台”） | 统计计数压缩为顶部筛选条中的紧凑状态胶囊（≤28px 高），把 85% 面积留给主机卡片与对象明细 |
| **无过度手绘噪点** | 使用大号卡通贴纸、倾斜印章或粗抖动线条破坏数据对齐 | 仅在启用 `looseleaf-theme` 时对容器边线、分割线与小号状态墨标施加克制的确定性微扰 |

---

## 4. 微内核 + 内置插件机制

### 4.1 内核边界（Kernel Core）

微内核负责所有无法拆分、且必须保持强一致性的底盘能力，**不可被关闭**：

1. **主机身份（Host Identity）**：管理 `ServerNode` 主档、主机唯一标识、区域/云商、OS/内核版本与归属项目索引。
2. **连接与通道（Connectivity）**：维护探针上报接收、独立凭据校验、心跳超时判定与采样新鲜度状态机。
3. **权限与护栏（Permission & Guardrails）**：控制用户身份/只读模式，统一强制执行 Claude 只读限制。
4. **统一高危确认闸门（Confirmation Gate）**：任何可能影响运行状态的交互（重启容器、重载 systemd/Nginx、切换防火墙规则、添加/吊销 SSH 公钥）都必须调用内核 `requestConfirm(action)`，展示影响主机、目标对象、动作说明与风险提示，经用户显式确认后才可执行。
5. **统一审计日志（Audit Trail）**：记录每笔已确认操作与插件配置变更（`timestamp`、`actor`、`hostId?`、`targetType`、`targetLabel`、`action`、`result`、`detail`、`viaConfirmation`），支持全局审计与单机审计双视角检索。
6. **默认主题引擎（Default Vercel Geist Theme Baseline）**：内置标准 Vercel Geist（`html[data-skin="geist"]`）10 阶中性/语义色标、Materials 细线、Double-Ring Focus、同极性左侧栏与日/夜/跟随系统三态明暗切换，确保在未启用或停用任何外观主题插件时界面始终稳定回退。

### 4.2 9 个内置可开关插件与扩展点清单（8 个功能插件 + 1 个外观主题插件）

所有业务与外观扩展能力均作为内置插件注册到微内核，持久化开关状态（原型阶段存 `localStorage('sc_plugins_v1')`，旧缓存若缺失新增插件键则按 `defaultEnabled` 自动补齐且保留既有开关状态；生产阶段存 PostgreSQL `plugin_configs` 表）：

| `PluginId` | 中文名 | 类别 | 默认状态 | `cardSummaries`（首页卡片注入） | `navItems`（一级导航） | `hostTabs`（单机详情标签） | 其他扩展点 |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| `monitoring` | 系统监控 | 观测 (`observability`) | 启用 | CPU / 内存 / 负载 / 磁盘最高占比 / 网络速率 | — | 监控与磁盘（去重挂载点） | 指标异常直达 |
| `systemd` | systemd 服务 | 运行时 (`runtime`) | 启用 | 异常 unit 计数胶囊 | — | systemd | 关联服务实例定位 |
| `docker` | Docker 容器 | 运行时 (`runtime`) | 启用 | 容器运行/异常摘要 | — | Docker | 关联服务实例定位 |
| `network` | 网络与防火墙 | 网络安全 (`edge`) | 启用 | 公网暴露端口预警 | — | 网络与防火墙 | 防火墙规则受控切换 |
| `nginx` | Nginx 站点 | 入口反代 (`edge`) | 启用 | 5xx / 证书临期胶囊 | — | Nginx | 域名/服务三方互跳 |
| `domains` | 域名资产 | 外部入口 (`edge`) | 启用 | — | 域名资产 (`/domains`) | — | 注册域/入口互跳 |
| `ssh` | SSH 与公钥 | 访问安全 (`security`) | 启用 | — | — | SSH 与公钥 | 公钥增删与策略审计 |
| `claude` | Claude 快捷排查 | 辅助排障 (`assistant`) | 启用 | — | — | — | 全局侧栏抽屉 + 各页上下文唤起按钮 |
| `looseleaf-theme` | Looseleaf 纸墨手绘主题 | 外观主题 (`appearance`) | **关闭** | — | — | — | 扩展外观主题层（双笔 SVG 墨线、活页点阵纸面、硬偏移阴影、装订边与手写标题）；停用回退内核默认 Vercel Geist |

### 4.3 插件停用降级规则（四条硬约束）

当管理员在「插件中心」停用任意插件（例如停用 `docker`、`domains` 或外观插件 `looseleaf-theme`）时，系统严格执行以下降级行为：

1. **撤入口 / 回退默认外观**：功能插件立即隐藏其注册的所有 `navItems`、`hostTabs`、`cardSummaries` 区块及全局快捷唤起按钮，界面布局平滑重排不留空白残影；外观主题插件停用后立即将 `html[data-skin]` 切回 `geist`，无刷新回退至内核默认 Vercel Geist 外观。
2. **旧链接提示已停用**：通过浏览器书签、历史引用、服务/域名互跳链接或审计记录点击进入已停用插件的路由或 Tab 时，路由守卫与 Tab 容器统一渲染「该内置插件已停用」受控降级页，标明插件名称、当前数据安全说明，并提供“前往插件中心重新启用”按钮（不白屏、不报 404）。
3. **不删数据**：停用仅作用于控制面装配与可见性，**绝不清理或清空**数据库（或原型 `localStorage`）中的历史监控数据、域名台账、历史聊天会话与内核审计日志；重新启用后数据原样恢复。
4. **不停服务**：停用面板插件仅停止控制台对该模块的展示与入口挂载，**绝不向受管服务器下发任何停止容器、停止 systemd 单元、关闭 Nginx 或改动 SSH 配置的操作**。同时，插件的启停切换本身作为一次配置变更写入内核审计日志。

---

## 5. 后端 `ohpd` (Go + PostgreSQL) 与低权限只读探针 `ohp-probe` 架构

### 5.1 总体架构与零入站安全模型

```text
[被控节点 Ubuntu/Debian]                       [主宿主机控制面]
  ohp-probe (低权限只读用户)                       ohpd (Go 单二进制)
   ├─ 读 /proc, /sys, statfs                       ├─ HTTPS 接收 /api/v1/probe/report
   ├─ 只读查询 systemd / Docker / Nginx 状态        ├─ 凭据鉴权 + 鲜度状态机 + 异常引擎
   ├─ 不监听任何端口 (No Inbound Port)  ──HTTPS──▶ ├─ 静态前端 + REST/SSE API
   └─ 不接收/不执行任何远程命令          (单向推)    ├─ PostgreSQL 16 (元数据/快照/审计)
                                                   └─ 主控侧 Claude 只读上下文桥接
```

#### 安全硬边界

- **纯主动上报（Outbound-Only）**：`ohp-probe` 仅向 `ohpd` 发起出站 HTTPS POST 请求，进程内不绑定任何 TCP/UDP 监听端口，天然适配 NAT、内网机器与严格入站防火墙。
- **不接收命令（Zero Remote Execution）**：上报接口的响应体仅包含协议级控制信息（`ok`、`next_interval_sec`、`server_time`），**不存在命令下发字段与执行器**。即使 `ohpd` 遭到入侵，也无法通过只读探针批量接管被控节点。
- **每机独立凭据（Per-Host Credential）**：每台节点在内核注册时分配唯一 `credential_id` 与高熵密钥（`ohpd` 数据库仅保存哈希值，请求头携带 `X-Probe-Host-Id`、`X-Probe-Cred-Id` 与 `Authorization: Bearer <token>`）。支持单机吊销与平滑轮换，杜绝“全局共享密钥一泄全崩”。
- **最小系统权限**：探针以专用非 root 系统用户运行（systemd 单元开启 `NoNewPrivileges=true`、`ProtectSystem=strict`、`ReadOnlyPaths=/`），仅对必要的只读状态源授权，无写入宿主机文件系统权限。

### 5.2 上报协议与指标口径

#### 推荐上报报文结构（`POST /api/v1/probe/report`）

```json
{
  "host_id": "hk-prod-01",
  "credential_id": "cred_hk01_9f2a",
  "probe_version": "0.3.2",
  "boot_id": "7e1c4a90-...",
  "seq": 18422,
  "collected_at": "2026-11-30T08:30:00Z",
  "payload_digest": "sha256:4b91e0...",
  "metrics": {
    "cpu_pct": 42.6,
    "mem_used_gb": 5.8,
    "mem_total_gb": 8.0,
    "load1": 1.34,
    "disk_max_pct": 89.4,
    "net_rx_mbps": 18.2,
    "net_tx_mbps": null,
    "uptime_days": 47.3
  },
  "disks": [
    {
      "mount_point": "/var/lib/docker",
      "device": "/dev/vdb1",
      "fs_type": "ext4",
      "used_gb": 178.8,
      "total_gb": 200.0,
      "used_pct": 89.4,
      "inode_pct": 31.2
    }
  ]
}
```

#### 核心采集口径（参考哪吒合理实践并明确去重）

1. **CPU / 内存 / 网络**：
   - CPU 利用率取 `/proc/stat` 连续窗口差值；若因时钟回拨或采样不足无法计算，返回 `null`。
   - 内存已用按 `MemTotal - MemAvailable` 计算（而非简单的 `MemTotal - MemFree`），贴近真实可用余量。
   - 网络吞吐基于 `/proc/net/dev` 差值，默认过滤 `lo`、`docker*`、`veth*`、`br-*`、`virbr*` 等虚拟接口，避免容器内环回流量重复计入物理带宽。
2. **磁盘挂载点去重（Real Mount Deduplication）**：
   - 解析 `/proc/self/mountinfo`，先剔除伪文件系统（`tmpfs`、`devtmpfs`、`proc`、`sysfs`、`cgroup2`、`overlay`、`squashfs`、`nsfs`、`autofs`）。
   - 对指向同一块设备（相同 `major:minor` 或规范化后的 `device`）的多个 bind mount，按挂载路径深度与优先级保留主挂载点（例如保留 `/` 或 `/var/lib/docker`，丢弃容器内部映射挂载），防止同一块磁盘被重复累加或触发重复告警。

### 5.3 采样新鲜度与三大语义铁律

`ohpd` 对每台主机分别维护 `last_sample_at`（最近收到合法上报时间）、`last_sample_changed_at`（最近一次原始采样摘要/计数器发生实质变化时间）与 `probe_status`（`online | stale | disconnected`）：

| 语义铁律 | 触发条件 | 服务端处理 | 前端呈现要求 |
| :--- | :--- | :--- | :--- |
| **缺测 ≠ 0%** | 某指标因权限受限、采集失败或驱动不支持而上报 `null` | PostgreSQL 保持 `NULL`，不写默认 `0` | 显示 `缺测` / `—`，不渲染 0% 读数条 |
| **重复旧样本 ≠ 新采样** | 连续上报的 `payload_digest` 或底层采集时间戳未变化且超过新鲜度阈值（如 `>120s`） | 更新 `last_sample_at`，**不推进** `last_sample_changed_at`，置 `is_repeated_sample = true`、`probe_status = 'stale'` | 卡片与详情标记「旧样本」，明确展示最后实质更新时间与采样年龄 |
| **断联 ≠ 故障恢复** | 超过断联阈值（如 `>180s` 未收到上报） | 置 `probe_status = 'disconnected'`，**冻结最后快照且保留所有未确认异常**，绝不自动清空告警 | 卡片置为断联态，同时保留断联前未解除的磁盘/容器/服务异常胶囊 |

### 5.4 PostgreSQL 核心表规划

- **主机与探针**：`hosts`、`host_credentials`（存哈希与吊销状态）、`host_metric_snapshots`（按天分区或保留高频 7 天 + 降采样 90 天）、`host_inventory_snapshots`（systemd/docker/nginx/ports/disks 最新只读快照）、`host_anomalies`（含 `target_tab` 与 `target_object_id`）。
- **业务与域名**：`projects`、`business_services`、`deployment_instances`（带 `host_id` + `runtime_type` + `target_object_id` 唯一约束）、`registered_domains`、`hostname_endpoints`（含三方关联外键）、`endpoint_observations`（单点观测记录）。
- **内核与会话**：`plugin_configs`、`audit_logs`（只追加，按 `created_at` 与 `host_id` 建索引）、`claude_sessions`、`claude_messages`。

---

## 6. Claude 主服务器侧只读集成与作用域隔离设计

### 6.1 架构定位与只读护栏

Claude 不以通用聊天机器人形式存在，而是作为 **嵌入主宿主机 `ohpd` 侧的上下文感知只读排查助手**：

- **运行位置**：生产环境中 Claude 实例/API 客户端仅运行在主宿主机侧，严禁将模型凭证暴露给浏览器，也不在被控业务节点部署 AI Agent。
- **上下文只读组装**：由 `ohpd` 的 `ContextAssembler` 根据会话绑定的 `scope`，从 PostgreSQL 读取脱敏后的只读快照（系统读数、异常列表、最近 N 行只读日志摘录、Nginx 配置摘录、域名观测结果），自动剔除凭据哈希、私钥、环境变量密钥等敏感字段。
- **执行拦截护栏（Read-Only Guard）**：模型侧不注册任何写工具或 Shell 工具；后端与前端规则层同时检测执行类意图（如“帮我重启容器”“执行 rm/systemctl”“SSH 上去改配置”），触发 `readOnlyGuardTriggered = true`，明确告知只读边界，仅提供核查思路、人工操作指引或指向面板内的受控确认入口。

### 6.2 作用域绑定与防串台规则

每个会话 `ChatSession` 在创建时即绑定不可变的 `ChatScope`：

```ts
interface ChatScope {
  type: 'global' | 'host' | 'service' | 'domain'
  targetId?: string      // 如 'hk-prod-01' | 'svc-prod-api' | 'ep-api-nebula'
  label: string          // 如 'hk-prod-01 (香港生产)'
  sublabel?: string      // 如 'Ubuntu 24.04 · 2 项异常'
  routePath?: string     // 作用域对应的原始视图路由
}
```

**防串台铁律**：

1. **会话作用域冻结**：从任意页面（例如当前正在查看「域名资产」）打开历史会话列表并选中一条早期创建的「`hk-prod-01` 主机排查」会话时，该会话**严格维持 `scope = host:hk-prod-01`**，其上下文摘要、引用对象与回答依据绝不漂移到当前页面的域名对象。
2. **显式切换与新建**：当当前页面上下文与当前打开会话的 `scope` 不一致时，抽屉顶部明确标出「当前会话作用域」与「页面当前对象」，并提供一键按钮“基于当前页面新建排查会话”，杜绝隐式混用上下文。
3. **可点击引用溯源**：每条助手回复均可附带 `citations: { label, route }[]`，点击即可跳转并高亮对应主机标签、服务实例或域名入口，同时保持右侧会话不断开。

### 6.3 演进路径：原型本地模拟 → 主服务器实例实装

前端通过 `useClaudeStore()` 隔离底层传输与存储实现，确保两阶段切换零 UI 改动：

| 能力维度 | 阶段 A：当前前端原型 | 阶段 B：生产 `ohpd` 接入 |
| :--- | :--- | :--- |
| **会话持久化** | 浏览器 `localStorage('sc_claude_sessions_v1')` | PostgreSQL `claude_sessions` / `claude_messages` |
| **推理与上下文源** | 前端读取 `useOpsStore()` 实时内存状态，通过规则引擎生成精准排查结论与跳转引用 | `ohpd` 组装数据库只读快照，调用主宿主机侧 Claude 实例（API/本地受控进程） |
| **传输协议** | 同步/微延迟模拟回复 | `POST /api/v1/claude/sessions/:id/messages` + SSE (`text/event-stream`) 流式输出 |
| **只读安全校验** | 前端意图识别触发 `readOnlyGuardTriggered` | 后端零写工具权限 + 系统提示词强约束 + 响应策略审计 |

#### 后续后端演进接口契约

```text
GET    /api/v1/claude/sessions                 # 拉取历史会话列表（含冻结的 scope 元信息）
POST   /api/v1/claude/sessions                 # 按指定 scope 创建新会话（校验目标对象存在性）
GET    /api/v1/claude/sessions/:id             # 获取完整消息流与 citations
POST   /api/v1/claude/sessions/:id/messages    # 发送追问，SSE 流式返回增量文本、citations 与 guard 标记
DELETE /api/v1/claude/sessions/:id             # 删除会话记录（写内核审计）
```

---

## 7. 原型验证清单与演进对齐基线

为保证原型不仅是静态界面，而是可直接验收上述所有架构边界的“活规格”，前端原型与后续 `ohpd` 实现共同遵循以下核验基线：

1. **巡检效率**：默认进入「服务器总览」即可在一屏内扫过 6–7 台 Ubuntu/Debian 主机，点击异常胶囊直达具体挂载点、Docker 容器、systemd 单元或 Nginx 站点。
2. **探针三铁律可视化**：数据集明确覆盖「部分指标缺测（显示缺测非 0%）」、「重复旧样本（`stale` + `lastSampleChangedAt` 滞后）」与「节点断联仍保留未确认异常（断联≠恢复）」。
3. **跨机拓扑与边界**：覆盖「香港 Docker + 东京 systemd 跨机混布服务（单实例退出但入口 200）」与「同名 `node`/`worker` 进程不自动合并」。
4. **域名双层与互跳**：覆盖「注册域手动续费临期」、「DNS 匹配但站点 502」、「单点观测免责提示」、「TLS 临期」及域名 ↔ 服务 ↔ 主机 Nginx 三方双向跳转。
5. **微内核控制流与主题插件化**：9 个内置插件（8 个功能插件默认启用 + 1 个 `looseleaf-theme` 外观主题插件默认关闭，开箱呈现标准 Vercel Geist 默认主题）独立开关且持久化；功能插件停用后入口消失、旧链给出优雅停用提示、数据与审计留存，外观插件停用后秒回 Vercel Geist（`html[data-skin="geist"]`）；模拟写入操作（公钥增删、防火墙切换、服务重载等）与插件开关变更全部落盘审计日志。
6. **Claude 作用域隔离**：支持从首页、单机、服务、域名带上下文一键唤起，切换页面恢复历史会话不串台，输入运维执行类指令时触发只读拦截。
