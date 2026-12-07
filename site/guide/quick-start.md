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
| **硬件资源** | **主控端**：全量 4 容器常驻约 95 MB、AI 活跃峰值约 500–950 MB，1–15 台主机推荐 **1–2 vCPU / 2 GB 内存 / 20 GB 硬盘**（1 GB 内存开 1–2 GB Swap 也可运行；若跳过 `ohp-claude` 改用直连 API，最低可在 **1 vCPU / 512 MB** 运行）。<br>**被管端探针**：二进制约 6 MB、常驻内存约 10–25 MB，256 MB 小鸡无压力 |
| **端口规划** | Web 面板默认 `19113`（生产环境建议前置 HTTPS 反代并锁到本地，且与本地开发 `bun run dev` 的 `5173` 错开互不冲突）；纯探针端口 `19114`（需对被管机可达） |

### 1.1 一键脚本部署（推荐）

官方 `deploy/bootstrap.sh` 会自动探测服务器 IPv4、创建单目录数据布局（`./data/{postgres,ssh,claude}` 并设置正确权限）、下载 GHCR 版编排文件、生成权限为 `0600` 的随机密钥 `.env`、拉起 4 容器控制面，并可在 Linux + systemd 环境下顺手安装本机只读探针。它有几个省心的设计：

- **自动探测服务器 IPv4**：未传 `--probe-url` 时会尝试探测当前主机公网或主网卡 IPv4，自动填入 `.env` 的 `OHP_DEFAULT_PROBE_SERVER_URL`（离线或探测失败则安全回退到 `http://your-master-ip:19114`）。
- **可选一键安装本机只读探针**：在 Linux + systemd 环境下，脚本启动控制面后会交互询问 `是否同时安装本机只读探针？[Y/n]`（也可直接传 `--with-local-probe` 或 `--no-local-probe` 免交互；在 macOS / WSL / 容器等非 systemd 环境或无 TTY 管道模式下会自动优雅跳过，绝不卡死或报错）。
- **单目录持久化布局**：数据库、主控 SSH 密钥与 Claude 会话状态全部收口在安装目录的 `data/` 下，备份与迁移只需盯住一个文件夹，误执行 `docker compose down -v` 也不会误删数据。
- **绝不覆盖已有 `.env`**：重复执行脚本升级编排时，原有数据库密码、加密密钥和管理密钥都会原样保留。
- **旧版命名卷防误覆盖保护**：若检测到本机存在旧版 Docker 命名卷 `one-host-pilot_ohp-pgdata` 且 `data/postgres` 为空，脚本会自动停机保护并给出迁移指令，防止误启动空数据库（有意全新安装可加 `--skip-legacy-check`）。
- **支持 `--dry-run` 预演**：只生成目录、`docker-compose.yml` 与 `.env` 并做 `docker compose config` 语法校验，不执行拉镜像和启动，方便先审阅配置。
- **支持按需传参**：通过 `--dir`、`--port`、`--probe-url`、`--tag`、`--with-local-probe` / `--no-local-probe` 一步指定目录、端口、对外探针地址、镜像版本与本机探针策略。

```bash
# 最简执行（默认安装到 /opt/one-host-pilot，Web 面板端口 19113，探针端口 19114）
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/bootstrap.sh | bash
```

实际部署时，建议顺手把 `--probe-url` 填成你的主控公网 IP（或探针域名），这样后面添加主机时会自动预填正确地址：

```bash
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/bootstrap.sh | bash -s -- \
  --dir /opt/one-host-pilot \
  --port 19113 \
  --probe-url http://203.0.113.10:19114 \
  --tag latest
```

#### 默认安装与运行配置速查

| 配置项 | 默认值 | 说明 / 修改方式 |
| :--- | :--- | :--- |
| **默认安装目录** | `/opt/one-host-pilot` | 可用 `--dir <路径>` 修改 |
| **默认数据目录** | `${INSTALL_DIR}/data/{postgres,ssh,claude}` | 一键脚本自动创建；`data/ssh` `0700`、`data/claude` `1000:1000` |
| **默认 Web 面板端口** | `19113` | `--port` / `OHP_WEB_PORT` 可改；与本地开发 `bun run dev` 的 `5173` 错开互不冲突 |
| **默认探针上报端口** | `19114` | 纯探针隔离端口，仅开放探针上报与安装脚本分发，不暴露任何管理接口 |
| **内部服务端口（不对外暴露）** | `ohp-api` `127.0.0.1:18090`、`ohp-claude` 容器内 `18095`、`ohp-postgres` 容器内 `5432` | 后两者 0 宿主机端口，仅在 `ohp-net` 内网通信 |
| **默认镜像标签** | `latest` | `--tag` / `OHP_IMAGE_TAG` 可改 |
| **默认配置文件** | `${INSTALL_DIR}/.env`（`0600`） | 已有绝不覆盖；首次自动随机生成 `POSTGRES_PASSWORD`、`OHP_SECRET_KEY`、`OHP_ADMIN_KEY` 与 `OHP_CLAUDE_RUNNER_SECRET` |
| **默认探针上报地址** | 自动探测公网/本机 IPv4（回退 `http://your-master-ip:19114`） | `OHP_DEFAULT_PROBE_SERVER_URL`，可用 `--probe-url` 预设，亦可在首次引导页或「插件与设置」中覆盖 |
| **本机只读探针** | Linux + systemd 交互询问 `[Y/n]` | 可传 `--with-local-probe` / `--no-local-probe` 免交互；macOS / WSL / 非 systemd 或无 TTY 时自动跳过 |

#### `bootstrap.sh` 可选参数

| 参数 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `--dir <path>` | `/opt/one-host-pilot` | 存放 `docker-compose.yml`、`.env` 与 `data/` 的安装目录 |
| `--port <port>` | `19113` | Web 面板宿主机监听端口 |
| `--probe-url <url>` | 自动探测 IPv4（回退 `http://your-master-ip:19114`） | 面板生成探针命令时默认预填的上报地址 |
| `--tag <image-tag>` | `latest` | GHCR 预构建镜像标签 |
| `--with-local-probe` | 交互询问 | Linux + systemd 环境下直接安装本机只读探针，不再提示 `[Y/n]` |
| `--no-local-probe` | 交互询问 | 跳过本机只读探针安装，不再提示 `[Y/n]` |
| `--dry-run` | 关闭 | 仅生成目录、配置并校验，不执行 `pull` / `up` |
| `--local` | 关闭 | 从本地克隆仓库复制 Compose 文件，不访问 GitHub |
| `--skip-legacy-check` | 关闭 | 跳过旧版 Docker 命名卷检测（仅在有意执行全新安装时使用） |

正常执行完成后，终端会输出完整的状态汇总卡片（**务必保存终端打印的初始 `OHP_ADMIN_KEY`**）：

```text
==> [1/5] 准备安装目录与数据目录: /opt/one-host-pilot
==> [2/5] 获取 docker-compose.yml（GHCR 预构建镜像版）
==> [3/5] 生成随机安全密钥并写入 /opt/one-host-pilot/.env（权限 0600）
==> [4/5] 拉取 GHCR 镜像并启动 4 容器控制面
==> [5/5] 等待控制面就绪并按需安装本机只读探针

==================================================================
  One-Host Pilot (OH Pilot) 启动完成
==================================================================
  安装目录   : /opt/one-host-pilot
  数据目录   : /opt/one-host-pilot/data/{postgres,ssh,claude}
  服务器 IP  : 203.0.113.10
  Web 面板   : http://203.0.113.10:19113（本机 http://127.0.0.1:19113）
  探针端口   : http://203.0.113.10:19114（仅接受探针上报与安装脚本分发）
  本机探针   : 已安装并运行（或按选择跳过，可在首次引导页一键安装）
  初始管理密钥 (OHP_ADMIN_KEY，请妥善保存):
    ohp_9a3f7c2e1b8d4065a1c2e3f4d5b6a708
    （首次登录后可在初始化引导页自定义修改）

  下一步:
    浏览器打开上述 Web 面板输入密钥，系统将自动进入首次初始化引导

  常用运维命令:
    cd /opt/one-host-pilot && docker compose --env-file .env ps
    cd /opt/one-host-pilot && docker compose --env-file .env logs -f ohp-api
==================================================================
```

初始化完成后的安装目录结构如下：

```text
/opt/one-host-pilot/
├── docker-compose.yml
├── .env                     # 0600
└── data/
    ├── postgres/            # -> /var/lib/postgresql
    ├── ssh/                 # -> /etc/ohp/ssh (0700)
    └── claude/              # -> /home/claude/.claude (uid 1000:1000)
```

::: info 首次启动会自动初始化主控 SSH 密钥
`ohp-api` 启动时会自动在 `./data/ssh`（映射容器内 `/etc/ohp/ssh`）里生成主控专用 Ed25519 密钥对（`ohp_ed25519` / `ohp_ed25519.pub`）与 `known_hosts`，无需手动执行 `ssh-keygen`。
:::

### 1.2 手动部署与完整 `.env` 示例

如果你想自己审阅并准备配置，按下面 3 步操作即可：

```bash
# 1. 创建安装与数据目录（设置 SSH 0700 及 ohp-claude uid=1000 属主）并下载 GHCR 编排文件
mkdir -p /opt/one-host-pilot && cd /opt/one-host-pilot
mkdir -p data/postgres data/ssh data/claude && chmod 700 data/ssh && chown 1000:1000 data/claude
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
OHP_CORS_ORIGINS=http://localhost:19113,http://127.0.0.1:19113,http://203.0.113.10:19113,https://ops.example.com

# 7. Web 面板宿主机端口与镜像标签
OHP_WEB_PORT=19113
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
`bootstrap.sh` 首次生成的 `.env` 默认只放行 `http://localhost:19113,http://127.0.0.1:19113`（若用 `--port` 改过端口则对应改为该端口）。如果你通过 `http://<公网IP>:19113` 或 `https://ops.example.com` 访问面板，**务必**先把这个访问来源加到 `.env` 的 `OHP_CORS_ORIGINS`（多个用英文逗号隔开，不要带末尾 `/`），再执行一次 `docker compose --env-file .env up -d` 让配置生效，否则登录和接口请求会被浏览器的 CORS 校验拦截。
:::

::: tip 想从本地源码自行构建镜像？
克隆仓库后，在仓库根目录准备好数据目录（`./data/` 已加入 `.gitignore` 与 `.dockerignore`，不会被提交或打进镜像）并复制 `.env.docker.example` 为 `.env`、填好密钥后启动：
```bash
mkdir -p data/postgres data/ssh data/claude && chmod 700 data/ssh && chown 1000:1000 data/claude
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

# 2. 临时测试直连面板时可放行 19113；配好 HTTPS 反代后建议立即删除此规则
sudo ufw allow 19113/tcp comment "OH Pilot web UI (temp)"

# 若已配置 Nginx / Caddy HTTPS 反代（443 端口），建议关闭公网 19113 并把容器绑定到 127.0.0.1:19113
# sudo ufw delete allow 19113/tcp
# sudo ufw allow 443/tcp comment "HTTPS reverse proxy"
```

- **切勿对外放行** `5432`（PostgreSQL）、`18090`（后端管理端口）与 `18095`（Claude Runner）。
- 如果使用阿里云、腾讯云、AWS 或甲骨文云等带外部安全组的机器，记得在云控制台安全组里同步放行入站 TCP `19114`（以及你的面板访问端口 `443` 或临时 `19113`）。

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

Vite 本地开发服务器默认监听 `0.0.0.0:5173`（与 Docker 生产部署默认端口 `19113` 错开，同一台机器上开发与线上容器互不冲突），会自动把 `/api`（含 Web SSH WebSocket 与 AI SSE 流）和 `/install` 反向代理到 `127.0.0.1:18090`。生产静态构建可执行 `bun run build`（输出至 `dist/`，配合 Nginx 托管）。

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
# 2. 通过 Web 面板端口检查控制面与数据库健康状态（源码开发模式改为 :5173）
curl -fsS http://127.0.0.1:19113/api/v1/health
```

预期返回 JSON（`status` 和 `dbStatus` 均为 `ok`）：

```json
{"status":"ok","version":"0.4.0","serverTime":"2026-04-12T08:15:30Z","dbStatus":"ok"}
```

```bash
# 3. 确认 19114 纯探针端口不暴露任何管理接口（预期输出 404）
curl -sS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:19114/api/v1/hosts
# 预期输出：404
```

---

## 首次登录：4 步初始化引导（`/onboarding`）

确认健康检查通过后，在浏览器打开 `http://<你的主控IP>:19113`（或已配好的 HTTPS 域名；本地 `bun run dev` 开发模式为 `http://localhost:5173`），输入 `.env` 中的初始 `OHP_ADMIN_KEY` 登录（登录会话默认保持 7 天）。

全新部署首次登录后，系统会自动跳转进入全屏 **4 步初始化引导（`/onboarding`）**；引导完成状态持久化在 PostgreSQL 的 `system_onboarding` 表中：
- **旧实例平滑升级免打扰**：若数据库升级前已存在 `≥ 1` 台纳管主机，迁移会自动标记引导已完成，绝不会拦住现有生产实例。
- **在线 Demo 豁免**：静态互动 Demo 模式自动跳过引导直接进入控制台。

### 引导 4 步一览

1. **第 1 步 · 基础与安全配置（必填）**
   - 顶部实时展示 **数据库**、**主控 SSH 公钥**、**Claude 容器** 3 项环境自检状态。
   - **确认主控探针上报地址**：若尚未配置或仍为占位符 `your-master-ip`，页面会按当前访问主机名智能预填 `http://<当前主机>:19114`，也支持直接修改为你自己的 HTTPS 探针域名；保存后写入数据库并自动覆盖 `.env` 默认值。
   - **可选自定义管理密钥**：展开「自定义新的管理密钥」即可设置更顺手的强密钥（≥ 8 位），控制面以加盐 `PBKDF2-HMAC-SHA256` 哈希存入数据库并覆盖 `.env` 初始密钥，同时自动为当前浏览器续签 Cookie（免重新登录）。不展开则继续沿用 `.env` 初始密钥。
2. **第 2 步 · 接入第一台主机（可稍后再接）**
   - **自动识别已上线主机**：如果你在 `bootstrap.sh` 中已选择安装本机只读探针（或已有主机上线），本步会自动亮出绿色在线卡片，无需重复配置。
   - **一键接入当前宿主机或远端节点**：默认推荐接入 **当前宿主机**（探针上报自动使用 `http://127.0.0.1:19114`，SSH 主机预填 `host.docker.internal`），也可切换 **远端 Linux 服务器**（使用第 1 步确认的上报地址）。点击生成一键安装命令后，页面会每 3 秒自动轮询探针首次心跳，心跳到达立即变为「探针已上线」；还可展开顺手完成 SSH 公钥免密与连通测试。
   - 暂不接入机器时，可直接点击 **稍后再接，先跳过** 进入下一步。
3. **第 3 步 · 按需启用扩展能力（可一键跳过）**
   - 提供 **域名与 DNS 巡检（`domains`）**、**宝塔面板联动（`bt-panel`）**、**Claude AI 运维助手** 3 项可选扩展的轻量开关与折叠快配表单（可直接添加 Cloudflare / 阿里云 / 腾讯云 / DNSPod 账号或配置模型 API Key 并测通），也可点击 **全部跳过** 日后再配。
4. **第 4 步 · 就绪总览 & 进入控制台**
   - 集中核对主控探针地址、管理密钥来源、已上线主机数与已启用扩展，点击 **完成初始化并进入控制台** 即可正式开始日常运维。

### 后续如何修改基础配置或重走引导？

初始化完成后，随时进入左侧 **插件与设置 → 系统设置**（采用 4 分组侧栏：`常规与外观` / `安全与凭据` / `Claude AI 与权限` / `版本与系统`）：
- 在 **常规与外观**（`/plugins?tab=settings&section=general`）在线修改 **默认探针上报地址**、切换界面主题，或点击 **重新打开初始化引导**（访问 `/onboarding?revisit=1` 以安全预览模式随时回访 4 步向导，右上角随时可点 **返回面板** 退出，不会丢失任何既有主机与配置）；
- 在 **安全与凭据**（`/plugins?tab=settings&section=security`）复制主控 SSH 公钥、查看当前 **管理密钥来源**（数据库自定义 / `.env` 初始密钥）并校验旧密钥后在线轮换；
- 在 **Claude AI 与权限**（`/plugins?tab=settings&section=ai`）配置模型接口并精细化管控 34 项 AI 工具权限矩阵（6 大能力域）与 SSH 命令/目录白名单。

::: tip 生产环境建议尽快配好 HTTPS
如果你通过公网访问面板，建议用自己习惯的反代工具套一层 HTTPS，并把 `19113` 锁定到 `127.0.0.1`；接入要点见 [Docker 架构与反向代理](./docker-architecture.md)。如果忘记了在面板里自定义过的管理密钥，请查阅 [Q7：忘记管理密钥或数据库自定义密钥如何应急恢复](./security-and-troubleshooting.md#q7-忘记-ohp-admin-key-登录密码怎么重置)。
:::
