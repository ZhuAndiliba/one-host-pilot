# 快速开始

OH Pilot 提供 **2 种部署方式**：

- **方式一：Docker Compose 部署（推荐）**——免克隆源码、免配运行环境，**1–2 分钟**拉起完整 4 容器控制面（`ohp-postgres` + `ohp-api` + `ohp-web` + `ohp-claude`）。
- **方式二：源码直接运行**——适合本地二次开发，或不想安装 Docker 的 Linux 环境，直接运行 Go 后端与 Bun/Vite 前端。

---

## 方式一：Docker Compose 部署（推荐）

### 环境要求

| 项目 | 最低要求 / 建议 |
| :--- | :--- |
| **主控操作系统** | Linux（`linux/amd64` 或 `linux/arm64`，推荐 Ubuntu 22.04+ / Debian 12+） |
| **容器运行时** | Docker Engine 24+ 与 Docker Compose v2（确认 `docker compose version` 可用） |
| **硬件资源** | 最低 1 vCPU / 1 GB 内存（低配可跳过 `ohp-claude` 容器改用直连 API）；运行完整 4 容器推荐 2 GB+ 内存 |
| **端口规划** | Web 面板默认 `5173`（生产环境建议前置 HTTPS 反代并锁到本地）；纯探针端口 `19114`（需对被管机可达） |

### 1.1 一键脚本部署（推荐）

官方 `deploy/bootstrap.sh` 会自动下载 GHCR 版编排文件、生成权限为 `0600` 的随机密钥 `.env` 并启动服务。它有几个省心的设计：

- **绝不覆盖已有 `.env`**：重复执行脚本升级编排时，原有数据库密码、加密密钥和管理密钥都会原样保留。
- **支持 `--dry-run` 预演**：只生成 `docker-compose.yml` 与 `.env` 并做 `docker compose config` 语法校验，不执行拉镜像和启动，方便先审阅配置。
- **支持按需传参**：通过 `--dir`、`--port`、`--probe-url`、`--tag` 一步指定目录、端口、对外探针地址和镜像版本。

```bash
# 最简执行（默认安装到 /opt/one-host-pilot，端口 5173）
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/bootstrap.sh | bash
```

实际部署时，建议顺手把 `--probe-url` 填成你的主控公网 IP（或探针域名），这样后面添加主机时会自动预填正确地址：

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
| `--probe-url <url>` | `http://your-master-ip:19114` | 面板生成探针命令时默认预填的上报地址 |
| `--tag <image-tag>` | `latest` | GHCR 预构建镜像标签 |
| `--dry-run` | 关闭 | 仅生成配置并校验，不执行 `pull` / `up` |
| `--local` | 关闭 | 从本地克隆仓库复制 Compose 文件，不访问 GitHub |

正常执行完成后，终端会输出类似下面的信息（**务必保存终端打印的 `OHP_ADMIN_KEY`**）：

```text
==> [1/4] 准备安装目录: /opt/one-host-pilot
==> [2/4] 获取 docker-compose.yml（GHCR 预构建镜像版）
==> [3/4] 生成随机安全密钥并写入 /opt/one-host-pilot/.env（权限 0600）
==> [4/4] 拉取 GHCR 镜像并启动 4 容器控制面

==================================================================
  One-Host Pilot (OH Pilot) 启动完成
==================================================================
  安装目录   : /opt/one-host-pilot
  Web 面板   : http://127.0.0.1:5173（或 http://<主控IP>:5173）
  纯探针端口 : http://<主控IP>:19114（仅接受探针上报与安装脚本下载）
  初始管理密钥 (OHP_ADMIN_KEY，请妥善保存):
    ohp_9a3f7c2e1b8d4065a1c2e3f4d5b6a708

  常用运维命令:
    cd /opt/one-host-pilot && docker compose --env-file .env ps
    cd /opt/one-host-pilot && docker compose --env-file .env logs -f ohp-api
==================================================================
```

::: info 首次启动会自动初始化主控 SSH 密钥
`ohp-api` 启动时会自动在命名卷 `ohp-ssh` 里生成主控专用 Ed25519 密钥对（`/etc/ohp/ssh/ohp_ed25519`）与 `known_hosts`，无需手动执行 `ssh-keygen`。
:::

### 1.2 手动部署与完整 `.env` 示例

如果你想自己审阅并准备配置，按下面 3 步操作即可：

```bash
# 1. 创建目录并下载 GHCR 编排文件
mkdir -p /opt/one-host-pilot && cd /opt/one-host-pilot
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/docker/docker-compose.ghcr.yml -o docker-compose.yml

# 2. 生成随机密钥（复制输出填入下面的 .env）
echo "POSTGRES_PASSWORD=$(openssl rand -hex 24)"
echo "OHP_SECRET_KEY=$(openssl rand -hex 32)"
echo "OHP_ADMIN_KEY=ohp_$(openssl rand -hex 16)"
echo "OHP_CLAUDE_RUNNER_SECRET=$(openssl rand -hex 32)"
```

新建 `/opt/one-host-pilot/.env` 并设为仅自己可读（`chmod 600 .env`），以下是完整可复制的 `.env` 模板：

```dotenv
# 1. 容器内 PostgreSQL 18 账号（仅内部 ohp-net 可达，不暴露 5432）
POSTGRES_USER=ohp
POSTGRES_DB=ohp
POSTGRES_PASSWORD=replace_with_48_hex_db_password

# 2. 后端数据库连接串
# 注意：这里的密码必须与上面的 POSTGRES_PASSWORD 完全一致！主机名固定为 ohp-postgres
OHP_DATABASE_URL=postgres://ohp:replace_with_48_hex_db_password@ohp-postgres:5432/ohp?sslmode=disable

# 3. 32 字节（64 位十六进制）静态加密密钥，用于加密 DNS / AI / 宝塔凭据
OHP_SECRET_KEY=replace_with_64_hex_secret_key

# 4. 面板登录管理密钥（留空会关闭登录鉴权，生产环境务必设置强随机值）
OHP_ADMIN_KEY=ohp_replace_with_32_hex_admin_key

# 5. 被管节点探针默认上报地址（指向主控对外 19114 端口，或探针专属 HTTPS 域名）
OHP_DEFAULT_PROBE_SERVER_URL=http://203.0.113.10:19114

# 6. 允许访问的浏览器来源（英文逗号分隔，末尾不要加斜杠）
# 关键：用公网 IP 或域名访问面板时，必须把对应访问地址加进来，否则登录和 API 会报跨域失败！
OHP_CORS_ORIGINS=http://localhost:5173,http://127.0.0.1:5173,http://203.0.113.10:5173,https://ops.example.com

# 7. Web 面板宿主机端口与镜像标签
OHP_WEB_PORT=5173
OHP_IMAGE_TAG=latest
OHP_ENV_FILE=.env

# 8. ohp-api 与 ohp-claude 容器内部共享鉴权密钥
OHP_CLAUDE_RUNNER_SECRET=replace_with_64_hex_runner_secret
```

保存后拉取镜像并启动：

```bash
chmod 600 .env
docker compose --env-file .env pull
docker compose --env-file .env up -d
```

::: warning 公网 IP 或域名访问前务必检查 `OHP_CORS_ORIGINS`
`bootstrap.sh` 首次生成的 `.env` 默认只放行 `http://localhost:5173,http://127.0.0.1:5173`。如果你通过 `http://<公网IP>:5173` 或 `https://ops.example.com` 访问面板，**务必**先把这个访问来源加到 `.env` 的 `OHP_CORS_ORIGINS`（多个用英文逗号隔开，不要带末尾 `/`），再执行一次 `docker compose --env-file .env up -d` 让配置生效，否则登录和接口请求会被浏览器的 CORS 校验拦截。
:::

::: tip 想从本地源码自行构建镜像？
克隆仓库后，在仓库根目录直接复制 `.env.docker.example` 为 `.env`、填好密钥并执行：
```bash
cp .env.docker.example .env && chmod 600 .env
# 编辑 .env 填入随机密钥与 OHP_CORS_ORIGINS 后启动：
docker compose --env-file .env up -d --build
```
:::

### 1.3 主控防火墙与云安全组放行

根据你是否使用 HTTPS 反向代理，在主控机防火墙（以 UFW 为例）及云厂商安全组按需放行：

```bash
# 1. 必开：纯探针端口 19114（供远端被管机下载安装脚本与上报指标）
sudo ufw allow 19114/tcp comment "OH Pilot probe ingest"

# 2. 临时测试直连面板时可放行 5173；配好 HTTPS 反代后建议立即删除此规则
sudo ufw allow 5173/tcp comment "OH Pilot web UI (temp)"

# 若已配置 Nginx / Caddy HTTPS 反代（443 端口），建议关闭公网 5173 并把容器绑定到 127.0.0.1:5173
# sudo ufw delete allow 5173/tcp
# sudo ufw allow 443/tcp comment "HTTPS reverse proxy"
```

- **切勿对外放行** `5432`（PostgreSQL）、`18090`（后端管理端口）与 `18095`（Claude Runner）。
- 如果使用阿里云、腾讯云、AWS 或甲骨文云等带外部安全组的机器，记得在云控制台安全组里同步放行入站 TCP `19114`（以及你的面板访问端口 `443` 或临时 `5173`）。

---

## 方式二：源码直接运行（本地开发 / 无 Docker）

### 环境要求

| 组件 | 要求 |
| :--- | :--- |
| **Go** | `1.24+`（编译运行主控 `ohpd`） |
| **Bun** | `1.1+`（或 Node.js `20+`，运行与构建前端） |
| **PostgreSQL** | `16+`（推荐 `18`，启动时自动执行内置 SQL 迁移） |
| **Claude Code CLI（可选）** | Node.js `22+` + `@anthropic-ai/claude-code`；不安装也可直接用 Go 内置 `direct-api` 直连引擎 |

### 第 1 步：克隆仓库并准备数据库与 SSH 密钥

```bash
git clone https://github.com/ZhuAndiliba/one-host-pilot.git
cd one-host-pilot

# 1. 创建 PostgreSQL 用户与数据库（请替换密码）
sudo -u postgres psql -c "CREATE USER ohp WITH PASSWORD 'replace_strong_password';"
sudo -u postgres psql -c "CREATE DATABASE ohp OWNER ohp;"

# 2. 生成主控专用 Ed25519 SSH 密钥与 known_hosts
mkdir -p ~/.ohp/ssh && chmod 700 ~/.ohp/ssh
ssh-keygen -t ed25519 -N "" -C "ohp-master" -f ~/.ohp/ssh/ohp_ed25519
touch ~/.ohp/ssh/known_hosts && chmod 600 ~/.ohp/ssh/known_hosts
```

### 第 2 步：启动后端控制面（`ohpd`）

在**仓库根目录**设置环境变量后再进入 `backend` 启动。注意下面两个关键变量：

- **`OHP_LISTEN_ADDR="127.0.0.1:18090"`**：`backend/internal/ohpd/config.go` 代码默认值是 `127.0.0.1:18080`，而前端 `vite.config.ts` 的代理目标是 `127.0.0.1:18090`，因此源码启动时务必显式设为 `127.0.0.1:18090`。
- **`OHP_INSTALL_SCRIPT_PATH="$(pwd)/deploy/install-probe.sh"`**：显式指向当前克隆目录里的安装脚本，确保无论你把仓库克隆在哪个路径，`/install/probe.sh` 和面板远程安装探针都能正常读取脚本。

```bash
# 在仓库根目录执行（让 $(pwd) 指向仓库根路径）
export OHP_DATABASE_URL="postgres://ohp:replace_strong_password@127.0.0.1:5432/ohp?sslmode=disable"
export OHP_SECRET_KEY="$(openssl rand -hex 32)"
export OHP_ADMIN_KEY="ohp_$(openssl rand -hex 16)"
export OHP_LISTEN_ADDR="127.0.0.1:18090"
export OHP_PROBE_LISTEN_ADDR="0.0.0.0:19114"
export OHP_INSTALL_SCRIPT_PATH="$(pwd)/deploy/install-probe.sh"
export OHP_MASTER_SSH_KEY_PATH="$HOME/.ohp/ssh/ohp_ed25519"
export OHP_MASTER_SSH_PUBKEY_PATH="$HOME/.ohp/ssh/ohp_ed25519.pub"
export OHP_MASTER_SSH_KNOWN_HOSTS="$HOME/.ohp/ssh/known_hosts"
export OHP_DEFAULT_PROBE_SERVER_URL="http://203.0.113.10:19114"
export OHP_CORS_ORIGINS="http://localhost:5173,http://127.0.0.1:5173"

cd backend
go run ./cmd/ohpd serve
```

> 后端启动时会自动建表并完成迁移。如需长期后台运行，可先编译二进制 `go build -o /usr/local/bin/ohpd ./cmd/ohpd`，并参考 `deploy/systemd/ohpd.service` 托管。

### 第 3 步：启动前端面板

另开一个终端，在仓库根目录执行：

```bash
bun install
bun run dev
```

Vite 默认监听 `0.0.0.0:5173`，会自动把 `/api`（含 Web SSH WebSocket 与 AI SSE 流）和 `/install` 反向代理到 `127.0.0.1:18090`。生产静态构建可执行 `bun run build`（输出至 `dist/`，配合 Nginx 托管）。

### 第 4 步（可选）：启用本地 Claude Code CLI Runner

- **只想接入 API 模型（零额外进程）**：直接跳过此步。登录面板后在 **插件与设置 → 系统设置** 里将 AI 执行引擎设为 **直连 API（`direct-api`）**，填入 Anthropic / OpenAI / DeepSeek / Qwen / 中转站或本地 Ollama 的地址和 Key 即可。
- **想使用官方 Claude Code CLI 引擎**：全局安装 `@anthropic-ai/claude-code` 后启动 Runner，并在第 2 步为 `ohpd` 补充 `OHP_CLAUDE_RUNNER_URL="http://127.0.0.1:18095"` 与相同的 `OHP_CLAUDE_RUNNER_SECRET`：

```bash
npm install -g @anthropic-ai/claude-code
export OHP_CLAUDE_RUNNER_SECRET="replace_with_64_hex_secret"
PORT=18095 node deploy/claude-runner/server.mjs
```

---

## 健康自检与预期输出

启动完成后，跑一遍下面 3 条命令确认容器、数据库和端口隔离都已就绪：

```bash
# 1. Docker 方式：确认 4 个容器均为 healthy
cd /opt/one-host-pilot && docker compose --env-file .env ps
```

预期输出：

```text
NAME           IMAGE                                                  STATUS
ohp-api        ghcr.io/zhuandiliba/one-host-pilot-api:latest          Up 42 seconds (healthy)
ohp-claude     ghcr.io/zhuandiliba/one-host-pilot-claude:latest       Up 48 seconds (healthy)
ohp-postgres   postgres:18-alpine                                     Up 52 seconds (healthy)
ohp-web        ghcr.io/zhuandiliba/one-host-pilot-web:latest          Up 38 seconds (healthy)
```

```bash
# 2. 通过 Web 面板端口检查控制面与数据库健康状态
curl -fsS http://127.0.0.1:5173/api/v1/health
```

预期返回 JSON（`status` 和 `dbStatus` 均为 `ok`）：

```json
{"status":"ok","version":"0.2.0","serverTime":"2026-04-12T08:15:30Z","dbStatus":"ok"}
```

```bash
# 3. 确认 19114 纯探针端口不暴露任何管理接口（预期输出 404）
curl -sS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:19114/api/v1/hosts
# 预期输出：404
```

---

## 首次登录后的前 3 步

确认健康检查通过后，按这 3 步就能快速用起来：

1. **登录控制面**：浏览器打开 `http://<你的主控IP>:5173`（或已配好的 HTTPS 域名），输入 `.env` 中的 `OHP_ADMIN_KEY` 登录（登录状态默认保持 7 天）。
2. **复制主控公钥并按需配置 AI**：进入左侧 **插件与设置**，顶栏点击 **`复制主控 SSH 公钥`** 即可拿到一键授权命令；随后切到 **系统设置** 页签，按需配置外观主题和 AI 运维助手的模型与 API Key。
3. **接入第一台服务器**：回到 **服务器总览** 点击右上角 **添加主机**，按照 [接入宿主机与远端节点](./onboarding-hosts.md) 接入宿主机自身或远端 VPS。

::: tip 生产环境建议尽快配好 HTTPS
如果你通过公网访问面板，建议参考 [Docker 架构与反向代理](./docker-architecture.md) 用 Nginx 或 Caddy 套一层 HTTPS，并把 `5173` 锁定到 `127.0.0.1`。
:::
