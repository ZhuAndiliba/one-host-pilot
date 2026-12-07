# 工作原理与安全架构

给想了解底层设计与安全边界的用户阅读；如果是首次安装，请直接从 [快速安装与首次登录](./quick-start.md) 开始。

::: tip 先体验再部署
无需安装任何环境，直接访问 <a href="/one-host-pilot/demo/" target="_self">在线互动 Demo</a>，即可在浏览器里体验多主机巡检、单机运维、模拟 Web SSH、多账号 DNS 与 AI 流式排障及 Diff 审批。
:::

---

## 核心定位与 1 分钟排障闭环

**One-Host Pilot（简称 `OH Pilot`）** 是一款自托管的轻量级多 Linux 服务器运维面板。你只需在**一台主控机**用 Docker Compose 拉起控制面，就能把分散在各云厂商的 **3–30 台 Linux VPS / 服务器**收拢到同一个控制台里，省去在探针页、本地 SSH 终端、宝塔 / Nginx 配置、云商 DNS 控制台与 AI 聊天窗口之间反复切换的麻烦：

- **监控与终端**：首页一屏汇总真实磁盘占用、CPU / 内存 / 负载与异常胶囊，点击直达对应容器、挂载点或服务；内置 `@xterm/xterm` 浏览器 Web SSH。
- **日常运维与多面板桥接**：支持 Docker Compose 按栈分组管理与 Diff 校验回滚、systemd 服务管理、统一 **站点（本机 Nginx + 1Panel OpenResty）** 管理、UFW 防火墙、SSH 公钥，以及可选的 **宝塔** / **1Panel** 桥接。
- **域名资产、自动证书与 AI 排障**：统一管理多账号 Cloudflare / 阿里云 / 腾讯云 / DNSPod 共享 DNS 账号、多 CA ACME DNS-01 自动证书签发续期与多目标下发；内置原生 **多模型 AI 运维助手**（Anthropic、OpenAI、DeepSeek、Gemini、Qwen、中转站与 Ollama）及 **35 项内置与官方 API 工具（6 大能力域）**。

### 1 分钟真实排障闭环

以一次磁盘告警为例：

1. **一屏定位**：在 **服务器总览** 看到 `hk-edge-01` 出现 `磁盘 /var/lib/docker 91%` 异常胶囊，点击直达该主机磁盘挂载详情。
2. **携带上下文提问**：打开右上角 AI 助手（自动带入当前主机上下文），询问「帮我看下 `hk-edge-01` 是什么占满了磁盘，优先查 Docker 日志和悬空镜像」。
3. **只读自动巡检**：AI 自动调用只读工具扫描大文件 Top 15 与 Docker 空间，快速定位到某个容器的 `json-file` 日志已涨至 18 GB，外加 4.2 GB 悬空镜像。
4. **红绿 Diff 审批生效**：你让 AI 给对应 `docker-compose.yml` 补上 `max-size: "50m"`、`max-file: "3"` 日志轮转并清理悬空镜像。AI 不会直接修改，而是弹出红绿 Diff 审批卡；点击 **批准执行** 后，主控自动备份原文件、执行 `docker compose config` 校验并生效，全程记入审计日志。

---

## 适用规模与实测资源占用

| 维度 | 典型建议与实测表现 |
| :--- | :--- |
| **管理规模** | 面向个人开发者与小团队，最适合管理 **3–30 台** Ubuntu / Debian 等主流 Linux 服务器（支持 `linux/amd64` 与 `linux/arm64` 混管） |
| **主控机配置** | 全量 4 容器常驻约 **95 MB**、AI 活跃峰值约 **500–950 MB**；管理 1–15 台主机推荐 **1–2 vCPU / 2 GB 内存**；1 GB 内存开 1–2 GB Swap 也可运行；若跳过 `ohp-claude` 改用 `direct-api` 直连模式（省约 750 MB 镜像磁盘与 300–600 MB 峰值内存），最低 **1 vCPU / 512 MB** 可运行 |
| **被管机开销** | 仅运行 Go 只读探针 `ohp-probe`（装有 Docker 时附带极轻量只读代理 `ohp-docker-ro-proxy`），常驻内存通常仅 **10–25 MB**，CPU 接近 0%，**不监听任何 TCP/UDP 端口** |

---

## 4 容器隔离拓扑与读写分离架构

OH Pilot 默认以 **4 个独立容器**运行在专属 Docker 网桥 `ohp-net` 中，所有容器均**不挂载宿主机 `/var/run/docker.sock`**，也**不开启 `privileged` 特权模式**；同时将**只读采集**与**远程写操作**拆成两条物理隔离的链路：

```text
                    ┌────────────────────────────────────────────────────────────┐
                    │              主控机 Docker Compose (ohp-net)               │
                    │                                                            │
  浏览器 ──HTTPS──▶ │  ohp-web (宿主机 :19113 → 容器 :80，只读根文件系统)        │
                    │    │ (容器内网 ohp-net)                                    │
                    │    ▼                                                       │
                    │  ohp-api (内网 ohp-api:18090 / 宿主机 127.0.0.1:18090)     │
                    │    ├──▶ ohp-postgres (内网 :5432，不对外暴露)               │
                    │    └──▶ ohp-claude   (内网 :18095，可选，无静态密钥)        │
                    │                                                            │
                    │  ohp-api 纯探针端口 (宿主机 0.0.0.0:19114)                  │
                    │  仅开放 4 个探针端点，任何管理与 MCP 路由一律返回 404        │
                    └───────────────▲────────────────────────────┬───────────────┘
                                    │                            │
                       每 15s 单向出站上报                远程运维操作 / Web SSH
                       零监听端口 / 非 root             主控专用 Ed25519 SSH 公钥
                                    │                            │
                    ┌───────────────┴────────────────────────────▼───────────────┐
                    │            被管 Linux 服务器（含宿主机自身）                │
                    │  ohp-probe (non-root) + 可选 ohp-docker-ro-proxy           │
                    │  sshd (仅信任主控专用 Ed25519 公钥)                         │
                    └────────────────────────────────────────────────────────────┘
```

### 4 容器职责与权限边界

| 容器名 | 镜像（GHCR 版） | 宿主机端口 | 持久化目录 | 职责与安全边界 |
| :--- | :--- | :--- | :--- | :--- |
| `ohp-postgres` | `postgres:18-alpine` | **无**（仅内网 `:5432`） | `./data/postgres:/var/lib/postgresql` | 存放主机元数据、探针快照、加密凭据与审计记录，不对外暴露端口 |
| `ohp-api` | `ghcr.io/zhuandiliba/one-host-pilot-api:latest` | `127.0.0.1:18090`（本机管理）<br>`0.0.0.0:19114`（纯探针） | `./data/ssh:/etc/ohp/ssh`（`0700`） | Go 控制面：`cap_drop: [ALL]`、注入 `host.docker.internal`；内置预编译 `linux/amd64` 与 `linux/arm64` 探针包与 `sha256sums.txt`，被管机直接从主控 `:19114` 拉取，无需访问 GitHub |
| `ohp-web` | `ghcr.io/zhuandiliba/one-host-pilot-web:latest` | `${OHP_WEB_PORT:-19113}:80` | 无（只读根文件系统 + tmpfs） | 静态前端 + 内置 Nginx 代理 `/api/` 与 `/install/`，与本地开发 `:5173` 错开 |
| `ohp-claude` | `ghcr.io/zhuandiliba/one-host-pilot-claude:latest` | **无**（仅内网 `:18095`） | `./data/claude:/home/claude/.claude`（`1000:1000`） | 可选容器：非 root 运行官方 `@anthropic-ai/claude-code` CLI，容器内无数据库密码、管理密钥或 SSH 私钥；每轮对话仅签发限 `POST /api/v1/mcp` 的短时令牌，结束立即失效 |

### `:19114` 纯探针端口白名单与状态语义

- **`:19114` 严格 4 路径白名单**：面向被管机开放的 `0.0.0.0:19114` 仅允许 `GET /api/v1/health`、`POST /api/v1/probe/report`（校验每机独立 SHA-256 令牌）、`GET /install/probe.sh` 与 `GET /install/bin/{filename}`；任何管理、登录、终端或 MCP 请求在 `:19114` 上均直接返回 `404`。
- **读写分离与断联保护**：探针仅负责非 root 单向只读采集，所有写变更均由 `ohp-api` 经独立 Ed25519 SSH 密钥执行。缺测指标直接显示「缺测」或 `—`（不伪装 `0%`）；超过 `120s` 无变化标为 `stale`；超过 `180s` 未收到上报标为 `disconnected`，保留最后现场与告警且**自动拦截所有写操作与 AI 写工具（返回 `409 Conflict`）**。

---

## 安全机制速览

- **面板登录与防爆破**：支持 `.env` 的 `OHP_ADMIN_KEY` 与面板自定义密钥（加盐 `PBKDF2-HMAC-SHA256` 存库，忘记时可通过 `OHP_FORCE_ENV_ADMIN_KEY=true` 应急回退）；签发 `HMAC-SHA256` 签名 `HttpOnly` Cookie（默认 `168` 小时，由 `OHP_SESSION_TTL_HOURS` 控制），同 IP 5 分钟内失败 10 次触发 `429` 限流，改密后既有会话全部作废。
- **CLI 与外部 MCP 鉴权**：管理 API 与 `/api/v1/mcp` 支持 `X-OHP-Admin-Key` 或 `Authorization: Bearer` 认证，并与 `:19114` 纯探针端口物理隔离。
- **AES-256-GCM 静态加密**：DNS、AI、宝塔与 1Panel 凭据均由 `OHP_SECRET_KEY` 经 **AES-256-GCM** 加密存入 PostgreSQL；各机探针令牌仅存 `SHA-256` 摘要，支持单机随时轮换或吊销。
- **探针零写权与只读 Docker 代理**：被管机 `ohp-probe` 以非 root 用户运行、不监听任何端口且不接收下行指令；Docker 容器元数据经只读代理 `ohp-docker-ro-proxy` 采集，避免把 `docker.sock` 写权限暴露给采集进程或主控容器。
- **全量审计、AI 权限控制与 L0 红线**：所有远程变更与 AI 写操作均写入只追加审计日志，35 项 AI 工具受四档主机权限、3 态能力矩阵与不可绕过的 L0 底层红线约束（详见 [配置 AI 运维助手](./claude-ai.md)）。DNS、宝塔与 1Panel 工具均由 `ohp-api` 服务端持钥代理调用，私钥与密钥绝不进入模型上下文（详见 [接入宝塔 / 1Panel 面板](./panel-bridges.md)）。

---

## 模块化插件体系与技术栈一览

### 12 个可开关内置插件 + 1 个原生内置核心

所有模块随主控统一打包发布，不依赖外部第三方插件源：
- **原生内置核心（不可停用）**：主机注册与独立凭据、探针状态追踪、SSH 运维通道、操作审计，以及原生 **Claude AI** 多模型运维助手。
- **12 个可开关内置插件**：
  - 基础运维：`monitoring`、`docker`、`systemd`、`nginx`、`network`、`ssh`、`web-ssh`
  - 面板桥接、资产与证书：`bt-panel`、`one-panel`、`domains`、`certificates`
  - 主题外观：`looseleaf-theme`（默认关闭，使用 Vercel Geist 外观）

在 **插件与设置 → 插件中心** 关闭插件仅隐藏入口，不会删除历史数据库记录，也不会停止被管机上的任何业务服务。

### 技术栈一览

| 层级 | 技术选型 |
| :--- | :--- |
| **控制面与探针** | Go 1.24 单二进制（`ohpd`、`ohp-probe`、`ohp-docker-ro-proxy`），内置交叉编译 `linux/amd64` 与 `linux/arm64` 探针包 |
| **数据库与加密** | PostgreSQL 18（`postgres:18-alpine`），DNS / AI / 宝塔 / 1Panel 凭据全部经 AES-256-GCM 静态加密存储 |
| **前端控制台** | Vue 3.5、TypeScript、Vite、Tailwind CSS v4、Reka UI、Vercel Geist 默认外观（含可选纸墨手绘主题）、`@xterm/xterm` |
| **AI 执行引擎** | 双引擎可选：独立 `node:22-slim` 容器运行官方 `@anthropic-ai/claude-code` CLI + Go 原生 `direct-api` 多模型直连 |

---

## 下一步

- 准备部署第一台主控机？前往 [快速安装与首次登录](./quick-start.md)。
- 准备绑定 HTTPS 域名或调优 `.env` 参数？查看 [HTTPS 反向代理与环境变量](./docker-architecture.md)。
- 想从源码本地开发，或把 OH Pilot 接入 Cursor / Claude Code CLI？查看 [源码运行与外部 MCP 接入](./development-and-mcp.md)。
