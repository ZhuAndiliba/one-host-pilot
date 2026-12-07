<p align="left">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./site/public/logo-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="./site/public/logo-light.svg" />
    <img src="./site/public/logo.svg" width="52" height="52" alt="OH Pilot Logo" />
  </picture>
</p>

# OH Pilot · One-Host Pilot

**轻量、自托管的 Linux 多机运维面板——一台主控管好你所有的 VPS 与服务器。**

在一个界面里完成多机监控、浏览器 Web SSH、Docker Compose 在线编辑与回滚、多来源站点（本机 Nginx + 1Panel OpenResty）、systemd / UFW 与宝塔 / 1Panel 面板管理、多账号 Cloudflare / 阿里云 / 腾讯云 DNS / DNSPod 解析、多 CA 自动证书签发与多目标安全下发，以及支持审批确认的多模型 AI 运维助手。

- **官方文档与官网**：[https://zhuandiliba.github.io/one-host-pilot/](https://zhuandiliba.github.io/one-host-pilot/)
- **在线互动 Demo（免部署体验）**：[https://zhuandiliba.github.io/one-host-pilot/demo/](https://zhuandiliba.github.io/one-host-pilot/demo/)
- **快速开始指南**：[https://zhuandiliba.github.io/one-host-pilot/guide/quick-start.html](https://zhuandiliba.github.io/one-host-pilot/guide/quick-start.html)
- **开源协议**：采用 [GNU AGPL-3.0](./LICENSE) 开源协议，如需闭源商业集成可联系获取商业授权（详见文末 [开源协议与商业授权](#开源协议与商业授权)）。

---

## 核心功能一览

- **多机实时监控与异常定位**
  一屏查看所有 Linux 服务器的 CPU、内存、去重真实磁盘挂载、容器与服务状态。异常条目可直接点击跳转并高亮定位到对应磁盘、容器或服务；采集失败显式标为缺测，不会伪装成 `0%`。
- **浏览器 Web SSH（`@xterm/xterm`）**
  无需打开本地 SSH 工具，在任意主机详情页直接连接交互式网页终端。连接统一使用主控专用 Ed25519 SSH 密钥与 `known_hosts` 首次信任校验，会话记录可追溯。
- **Docker Compose 在线编辑、Diff 预览与自动校验回滚**
  按 Compose 项目归组展示容器，支持在线修改 `docker-compose.yml`：保存前可查看逐行 Diff，系统自动备份原文件并运行 `docker compose config` 语法校验，配置异常可一键回滚。
- **单机日常治理工具箱**
  覆盖进程与端口归属、`systemd` 服务启停与日志查看、多来源站点管理（本机 Nginx + 1Panel OpenResty，Nginx 重载前自动执行 `nginx -t` 校验）、UFW 防火墙规则、SSH 公钥基线，以及按主机独立配置的宝塔 / 1Panel 面板桥接。
- **多账号 DNS 与自动 TLS 证书（`domains` + `certificates`）**
  同时绑定多个 Cloudflare、阿里云、腾讯云（API 3.0）与旧版 DNSPod（Token）共享 DNS 账号，在线增删改解析记录、识别 Cloudflare 小黄云与源站 IP 暴露风险；内置「自动证书」插件支持多 CA（Let's Encrypt / Staging / ZeroSSL / Google Trust Services / 自定义 HTTPS）ACME DNS-01 自动签发与续期、CNAME 验证委派，并按声明式目标安全下发至受管主机文件（原子替换+回滚）、1Panel 网站与宝塔经典/Docker 站点，与只读 TLS 观测并排对照漂移。
- **多模型 AI 运维助手（原生内置核心）**
  - **多模型原生兼容**：同时支持 **Anthropic Claude、OpenAI、DeepSeek、Gemini、Qwen、各类 API 中转站与本地 Ollama**，既可运行独立的官方 `@anthropic-ai/claude-code` 容器（支持 `--resume` 续聊、`/compact` 压缩上下文及内置协议桥），也可直接走轻量 API 直连模式。
  - **35 个内置运维与官方 API 工具（6 大能力域）**：涵盖主机与服务巡检（15，含只读脱敏 `list_certificates`）、服务与配置运维（3，含 Compose/systemd Diff 审批与自动回滚）、域名与 DNS（5，支持 Cloudflare / 阿里云 / 腾讯云 / DNSPod 解析增删改查与探活）、宝塔面板联动（3，官方 API 建站/反代/SSL 配置，支持 `copyFromSite` 服务端零泄露复用证书、私钥永不进入 LLM 上下文）、1Panel 面板联动（7，复用 1Panel v1/v2 官方 API 写锁与绑定校验，覆盖应用/网站/计划任务/防火墙/数据库备份，插件未启用时自动从 MCP `tools/list` 隐藏不占 Token）以及 SSH 命令通道（2）。
  - **可视化权限矩阵与动态 SSH 白名单**：在 **「插件与设置 → 系统设置 → Claude AI 与权限」** 可按主机设置 4 档权限（`disabled` / `read_only` / `confirm_write` / `full_access`），按能力域或单工具配置 3 态策略（`自动` / `审批` / `禁用`，禁用项自动从 MCP `tools/list` 隐藏，审批项在 `full_access` 下亦强制弹窗确认），并支持动态编辑 SSH 命令/目录白名单、自定义黑名单与实时规则测试器；AI 执行命令实时投屏到右下角悬浮终端（PiP），抽屉顶栏提供「权限速览胶囊」一键直达策略页。
- **12 个可开关内置插件 + 双外观主题**
  除不可停用的原生内置核心 **Claude AI** 外，提供 **12 个可开关内置插件**（`monitoring`、`docker`、`systemd`、`nginx`、`network`、`ssh`、`web-ssh`、`bt-panel`、`one-panel`、`domains`、`certificates`、`looseleaf-theme`），可在「插件与设置 → 插件中心」随时热开关；停用不用的模块仅隐藏入口，**不会删除历史数据，也不会影响服务器上的任何服务**。外观默认采用 **Vercel Geist** 风格（日间 + 柔炭灰夜间 `#111113`/`#18181b`），可按需开启 **Looseleaf** 纸墨手绘主题。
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

脚本会自动探测服务器 IPv4 地址、创建单目录数据布局（`./data/{postgres,ssh,claude}` 并设好权限）、下载 `docker-compose.yml`、以 `0600` 权限生成随机 `.env`（已有 `.env` 不会覆盖；检测到旧版 Docker 命名卷且 `./data/postgres` 为空时会自动停机保护并给出迁移提示），拉取 GHCR 预构建镜像启动 4 个容器，并在 Linux + systemd 环境下询问是否顺手安装本机只读探针（支持 `--dir`、`--port`、`--probe-url`、`--tag`、`--with-local-probe`、`--no-local-probe`、`--skip-legacy-check` 参数；macOS / WSL / 非 systemd 环境自动优雅跳过）；首次启动时 `ohp-api` 会自动在 `./data/ssh` 生成主控专用 Ed25519 SSH 密钥，并在结尾输出包含访问地址、探针状态与初始密钥的完整汇总卡片。

**默认安装与运行配置速查（无需翻脚本，一目了然）：**

| 配置项 | 默认值 | 说明 / 修改方式 |
| :--- | :--- | :--- |
| **安装目录** | `/opt/one-host-pilot` | 可用 `--dir <路径>` 修改 |
| **数据目录** | `${INSTALL_DIR}/data/{postgres,ssh,claude}` | 一键脚本自动创建；`data/ssh` `0700`、`data/claude` `1000:1000` |
| **Web 面板端口** | `19113` | 可用 `--port` 或 `.env` 中 `OHP_WEB_PORT` 修改（与本地 `bun run dev` 的 `5173` 错开，互不冲突） |
| **纯探针上报端口** | `19114` | 仅开放探针上报与安装脚本分发，所有管理/AI/MCP 路由恒返回 `404` |
| **内部服务端口** | `ohp-api` `127.0.0.1:18090` / `ohp-claude` 容器内 `18095` / `ohp-postgres` 容器内 `5432` | 均不对外暴露宿主机公网端口（后两者 0 宿主机端口） |
| **镜像标签** | `latest` | 可用 `--tag` 或 `.env` 中 `OHP_IMAGE_TAG` 修改 |
| **配置文件** | `${INSTALL_DIR}/.env`（`0600`） | 已有绝不覆盖；首次自动随机生成 `POSTGRES_PASSWORD`、`OHP_SECRET_KEY`、`OHP_ADMIN_KEY` 与 `OHP_CLAUDE_RUNNER_SECRET` |
| **默认探针上报地址** | 自动探测公网/本机 IPv4（回退 `http://your-master-ip:19114`） | `OHP_DEFAULT_PROBE_SERVER_URL`，可用 `--probe-url` 预设，也可在首次引导页或面板设置中覆盖 |
| **本机只读探针** | Linux + systemd 交互询问 `[Y/n]` | 可传 `--with-local-probe` / `--no-local-probe` 免交互；macOS / WSL / 非 systemd 环境自动跳过 |

**或手动 3 步使用 GHCR 镜像启动：**

```bash
mkdir -p /opt/one-host-pilot && cd /opt/one-host-pilot
mkdir -p data/postgres data/ssh data/claude && chmod 700 data/ssh && chown 1000:1000 data/claude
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
OHP_CORS_ORIGINS=http://localhost:19113,http://127.0.0.1:19113,http://203.0.113.10:19113,https://ops.example.com
OHP_WEB_PORT=19113

# ohp-api 与 ohp-claude 内部通信密钥（openssl rand -hex 32）
OHP_CLAUDE_RUNNER_SECRET=replace_with_64_hex_chars_runner_secret
```

> 如需从仓库本地源码构建镜像：克隆仓库后先准备好数据目录 `mkdir -p data/postgres data/ssh data/claude && chmod 700 data/ssh && chown 1000:1000 data/claude`，再复制 `.env.docker.example` 为 `.env`（`chmod 600 .env`）并修改密钥，执行 `docker compose --env-file .env up -d --build` 即可。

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

# 3. 新开终端启动前端开发面板（本地 Vite 开发默认 5173，与 Docker 生产端口 19113 互不冲突；自动反代 /api 到 18090）
bun install && bun run dev
```

### 部署后第一步：首次初始化引导（`/onboarding`）

1. **登录进入初始化引导**：浏览器打开 `http://你的主控IP:19113`（源码本地 `bun run dev` 开发模式为 `http://localhost:5173`；若通过公网 IP 或域名访问，先确认它已加入 `.env` 的 `OHP_CORS_ORIGINS`），输入终端打印的初始 `OHP_ADMIN_KEY` 登录。全新部署会自动进入 **4 步初始化引导**（已有主机的旧实例升级自动标记完成，在线 Demo 模式豁免）：
   - **第 1 步（必填）**：查看数据库 / 主控 SSH 公钥 / Claude 容器自检，确认**主控探针上报地址**，并可按需**自定义管理密钥**（加盐哈希存库，覆盖 `.env` 初始密钥）。
   - **第 2 步（可跳过）**：接入第一台主机（默认推荐当前宿主机 `127.0.0.1:19114` + `host.docker.internal`，也可选择远端 Linux；若 `bootstrap.sh` 已装本机探针会自动识别上线状态，也可跳过稍后再接）。
   - **第 3 步（可跳过）**：按需开关并快速配置扩展能力（多账号 DNS / 宝塔面板 / Claude AI 助手）。
   - **第 4 步**：确认就绪总览，点击完成即可进入主控制台。
2. **后续维护与重访引导**：初始化完成后，随时可在 **「插件与设置 → 系统设置」**（4 分组侧栏：`常规与外观` / `安全与凭据` / `Claude AI 与权限` / `版本与系统`）修改默认探针上报地址、轮换管理密钥、调整 AI 权限矩阵，或点击 **「重新打开初始化引导」**（`/onboarding?revisit=1`）。若忘记自定义数据库管理密钥，可在 `.env` 临时设置 `OHP_FORCE_ENV_ADMIN_KEY=true` 并重启 `ohp-api` 回退至 `.env` 密钥恢复登录。

详细配置、HTTPS 反代与常见排错请查看 [快速安装与首次登录](https://zhuandiliba.github.io/one-host-pilot/guide/quick-start.html) 与 [常见问题（FAQ）](https://zhuandiliba.github.io/one-host-pilot/guide/faq.html)。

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

进入 **「插件与设置 → 系统设置 → Claude AI 与权限」**（`/plugins?tab=settings&section=ai`），点击 **「配置模型与接口」**：

- **使用 Claude 官方或 Anthropic 协议中转站**：协议选 `Anthropic`，填入 Base URL 与 API Key，点击拉取 `/v1/models` 选择模型。
- **使用 DeepSeek / OpenAI / Qwen / OpenAI 兼容中转站**：协议选 `OpenAI 兼容`，例如 DeepSeek 填入 `https://api.deepseek.com/v1` 和 Key 即可直接调用。
- **使用本地 Ollama**：协议选 `OpenAI 兼容`，Base URL 填 `http://host.docker.internal:11434/v1`（API Key 填任意占位字符如 `ollama`），即可拉取本机模型离线辅助排障。

---

## 4 容器部署结构

全部持久化数据统一收口在安装目录下的 `./data/`，配置、密钥与数据一目了然，且避免误执行 `docker compose down -v` 误删数据：

| 容器 | 镜像 | 宿主机端口 | 持久化目录 | 职责 |
| :--- | :--- | :--- | :--- | :--- |
| `ohp-postgres` | `postgres:18-alpine` | **无**（仅 `ohp-net:5432`） | `./data/postgres` | 存储主机状态、AES-256-GCM 加密凭据与操作记录 |
| `ohp-api` | `ghcr.io/zhuandiliba/one-host-pilot-api:latest` | `127.0.0.1:18090`<br>`0.0.0.0:19114` | `./data/ssh`（`0700`） | Go 控制面服务；`:19114` 仅开放探针上报与安装脚本分发 |
| `ohp-web` | `ghcr.io/zhuandiliba/one-host-pilot-web:latest` | `${OHP_WEB_PORT:-19113}:80` | 无（只读根文件系统） | Nginx 静态前端与 `/api` 反代（支持 WebSocket 与 SSE） |
| `ohp-claude` | `ghcr.io/zhuandiliba/one-host-pilot-claude:latest` | **无**（仅 `ohp-net:18095`） | `./data/claude`（`1000:1000`） | 独立非 root `@anthropic-ai/claude-code` 运行容器，无 SSH/DB 密钥 |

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

## 后续规划（Roadmap）

欢迎在 [Issues](https://github.com/ZhuAndiliba/one-host-pilot/issues) 投票、补充场景或直接认领 PR：

- [ ] **多渠道告警通知**：支持 Telegram、飞书、钉钉、企业微信、自定义 Webhook 与 SMTP 邮件推送，覆盖主机断联、CPU/内存/磁盘阈值、容器异常退出、站点不可达以及证书/域名临期提醒，支持静默期、防抖与恢复通知。
- [ ] **SSL 证书自动申请与续签**：内置 ACME（Let's Encrypt / ZeroSSL）证书签发与自动续签，直接联动已绑定的 Cloudflare / 阿里云 / 腾讯云 DNS / DNSPod 账号完成 DNS-01 验证，支持通配符证书并一键部署、自动重载至多台主机的 Nginx / 1Panel / 宝塔站点。
- [ ] **定时备份与异地同步**：提供可视化定时任务与备份策略，支持 PostgreSQL / MySQL / 关键目录定时归档并自动同步至 S3 / Cloudflare R2 / WebDAV，附带保留份数轮转与失败告警。
- [ ] **多机批量执行与常用脚本库**：支持按主机分组或批量勾选多台服务器并行执行巡检与维护脚本，统一汇总输出、耗时与退出码，并记录完整操作日志。
- [ ] **在线文件管理与编辑**：基于主控 SSH / SFTP 提供目录浏览、常用配置文件在线编辑（带 Diff 预览与自动备份回滚）以及小文件上传下载。
- [ ] **更多运维插件**：扩展 Caddy 站点管理、PM2 进程管理、Docker 镜像更新检测等可开关内置插件。

---

## 文档与贡献指南

- **5 分钟上手**：[快速安装与首次登录](https://zhuandiliba.github.io/one-host-pilot/guide/quick-start.html) / [接入第一台服务器](https://zhuandiliba.github.io/one-host-pilot/guide/onboarding-hosts.html) / [面板日常运维](https://zhuandiliba.github.io/one-host-pilot/guide/host-operations.html)
- **按需配置功能**：[配置 AI 运维助手](https://zhuandiliba.github.io/one-host-pilot/guide/claude-ai.html) / [配置域名 DNS 与服务监测](https://zhuandiliba.github.io/one-host-pilot/guide/services-and-domains.html) / [接入宝塔 / 1Panel 面板](https://zhuandiliba.github.io/one-host-pilot/guide/panel-bridges.html)
- **生产运维与排错**：[HTTPS 反向代理与环境变量](https://zhuandiliba.github.io/one-host-pilot/guide/docker-architecture.html) / [升级、备份与迁移](https://zhuandiliba.github.io/one-host-pilot/guide/security-and-troubleshooting.html) / [常见问题（FAQ）](https://zhuandiliba.github.io/one-host-pilot/guide/faq.html)
- **架构与进阶开发**：[工作原理与安全架构](https://zhuandiliba.github.io/one-host-pilot/guide/introduction.html) / [源码运行与外部 MCP 接入](https://zhuandiliba.github.io/one-host-pilot/guide/development-and-mcp.html)
- 参与贡献：[贡献指南 (CONTRIBUTING.md)](./CONTRIBUTING.md) / [插件开发指南 (CONTRIBUTING_PLUGIN.md)](./CONTRIBUTING_PLUGIN.md)

---

## 致谢

感谢 [LINUX DO](https://linux.do/) 社区——秉持「真诚、友善、团结、专业，共建你我引以为荣之社区」的理念，让分享与互助成为日常，也是本项目诞生与开源的初衷。同时也感谢所有为本项目提交 Issue、Pull Request 与改进建议的社区贡献者。

---

## 开源协议与商业授权

本项目（**One-Host Pilot / OH Pilot**）采用 **[GNU Affero General Public License v3.0 (AGPL-3.0)](./LICENSE)** 开源协议：

- **自由使用与部署**：个人、团队及企业均可在遵守 GNU AGPL-3.0 条款的前提下免费下载、部署、运行、修改与分发本软件。
- **网络服务与衍生作品开源义务**：如果你对本软件进行了修改，并通过网络对外提供服务（如 SaaS、托管面板或面向第三方客户的二开运维平台）或对外分发衍生作品，须依据相同的 **GNU AGPL-3.0** 协议完整公开修改后的源代码，并保留原始版权声明与项目出处（`https://github.com/ZhuAndiliba/one-host-pilot`）。
- **商业授权（双授权）**：如果你需要在闭源商业产品中集成、白标定制分发，或在不公开二次开发源码的前提下对外提供商业化服务，请通过 GitHub 仓库联系版权所有者获取书面商业授权。
- **免责声明**：本软件按 GNU AGPL-3.0 条款“按现状（AS IS）”提供，不附带任何明示或暗示的担保；使用本软件执行服务器运维操作所产生的任何直接或间接风险与损失由使用者自行承担。
