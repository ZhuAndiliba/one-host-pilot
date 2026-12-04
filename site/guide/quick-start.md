# 快速开始

OH Pilot 提供 **2 种部署运行方式**：

- **方式一：Docker Compose 部署（推荐）**——免克隆源码、免配运行环境，约 30 秒拉起完整 4 容器控制面（`ohp-postgres` + `ohp-api` + `ohp-web` + `ohp-claude`）。
- **方式二：源码直接运行**——适合本地开发调试或不使用 Docker 的 Linux 环境，直接运行 Go 后端与 Vite/Bun 前端。

---

## 方式一：Docker Compose 部署（推荐）

### 环境要求

| 项目 | 最低要求 / 建议 |
| :--- | :--- |
| **主控操作系统** | Linux（`linux/amd64` 或 `linux/arm64`，推荐 Ubuntu 22.04+ / Debian 12+） |
| **容器运行时** | Docker Engine 24+ 与 Docker Compose v2（`docker compose version` 可用） |
| **硬件资源** | 最低 1 vCPU / 1 GB 内存；启用独立 Claude Code 容器推荐 2 GB+ 内存 |
| **端口规划** | Web 面板默认 `5173`（建议前置 HTTPS 反代）；纯探针端口 `19114`（需对被管机可达） |

### 1.1 一键脚本（最省心）

在主控服务器执行官方 `bootstrap.sh`，自动完成 Compose 下载、随机 `.env` 生成（`0600` 权限，已有文件绝不覆盖）与 4 容器启动：

```bash
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/bootstrap.sh | bash
```

如需自定义安装目录、面板端口、对外探针地址或镜像版本，可通过 `bash -s --` 传参：

```bash
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/bootstrap.sh | bash -s -- \
  --dir /opt/one-host-pilot \
  --port 5173 \
  --probe-url http://203.0.113.10:19114 \
  --tag latest
```

| 参数 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `--dir <path>` | `/opt/one-host-pilot` | 存放 `docker-compose.yml` 与 `.env` 的目录 |
| `--port <port>` | `5173` | Web 面板宿主机监听端口 |
| `--probe-url <url>` | `http://your-master-ip:19114` | 远端节点默认探针上报地址 |
| `--tag <image-tag>` | `latest` | GHCR 预构建镜像标签 |
| `--local` / `--dry-run` | 关闭 | 本地复制编排 / 仅生成校验不启动 |

::: info 自动初始化说明
- 首次启动时，`ohp-api` 入口脚本会自动在命名卷 `ohp-ssh` 内生成主控专属 Ed25519 SSH 密钥（`/etc/ohp/ssh/ohp_ed25519`）与 `known_hosts`，无需手动 `ssh-keygen`。
- 首次执行 `bootstrap.sh` 会在终端打印生成的 `OHP_ADMIN_KEY`，请妥善保存。
:::

### 1.2 手动 3 步部署（直接审阅 Compose 与 `.env`）

如果不使用脚本，也可手动下载 GHCR 纯镜像编排文件并启动：

```bash
# 1. 下载 GHCR 编排文件与环境变量模板
mkdir -p /opt/one-host-pilot && cd /opt/one-host-pilot
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/docker/docker-compose.ghcr.yml -o docker-compose.yml
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/.env.docker.example -o .env
chmod 600 .env

# 2. 生成强随机密钥并写入 .env（确保 OHP_DATABASE_URL 中的密码与 POSTGRES_PASSWORD 一致）
echo "POSTGRES_PASSWORD=$(openssl rand -hex 24)"
echo "OHP_SECRET_KEY=$(openssl rand -hex 32)"
echo "OHP_ADMIN_KEY=ohp_$(openssl rand -hex 16)"
echo "OHP_CLAUDE_RUNNER_SECRET=$(openssl rand -hex 32)"
nano .env

# 3. 拉取预构建镜像并启动 4 容器
docker compose --env-file .env pull && docker compose --env-file .env up -d
```

::: warning 公网 IP 或域名访问时务必配置 CORS
若通过 `https://ops.example.com` 或 `http://203.0.113.10:5173` 访问面板，请将该来源加入 `.env` 中的 `OHP_CORS_ORIGINS`（多个来源用英文逗号分隔），同时将 `OHP_DEFAULT_PROBE_SERVER_URL` 改为真实探针地址（如 `http://203.0.113.10:19114`）。
:::

::: tip 需要用本地代码自行构建 Docker 镜像？
克隆仓库后，在根目录使用源码版 `docker-compose.yml` 执行：
```bash
sudo cp .env.docker.example /etc/ohp/docker.env && sudo chmod 600 /etc/ohp/docker.env
docker compose --env-file /etc/ohp/docker.env up -d --build
```
:::

---

## 方式二：源码直接运行（本地开发 / 无容器）

### 环境要求

| 组件 | 要求 |
| :--- | :--- |
| **Go** | `1.24+`（编译运行主控 `ohpd`） |
| **Bun** | `1.1+`（或 Node.js `20+`，运行与构建前端面板） |
| **PostgreSQL** | `16+`（推荐 `18`，启动时自动执行内置 SQL 迁移） |
| **Claude Code CLI（可选）** | Node.js `22+` + `@anthropic-ai/claude-code`；不安装也可直接使用 Go 内置 `direct-api` 直连引擎 |

### 第 1 步：拉取代码并准备数据库与 SSH 密钥

```bash
git clone https://github.com/ZhuAndiliba/one-host-pilot.git
cd one-host-pilot

# 1. 创建 PostgreSQL 数据库（按需替换密码）
sudo -u postgres psql -c "CREATE USER ohp WITH PASSWORD 'replace_strong_password';"
sudo -u postgres psql -c "CREATE DATABASE ohp OWNER ohp;"

# 2. 生成主控专用 Ed25519 SSH 密钥与 known_hosts
mkdir -p ~/.ohp/ssh && chmod 700 ~/.ohp/ssh
ssh-keygen -t ed25519 -N "" -C "ohp-master" -f ~/.ohp/ssh/ohp_ed25519
touch ~/.ohp/ssh/known_hosts && chmod 600 ~/.ohp/ssh/known_hosts
```

### 第 2 步：启动后端控制面（`ohpd`）

```bash
export OHP_DATABASE_URL="postgres://ohp:replace_strong_password@127.0.0.1:5432/ohp?sslmode=disable"
export OHP_SECRET_KEY="$(openssl rand -hex 32)"
export OHP_ADMIN_KEY="ohp_$(openssl rand -hex 16)"
export OHP_LISTEN_ADDR="127.0.0.1:18090"
export OHP_PROBE_LISTEN_ADDR="0.0.0.0:19114"
export OHP_MASTER_SSH_KEY_PATH="$HOME/.ohp/ssh/ohp_ed25519"
export OHP_MASTER_SSH_PUBKEY_PATH="$HOME/.ohp/ssh/ohp_ed25519.pub"
export OHP_MASTER_SSH_KNOWN_HOSTS="$HOME/.ohp/ssh/known_hosts"
export OHP_DEFAULT_PROBE_SERVER_URL="http://203.0.113.10:19114"
export OHP_CORS_ORIGINS="http://localhost:5173,http://127.0.0.1:5173"

cd backend
go run ./cmd/ohpd serve
```

> 后端启动时会自动建表并执行全量迁移；如需后台常驻，可编译为单二进制 `go build -o /usr/local/bin/ohpd ./cmd/ohpd` 并配合 `deploy/systemd/ohpd.service` 托管。

### 第 3 步：启动前端面板

新开终端，在仓库根目录执行：

```bash
bun install
bun run dev
```

Vite 默认监听 `0.0.0.0:5173`，并已内置将 `/api`（含 Web SSH WebSocket 与 SSE）和 `/install` 自动反向代理到 `127.0.0.1:18090`。生产静态打包可执行 `bun run build`（产物位于 `dist/`，配合 Nginx 托管）。

### 第 4 步（可选）：启用本地 Claude Code CLI Runner

- **直接用直连 API（零额外进程）**：打开面板 → **插件与设置** → **Claude AI 设置**，将执行引擎切换为 **直连 API（`direct-api`）**，填入官方或中转站 Base URL 与 API Key 即可。
- **启用官方 Claude Code CLI 引擎（支持原生 `--resume` 与 `/compact`）**：全局安装 `@anthropic-ai/claude-code` 后另起终端运行 Runner，并在第 2 步为 `ohpd` 补充 `OHP_CLAUDE_RUNNER_URL` 与相同的 `OHP_CLAUDE_RUNNER_SECRET`：

```bash
npm install -g @anthropic-ai/claude-code
export OHP_CLAUDE_RUNNER_SECRET="replace_with_64_hex_secret"
PORT=18095 node deploy/claude-runner/server.mjs
```

---

## 首次登录与健康自检清单

无论使用哪种方式启动，均可执行以下检查确认控制面与端口隔离正常：

```bash
# 1. Docker 方式：确认 4 个容器均为 Up (healthy)
docker compose --env-file .env ps

# 2. 管理面健康检查（返回 {"status":"ok",...}）
curl -fsS http://127.0.0.1:18090/api/v1/health

# 3. 纯探针端口严格隔离管理路由（必须输出 404）
curl -sS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:19114/api/v1/hosts
```

确认通过后：

1. 在浏览器打开 `http://your-master-ip:5173`（或已配置的 HTTPS 域名）。
2. 输入 `OHP_ADMIN_KEY` 完成登录（会话 Cookie 默认有效 7 天）。
3. 进入左侧 **插件与设置** 查看主控健康状态与 Ed25519 公钥。
4. 前往 [接入宿主机与远端节点](./onboarding-hosts.md) 接入你的第一台服务器。
