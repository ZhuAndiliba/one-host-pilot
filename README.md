<p align="left">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./site/public/logo-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="./site/public/logo-light.svg" />
    <img src="./site/public/logo.svg" width="52" height="52" alt="OH Pilot Logo" />
  </picture>
</p>

# OH Pilot · One-Host Pilot

**轻量、自托管的 Linux 多机运维面板——一台主控管好你所有的 VPS 与服务器。**

在一个界面里完成多机监控、浏览器 Web SSH、Docker Compose 在线编辑与回滚、Nginx / systemd / UFW / 宝塔管理、多账号 Cloudflare 与阿里云 DNS 解析，以及支持审批确认的多模型 AI 运维助手。

- **官方文档与官网**：[https://zhuandiliba.github.io/one-host-pilot/](https://zhuandiliba.github.io/one-host-pilot/)
- **在线互动 Demo（免部署体验）**：[https://zhuandiliba.github.io/one-host-pilot/demo/](https://zhuandiliba.github.io/one-host-pilot/demo/)
- **快速开始指南**：[https://zhuandiliba.github.io/one-host-pilot/guide/quick-start.html](https://zhuandiliba.github.io/one-host-pilot/guide/quick-start.html)
- **许可声明**：仅限个人学习、研究与非商业自用，**未经授权禁止任何形式的商业用途**（详见文末 [使用许可与声明](#使用许可与声明禁止商用) 与 [LICENSE](./LICENSE)）。

---

## 核心功能一览

- **多机实时监控与异常定位**
  一屏查看所有 Linux 服务器的 CPU、内存、去重真实磁盘挂载、容器与服务状态。异常条目可直接点击跳转并高亮定位到对应磁盘、容器或服务；采集失败显式标为缺测，不会伪装成 `0%`。
- **浏览器 Web SSH（`@xterm/xterm`）**
  无需打开本地 SSH 工具，在任意主机详情页直接连接交互式网页终端。连接统一使用主控专用 Ed25519 SSH 密钥与 `known_hosts` 首次信任校验，会话记录可追溯。
- **Docker Compose 在线编辑、Diff 预览与自动校验回滚**
  按 Compose 项目归组展示容器，支持在线修改 `docker-compose.yml`：保存前可查看逐行 Diff，系统自动备份原文件并运行 `docker compose config` 语法校验，配置异常可一键回滚。
- **单机日常治理工具箱**
  覆盖进程与端口归属、`systemd` 服务启停与日志查看、Nginx 站点管理（重载前自动执行 `nginx -t` 校验）、UFW 防火墙规则、SSH 公钥基线，以及按主机独立配置的宝塔面板桥接。
- **多账号 Cloudflare & 阿里云 DNS 管理**
  同时绑定多个 Cloudflare 与阿里云账号，在线增删改 A/AAAA/CNAME/TXT 解析记录；自动识别 Cloudflare 小黄云 CDN 代理状态并提示源站 IP 暴露风险，支持一键切换代理、检查 SSL 证书到期时间，并从域名直接跳转到对应主机的 Nginx 站点。
- **多模型 AI 运维助手（原生内置核心）**
  - **多模型原生兼容**：同时支持 **Anthropic Claude、OpenAI、DeepSeek、Gemini、Qwen、各类 API 中转站与本地 Ollama**，既可运行独立的官方 `@anthropic-ai/claude-code` 容器（支持 `--resume` 续聊、`/compact` 压缩上下文及内置协议桥），也可直接走轻量 API 直连模式。
  - **19 个内置运维工具**：涵盖磁盘 Top 15 占用排查、悬空 Docker 镜像清理、日志查看、只读/受控 SSH 排查、Docker Compose Diff 审批、一键拉起 Web SSH 等高频动作。
  - **透明且可控**：AI 执行命令实时投屏到右下角悬浮终端（PiP）；按主机独立设置 4 档权限（`disabled` / `read_only` / `confirm_write` / `full_access`），高危修改需你确认审批后才执行，并支持接入外部 MCP 客户端。
- **10 个可开关内置插件 + 双外观主题**
  除不可停用的原生内置核心 **Claude AI** 外，提供 **10 个可开关内置插件**（`monitoring`、`docker`、`systemd`、`nginx`、`network`、`ssh`、`web-ssh`、`bt-panel`、`domains`、`looseleaf-theme`），可在「插件与设置 → 插件中心」随时热开关；停用不用的模块仅隐藏入口，**不会删除历史数据，也不会影响服务器上的任何服务**。外观默认采用 **Vercel Geist** 风格（日间 + 柔炭灰夜间 `#111113`/`#18181b`），可按需开启 **Looseleaf** 纸墨手绘主题。
- **被管机免开端口，安全边界清晰**
  被管机只需运行非 root 的只读探针 `ohp-probe`，不开放任何入站监听端口，每 15 秒主动向主控 `:19114` 上报状态；所有主动变更统一经由主控 Ed25519 SSH 通道执行，并写入操作记录。

---

## 快速上手（含 `.env` 示例）

### 方式一：Docker Compose 部署（推荐，1–2 分钟启动）

前提：主控 Linux 服务器（`amd64` / `arm64`）已安装 Docker Engine 与 Docker Compose v2。

**一键引导脚本：**

```bash
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/bootstrap.sh | bash
```

脚本会自动下载 `docker-compose.yml`、以 `0600` 权限生成随机 `.env`（已有 `.env` 不会覆盖），拉取 GHCR 预构建镜像并启动 4 个容器；首次启动时 `ohp-api` 会自动生成主控专用 Ed25519 SSH 密钥（支持 `--dir`、`--port`、`--probe-url`、`--tag` 参数）。

**或手动 3 步使用 GHCR 镜像启动：**

```bash
mkdir -p /opt/one-host-pilot && cd /opt/one-host-pilot
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/docker/docker-compose.ghcr.yml -o docker-compose.yml
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/.env.docker.example -o .env && chmod 600 .env
# 编辑 .env 填入随机密钥与访问地址后启动：
docker compose --env-file .env pull && docker compose --env-file .env up -d
```

**常用 `.env` 关键配置示例：**

```dotenv
# PostgreSQL 与数据库连接串（仅容器内网通信，不对外暴露 5432）
POSTGRES_USER=ohp
POSTGRES_DB=ohp
POSTGRES_PASSWORD=replace_with_strong_random_db_password
OHP_DATABASE_URL=postgres://ohp:replace_with_strong_random_db_password@ohp-postgres:5432/ohp?sslmode=disable

# 静态加密密钥（openssl rand -hex 32）与面板登录密钥
OHP_SECRET_KEY=replace_with_64_hex_chars_secret_key
OHP_ADMIN_KEY=ohp_replace_with_strong_admin_key

# 远端探针默认上报地址（改成你的主控公网 IP 或 HTTPS 域名）
OHP_DEFAULT_PROBE_SERVER_URL=http://203.0.113.10:19114

# 允许访问面板的浏览器来源（用公网 IP 或域名访问时务必加上！）
OHP_CORS_ORIGINS=http://localhost:5173,http://203.0.113.10:5173,https://ops.example.com
OHP_WEB_PORT=5173

# ohp-api 与 ohp-claude 内部通信密钥（openssl rand -hex 32）
OHP_CLAUDE_RUNNER_SECRET=replace_with_64_hex_chars_runner_secret
```

> 如需从仓库本地源码构建镜像：克隆仓库后复制 `.env.docker.example` 为 `.env`（`chmod 600 .env`）并修改密钥，执行 `docker compose --env-file .env up -d --build` 即可。

### 方式二：源码直接运行（本地开发 / 无容器）

前置依赖：Go `1.24+`、Bun `1.1+`（或 Node.js `20+`）、PostgreSQL `16+`。

```bash
# 1. 克隆仓库并准备主控 SSH 密钥
git clone https://github.com/ZhuAndiliba/one-host-pilot.git && cd one-host-pilot
mkdir -p ~/.ohp/ssh && chmod 700 ~/.ohp/ssh
ssh-keygen -t ed25519 -N "" -C "ohp-master" -f ~/.ohp/ssh/ohp_ed25519
touch ~/.ohp/ssh/known_hosts && chmod 600 ~/.ohp/ssh/known_hosts

# 2. 启动后端控制面（自动执行 SQL 迁移）
export OHP_DATABASE_URL="postgres://ohp:your_password@127.0.0.1:5432/ohp?sslmode=disable"
export OHP_SECRET_KEY="$(openssl rand -hex 32)"
export OHP_ADMIN_KEY="ohp_$(openssl rand -hex 16)"
export OHP_LISTEN_ADDR="127.0.0.1:18090"
export OHP_PROBE_LISTEN_ADDR="0.0.0.0:19114"
export OHP_INSTALL_SCRIPT_PATH="$(pwd)/deploy/install-probe.sh"
export OHP_MASTER_SSH_KEY_PATH="$HOME/.ohp/ssh/ohp_ed25519"
export OHP_MASTER_SSH_PUBKEY_PATH="$HOME/.ohp/ssh/ohp_ed25519.pub"
export OHP_MASTER_SSH_KNOWN_HOSTS="$HOME/.ohp/ssh/known_hosts"
cd backend && go run ./cmd/ohpd serve

# 3. 新开终端启动前端开发面板（默认 5173，自动反代 /api 到 18090）
bun install && bun run dev
```

### 部署后第一步

1. **登录面板**：浏览器打开 `http://你的主控IP:5173`（若通过公网 IP 或域名访问，先确认它已加入 `.env` 的 `OHP_CORS_ORIGINS`），输入 `OHP_ADMIN_KEY` 登录。
2. **接入第一台服务器**：在 **「插件与设置」** 顶栏（或 **「添加主机」** 向导内）点击 **「复制主控 SSH 公钥」** 追加到目标机器的 `~/.ssh/authorized_keys`；接着在 **「服务器总览」** 添加主机，测通 SSH 后即可一键远程安装探针，或复制面板生成的一行探针安装命令在目标机器执行（宿主机本身可用 `host.docker.internal` 接入）。

详细配置与 HTTPS 反代示例请查看 [快速开始指南](https://zhuandiliba.github.io/one-host-pilot/guide/quick-start.html)。

---

## 实用场景示例

### 1. 接入新 VPS 并随时用浏览器 Web SSH 维护

新增主机并跑完探针脚本后，主机卡片会在十几秒内亮起并展示 CPU、内存、真实磁盘和 Docker 状态。点进主机详情的 **Web SSH**，即可直接在浏览器里运行 `docker ps`、`df -h`、`nginx -t` 等日常命令，换电脑或用平板也能随时排查线上问题。

### 2. 让 AI 排查磁盘爆满或容器异常退出

在右侧打开 AI 助手，直接用自然语言提问即可：

> 「帮我看看 `sg-app-01` 为什么 `/data` 占用超过 85%，列出最大的目录和可清理的悬空 Docker 镜像，确认后再清理。」

> 「`billing-worker` 容器刚才退出了，帮我查一下退出原因和最近 50 行日志，没问题的话给个重启审批。」

AI 调用工具执行的只读命令会实时显示在右下角悬浮终端（PiP）；当主机策略为 `confirm_write` 时，所有清理、重启或修改 Compose 的操作都会生成审批卡片，等你确认后才会执行。

### 3. 配置 DeepSeek、API 中转站或本地 Ollama

进入 **「插件与设置 → 系统设置」** 的 AI 配置区：

- **使用 Claude 官方或 Anthropic 协议中转站**：协议选 `Anthropic`，填入 Base URL 与 API Key，点击拉取 `/v1/models` 选择模型。
- **使用 DeepSeek / OpenAI / Qwen / OpenAI 兼容中转站**：协议选 `OpenAI 兼容`，例如 DeepSeek 填入 `https://api.deepseek.com/v1` 和 Key 即可直接调用。
- **使用本地 Ollama**：协议选 `OpenAI 兼容`，Base URL 填 `http://host.docker.internal:11434/v1`（API Key 填任意占位字符如 `ollama`），即可拉取本机模型离线辅助排障。

---

## 4 容器部署结构

| 容器 | 镜像 | 宿主机端口 | 持久化卷 | 职责 |
| :--- | :--- | :--- | :--- | :--- |
| `ohp-postgres` | `postgres:18-alpine` | **无**（仅 `ohp-net:5432`） | `ohp-pgdata` | 存储主机状态、AES-256-GCM 加密凭据与操作记录 |
| `ohp-api` | `ghcr.io/zhuandiliba/one-host-pilot-api:latest` | `127.0.0.1:18090`<br>`0.0.0.0:19114` | `ohp-ssh` | Go 控制面服务；`:19114` 仅开放探针上报与安装脚本分发 |
| `ohp-web` | `ghcr.io/zhuandiliba/one-host-pilot-web:latest` | `${OHP_WEB_PORT:-5173}:80` | 无（只读根文件系统） | Nginx 静态前端与 `/api` 反代（支持 WebSocket 与 SSE） |
| `ohp-claude` | `ghcr.io/zhuandiliba/one-host-pilot-claude:latest` | **无**（仅 `ohp-net:18095`） | `ohp-claude-data` | 独立非 root `@anthropic-ai/claude-code` 运行容器，无 SSH/DB 密钥 |

---

## 开发校验命令

```bash
# 前端类型检查与构建（需要 Bun）
bun run typecheck && bun run build

# 后端单元测试（需要 Go 1.24+）
cd backend && go vet ./... && go test -race -count=1 ./...

# 本地预览 VitePress 官网与文档
cd site && bun install && bun run dev
```

---

## 文档与贡献指南

- [项目概览与架构](https://zhuandiliba.github.io/one-host-pilot/guide/introduction.html)
- [快速开始](https://zhuandiliba.github.io/one-host-pilot/guide/quick-start.html)
- [Docker 架构与反向代理](https://zhuandiliba.github.io/one-host-pilot/guide/docker-architecture.html)
- [接入宿主机与远端节点](https://zhuandiliba.github.io/one-host-pilot/guide/onboarding-hosts.html)
- [单机日常运维与插件](https://zhuandiliba.github.io/one-host-pilot/guide/host-operations.html)
- [服务拓扑与域名资产](https://zhuandiliba.github.io/one-host-pilot/guide/services-and-domains.html)
- [Claude 与多模型 AI 运维助手](https://zhuandiliba.github.io/one-host-pilot/guide/claude-ai.html)
- [安全模型、备份与排错](https://zhuandiliba.github.io/one-host-pilot/guide/security-and-troubleshooting.html)
- 参与贡献：[贡献指南 (CONTRIBUTING.md)](./CONTRIBUTING.md) · [插件开发指南 (CONTRIBUTING_PLUGIN.md)](./CONTRIBUTING_PLUGIN.md)

---

## 使用许可与声明（禁止商用）

本项目（**One-Host Pilot / OH Pilot**）采用**非商业个人使用许可**，详见 [LICENSE](./LICENSE)：

- **允许**：个人学习、技术研究及个人非商业自用（包括部署于个人服务器及在保留原始出处前提下的个人二次修改）。
- **禁止商用**：未经作者书面授权，**严禁将本项目（含源代码、预构建 Docker 镜像、文档及衍生作品）用于任何形式的商业用途**，包括但不限于：
  - 直接或间接对外出售、转售、出租或收费分发；
  - 面向第三方提供商业 SaaS / 托管运维服务或用于商业产品集成；
  - 企业、公司或商业组织内部生产环境的商业化部署；
  - 删除、隐藏或篡改项目版权归属与出处声明。
- **商业授权**：如需企业或商业用途授权，请通过 GitHub 仓库联系作者获取书面许可。
- **免责声明**：本软件按“现状（AS IS）”提供，不附带任何明示或暗示的担保；使用本软件执行服务器运维操作所产生的任何直接或间接风险与损失由使用者自行承担。
