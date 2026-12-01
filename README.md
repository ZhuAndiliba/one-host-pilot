# OH Pilot · One-Host Pilot

一台主宿主机统管多台 Ubuntu / Debian 服务器的微内核运维面板。

| 标识 | 名称 | 说明 |
| :--- | :--- | :--- |
| 项目名称 | **One-Host Pilot** | 面向个人与小团队的轻量级多主机运维控制面 |
| 仓库 / 包名 | `one-host-pilot` | 简称 **`OH Pilot`** |
| 主控守护进程 | `ohpd` | 规划运行于主宿主机的 Go 单二进制控制面 + PostgreSQL |
| 被管机探针 | `ohp-probe` | 低权限、零监听端口、纯出站 HTTPS 上报的只读采集探针 |

---

## 核心设计原则

1. **紧凑卡片总览与异常直达**
   - 首页默认以高信息密度紧凑卡片一屏扫过多台主机（吸收哪吒探针的巡检密度优势，但协议、模型与后端完全独立实现）。
   - 每条异常胶囊携带目标对象定位信息，点击直达对应单机的挂载点、容器、systemd 单元或 Nginx 站点并自动高亮。
2. **四层业务拓扑：`项目 → 服务 → 部署实例 → 服务器`**
   - 原生支持跨机、跨运行时混布（同一服务可同时包含 Docker 容器实例与 systemd 进程实例）。
   - **实例运行状态与入口检查分离**：单实例退出不等于整体不可用，入口 HTTP 200 也不掩盖冗余降级。
   - **同名进程不自动归并**：多台机器上的同名 `node` / `worker` 进程独立列示于未归属进程列表，避免误判集群关系。
3. **注册域台账 vs 主机名入口观测分离**
   - `RegisteredDomain` 管理根域名、注册商、到期时间与自动续费状态；`HostnameEndpoint` 管理具体 FQDN 的 DNS 解析、TLS 证书与 HTTP 探测。
   - 明确区分 **DNS 正确 ≠ 站点正常** 与 **单点观测 ≠ 全网生效**，并维持「域名入口 ↔ 业务服务 ↔ 主机 Nginx」三方互跳闭环。
4. **探针采样三大语义铁律**
   - **缺测 ≠ 0%**：无权限或采集失败的指标保持 `null`，界面显示 `缺测` / `—`，绝不以 `0%` 冒充低负载。
   - **重复旧样本 ≠ 新采样**：区分最近收到心跳时间（`lastSampleAt`）与样本内容实质变更时间（`lastSampleChangedAt`），停滞上报标记为 `stale` 旧样本。
   - **断联 ≠ 故障恢复**：节点探针失联后冻结最后快照并保留全部未确认异常，绝不自动清空告警。
5. **微内核 + 内置可开关插件**
   - 不可关闭的微内核收敛主机身份、探针连接、权限边界、高危二次确认闸门、操作审计流水与默认主题引擎。
   - 所有扩展能力与主题皮肤均作为随 `ohpd` 统一发行的内置插件（不设插件商店）：停用即撤入口、旧链接优雅降级提示、**绝不删数据、绝不停宿主机服务**。
6. **主控侧只读 Claude 排查与防串台**
   - Claude 仅运行于主控 `ohpd` 侧的严格只读模式，不注册任何写工具或 Shell 工具，识别执行类意图自动触发只读护栏并记录审计。
   - 每个排查会话在创建时冻结作用域（全局 / 主机 / 服务 / 域名），跨页恢复历史会话绝不串台，且回复支持可点击溯源跳转。

---

## 主题与内置插件

### 双层主题架构
- **默认内核主题（`shadcn/ui`）**：基于 Neutral / Zinc 极简工程风，内置日间 / 夜间 / 跟随系统三态切换，不可移除，作为外观插件停用后的默认回退基线。
- **内置外观主题插件（`looseleaf-theme`）**：Looseleaf 纸墨手绘外观层（确定性双笔 SVG 墨线、活页点阵纸面、装订边与斜纹排线进度条），**默认关闭**，可在侧栏或插件中心一键热切换并记入审计日志。

### 8 个内置运维功能插件

| 插件 ID | 名称 | 类别 | 默认状态 | 主要扩展点 |
| :--- | :--- | :--- | :--- | :--- |
| `monitoring` | 监控与磁盘 | 可观测性 | 启用 | 首页读数摘要、单机「监控与磁盘」（去重真实挂载点） |
| `systemd` | systemd 服务 | 运行时 | 启用 | 首页异常单元胶囊、单机「systemd」与受控重载/重启 |
| `docker` | Docker 容器 | 运行时 | 启用 | 首页容器异常胶囊、单机「Docker」与受控重启 |
| `network` | 网络与防火墙 | 网络与边缘 | 启用 | 单机「网络与防火墙」（监听端口暴露面 + UFW/nftables） |
| `nginx` | Nginx 站点 | 网络与边缘 | 启用 | 首页 5xx / 证书临期胶囊、单机「Nginx」与配置校验重载 |
| `domains` | 域名资产 | 网络与边缘 | 启用 | 左侧一级导航「域名资产」（注册域台账 + 入口观测） |
| `ssh` | SSH 与公钥 | 安全基线 | 启用 | 单机「SSH 与公钥」（授权公钥增删与 sshd/fail2ban 策略） |
| `claude` | Claude 只读排查 | 辅助排查 | 启用 | 全局右侧排查抽屉与各页面上下文一键唤起 |

---

## 技术栈

- **当前前端原型**：Vue 3.5 · TypeScript 5.8 · Vite 6 · Bun · shadcn-vue (`reka-ui`) · Tailwind CSS v4 · Lucide Vue Icons · IBM Plex Mono
- **后端真机规划**：Go 单二进制主控 `ohpd` · PostgreSQL 16 · 低权限纯出站只读探针 `ohp-probe`

---

## 目录结构

```text
one-host-pilot/
├── docs/
│   └── prototype-design.md          # 产品、领域模型与架构设计文档
├── index.html                       # 入口与首屏零闪烁主题初始化脚本
├── package.json
├── src/
│   ├── main.ts                      # 应用入口
│   ├── App.vue
│   ├── router/index.ts              # 路由表与动态页面标题
│   ├── types/domain.ts              # 核心领域模型 TypeScript 定义
│   ├── data/mockDataset.ts          # 7 台多区域主机、业务拓扑、域名与探针边界用例
│   ├── stores/
│   │   ├── ops.ts                   # 主机/服务/域名状态、内核二次确认闸门与审计流水
│   │   ├── plugins.ts               # 微内核内置插件注册与开关持久化
│   │   ├── theme.ts                 # 明暗三态与 shadcn/Looseleaf 外观层联动
│   │   └── claude.ts                # 作用域隔离的只读排查会话与只读护栏
│   ├── views/
│   │   ├── ServersOverviewView.vue  # 服务器总览（默认首页）
│   │   ├── HostDetailView.vue       # 单机详情（按启用插件装配页签）
│   │   ├── ServicesView.vue         # 项目 → 服务 → 部署实例拓扑与未归并进程
│   │   ├── DomainsView.vue          # 注册域台账与主机名入口观测
│   │   └── PluginsView.vue          # 微内核能力、插件开关与全局审计流水
│   ├── components/
│   │   ├── layout/AppShell.vue      # 响应式三栏/双栏/移动端抽屉壳层
│   │   ├── kernel/                  # 内核确认弹框与插件停用受控降级页
│   │   ├── claude/                  # 只读排查抽屉与防串台提示
│   │   ├── host/                    # 单机各插件页签组件
│   │   ├── services/                # 服务详情与未归并同名进程组件
│   │   ├── domains/                 # 注册域与主机名入口详情组件
│   │   ├── looseleaf/               # Looseleaf 确定性 SVG 墨线与读数组件
│   │   └── ui/                      # shadcn-vue 基础原语组件
│   ├── lib/                         # 确定性手绘路径算法 (ink.ts) 与样式工具
│   └── styles/                      # shadcn 默认主题与 Looseleaf 纸墨主题 Token
└── vite.config.ts
```

---

## 快速开始

确保本地已安装 [Bun](https://bun.sh/)（或 Node.js 20+）：

```bash
# 安装依赖
bun install

# 启动本地开发服务器
bun run dev

# 类型检查
bun run typecheck

# 生产构建（含 vue-tsc 校验）
bun run build
```

---

## 真机开发路线图

- [x] **阶段 1 · 前端交互原型**：完成 7 节点高密度巡检、探针三大语义铁律、跨机业务拓扑、域名双层台账、9 个内置插件热开关、双主题系统与 Claude 作用域隔离模拟。
- [ ] **阶段 2 · Go `ohpd` + PostgreSQL 内核**：实现主机注册、每机独立高熵凭据哈希鉴权、采样鲜度状态机、受控变更确认接口与只追加审计表。
- [ ] **阶段 3 · `ohp-probe` 只读上报**：实现非 root、零监听端口的纯出站 HTTPS 探针，内置 `/proc/self/mountinfo` 真实挂载去重与虚拟网卡过滤。
- [ ] **阶段 4 · 前端去 Mock 接入**：将 `useOpsStore()` / `usePluginStore()` 切换至 `ohpd` REST + SSE 实时数据流。
- [ ] **阶段 5 · 主控侧 Claude 只读接入**：在 `ohpd` 侧实现脱敏只读 `ContextAssembler`、会话持久化与 SSE 流式排查（零写工具边界）。

---

## 关联文档

- [产品与系统架构设计文档 (`docs/prototype-design.md`)](./docs/prototype-design.md)
