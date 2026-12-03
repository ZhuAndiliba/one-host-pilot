# OH Pilot · One-Host Pilot

**一台主控统管多台 Linux 服务器的微内核运维面板。**

4 容器物理隔离 · 非 root 零端口只读探针 · 浏览器交互式 Web SSH · 四层业务拓扑 · 多账号 Cloudflare/阿里云 DNS · 原生独立容器 Claude Code 运维中枢。

- **官方文档与官网**：[https://zhuandiliba.github.io/one-host-pilot/](https://zhuandiliba.github.io/one-host-pilot/)
- **在线互动 Demo（免部署体验）**：[https://zhuandiliba.github.io/one-host-pilot/demo/](https://zhuandiliba.github.io/one-host-pilot/demo/)
- **快速开始指南**：[https://zhuandiliba.github.io/one-host-pilot/guide/quick-start.html](https://zhuandiliba.github.io/one-host-pilot/guide/quick-start.html)
- **许可声明**：仅限个人学习、研究与非商业自用，**未经授权禁止任何形式的商业用途**（详见文末 [使用许可与声明](#使用许可与声明禁止商用) 与 [LICENSE](./LICENSE)）。

---

## 核心特性

- **微内核 + 10 个内置可开关插件**
  主机身份、探针鉴权、高危操作二次确认闸门、操作审计流水与原生 **Claude AI** 收敛于系统核心；`monitoring`、`docker`、`systemd`、`nginx`、`network`、`ssh`、`web-ssh`、`bt-panel`、`domains`、`looseleaf-theme` 均支持在线热开关——停用仅隐藏入口并返回 `403 plugin_disabled`，**绝不删数据、绝不停宿主机服务**。
- **4 容器物理隔离 + 读写双链路分离**
  - **只读采集**：被管机运行非 root `ohp-probe`（+ 可选只读 `ohp-docker-ro-proxy`），**零监听端口**、纯出站 15s 上报至主控 `:19114`（`:19114` 仅开放探针上报与安装分发，所有管理/AI/MCP 路由恒返回 `404`）。
  - **受控写操作与 Web SSH**：所有主动操作与 `@xterm/xterm` 网页终端均经由 `ohp-api` 使用主控专用 Ed25519 SSH 密钥 + `known_hosts` TOFU 校验执行并写入只追加审计表。
- **高密度巡检与全链路单机治理**
  4 个一级导航（`服务器总览`、`服务总览`、`域名资产`、`插件与设置`）；首页异常胶囊点击直达目标挂载点/容器/服务并高亮；单机详情提供可折叠分组导航，覆盖去重真实磁盘、进程端口归属、Docker Compose 编辑回滚、systemd、Nginx、UFW、SSH 公钥、Web SSH 与按机宝塔桥接。
- **四层业务拓扑与多账号域名资产**
  按「项目 → 服务 → 部署实例 → 服务器」支持跨机、跨运行时混布，同名进程绝不盲目归并；支持同时托管多个 **Cloudflare** 与 **阿里云** DNS 账号、权威 NS 委托校验、在线解析记录编辑，以及「域名 ↔ 服务 ↔ Nginx」互跳闭环。
- **原生 Claude AI 运维中枢（独立 `ohp-claude` 容器）**
  - **双引擎**：官方 `@anthropic-ai/claude-code` 独立容器（支持原生 `--resume` 持久化与 `/compact` 上下文压缩）+ Go 轻量直连 API（`direct-api`）。
  - **强隔离**：`ohp-claude` 零宿主机端口、非 root `uid=1000`、`CapDrop: ALL`，无 SSH 私钥/无 `docker.sock`/无 DB 与管理密钥，仅凭短生命周期 `X-OHP-Run-Token` 调用 `POST /api/v1/mcp`。
  - **可控与透明**：中转站 Base URL + 实时拉取 `/v1/models`、5 档星光思考滑块（`off`/`low`/`medium`/`high`/`max`）、主机 4 档权限（`disabled`/`read_only`/`confirm_write`/`full_access`）+ 临时调试窗口 + 全局急停开关、实时悬浮终端直播（PiP）、Diff 审批流与标准外部 MCP 客户端接入。
- **三条语义铁律**
  1. **缺测 ≠ 0%**：采集缺失或无权限保持 `null`，界面显式显示「缺测」/ `—`。
  2. **重复旧样本 ≠ 新采样**：`120s` 无实质变更标记 `stale`。
  3. **断联 ≠ 故障恢复**：`180s` 失联转入 `disconnected`，冻结快照、保留历史异常并拦截全部写操作（`409`）+ 记入审计。

---

## 30 秒快速上手（免克隆源码）

前提：主控 Linux 服务器（`amd64` / `arm64`）已安装 Docker Engine 与 Docker Compose v2。

### 方式一：一键脚本部署（推荐）

```bash
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/bootstrap.sh | bash
```

支持按需传参（如指定端口、安装目录与对外探针上报地址）：

```bash
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/bootstrap.sh | bash -s -- \
  --dir /opt/one-host-pilot \
  --port 5173 \
  --probe-url http://203.0.113.10:19114
```

脚本会自动下载 `deploy/docker/docker-compose.ghcr.yml`、以 `0600` 权限生成随机 `.env`（已有 `.env` 绝不覆盖），拉取 GHCR 预构建镜像并启动 4 容器；首次启动时 `ohp-api` 会自动生成主控专用 Ed25519 SSH 密钥与 `known_hosts`。

### 方式二：纯 GHCR 镜像 3 步启动

```bash
# 1. 下载 GHCR 编排文件与环境变量模板
mkdir -p /opt/one-host-pilot && cd /opt/one-host-pilot
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/docker/docker-compose.ghcr.yml -o docker-compose.yml
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/.env.docker.example -o .env
chmod 600 .env

# 2. 编辑 .env，替换为强随机 POSTGRES_PASSWORD / OHP_SECRET_KEY / OHP_ADMIN_KEY / OHP_CLAUDE_RUNNER_SECRET
nano .env

# 3. 拉取预构建镜像并启动
docker compose --env-file .env pull && docker compose --env-file .env up -d
```

启动后访问 `http://your-master-ip:5173`，输入 `.env` 中的 `OHP_ADMIN_KEY` 即可登录。更多细节（含宿主机自身 `host.docker.internal` 接入、Nginx/Caddy HTTPS 反代与备份升级）请查阅 [官方文档](https://zhuandiliba.github.io/one-host-pilot/)。

---

## 4 容器架构一览

| 容器 | 镜像 | 宿主机端口 | 持久化卷 | 职责与安全边界 |
| :--- | :--- | :--- | :--- | :--- |
| `ohp-postgres` | `postgres:18-alpine` | **无**（仅 `ohp-net:5432`） | `ohp-pgdata` | 状态、加密凭据与只追加审计数据库 |
| `ohp-api` | `ghcr.io/zhuandiliba/one-host-pilot-api:latest` | `127.0.0.1:18090`<br>`0.0.0.0:19114` | `ohp-ssh` | Go 控制面（`OHP_LOCAL_HOST_ID=none`），`:19114` 仅开放探针上报与 `amd64`/`arm64` 安装分发 |
| `ohp-web` | `ghcr.io/zhuandiliba/one-host-pilot-web:latest` | `${OHP_WEB_PORT:-5173}:80` | 无（只读根文件系统） | Nginx 静态前端 + `/api` 反代（含 WebSocket 与 SSE 零缓冲代理） |
| `ohp-claude` | `ghcr.io/zhuandiliba/one-host-pilot-claude:latest` | **无**（仅 `ohp-net:18095`） | `ohp-claude-data` | 官方 `@anthropic-ai/claude-code` 非 root 隔离容器，无 SSH 密钥/DB 密钥 |

---

## 本地开发与源码构建

```bash
# 源码构建 4 容器（需先准备 /etc/ohp/docker.env 与 /etc/ohp/ssh）
docker compose --env-file /etc/ohp/docker.env up -d --build

# 前端开发与校验（需要 Bun）
bun install
bun run dev
bun run typecheck && bun run build

# 后端单元测试（需要 Go 1.24+）
cd backend && go vet ./... && go test -race -count=1 ./...

# 本地预览 VitePress 文档站
cd site && bun install && bun run dev
```

---

## 文档索引

- [项目概览与架构](https://zhuandiliba.github.io/one-host-pilot/guide/introduction.html)
- [快速开始](https://zhuandiliba.github.io/one-host-pilot/guide/quick-start.html)
- [Docker 架构与反向代理](https://zhuandiliba.github.io/one-host-pilot/guide/docker-architecture.html)
- [接入宿主机与远端节点](https://zhuandiliba.github.io/one-host-pilot/guide/onboarding-hosts.html)
- [单机日常运维与插件](https://zhuandiliba.github.io/one-host-pilot/guide/host-operations.html)
- [服务拓扑与域名资产](https://zhuandiliba.github.io/one-host-pilot/guide/services-and-domains.html)
- [原生 Claude AI 运维中枢](https://zhuandiliba.github.io/one-host-pilot/guide/claude-ai.html)
- [安全模型、备份与排错](https://zhuandiliba.github.io/one-host-pilot/guide/security-and-troubleshooting.html)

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
