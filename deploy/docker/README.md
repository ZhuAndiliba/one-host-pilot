# One-Host Pilot (OH Pilot) Docker Compose 部署运维手册

本文档说明如何以容器化方式运行 OH Pilot 4 容器控制面（`ohp-postgres` + `ohp-api` + `ohp-web` + `ohp-claude`），支持 **零克隆 GHCR 预构建镜像部署** 与 **本地源码构建部署** 两种模式。

## 1. 架构与安全边界

| 服务 | 镜像 | 监听端口 | 说明 |
| :--- | :--- | :--- | :--- |
| `ohp-postgres` | `postgres:18-alpine` | 仅内部 `ohp-net:5432` | 绑定挂载 `./data/postgres:/var/lib/postgresql`，**不暴露宿主机端口** |
| `ohp-api` | `one-host-pilot-api` | `127.0.0.1:18090`（管理）<br>`0.0.0.0:19114`（纯探针） | `OHP_LOCAL_HOST_ID=none`，`cap_drop: [ALL]`，`no-new-privileges`，绑定挂载 `./data/ssh:/etc/ohp/ssh`（`0700`），首次启动由 `api-entrypoint.sh` 自动生成并持久化主控 Ed25519 SSH 密钥与 `known_hosts` |
| `ohp-web` | `one-host-pilot-web` | `${OHP_WEB_PORT:-19113}:80` | 只读根文件系统 Nginx，反代 `/api/`（含 WebSocket/SSE）与 `/install/` 至内部 `ohp-api:18090` |
| `ohp-claude` | `one-host-pilot-claude` | 仅内部 `ohp-net:18095` | 独立非 root 官方 Claude Code 容器，绑定挂载 `./data/claude:/home/claude/.claude`（`uid 1000:1000`），**不暴露宿主机端口、不挂载 SSH 私钥、不注入数据库/管理密钥**，通过短生命周期 `X-OHP-Run-Token` 调用 `ohp-api` MCP |

默认单目录持久化布局（GHCR 版与本地源码版一致）：

```text
/opt/one-host-pilot/
├── docker-compose.yml
├── .env                     # 0600
└── data/
    ├── postgres/            # -> /var/lib/postgresql
    ├── ssh/                 # -> /etc/ohp/ssh (0700)
    └── claude/              # -> /home/claude/.claude (uid 1000:1000)
```

- `19114` 端口仅开放 `/api/v1/health`、`POST /api/v1/probe/report` 与 `/install/*`，所有管理接口、Claude 接口、MCP 与 Web SSH 均返回 `404`。
- `ohp-api` 容器内不挂载 `/var/run/docker.sock`、不开启特权模式；包括 Docker 宿主机在内的所有受控机统一通过只读探针（`:19114`）与主控 Ed25519 SSH 通道（宿主机地址 `host.docker.internal`）纳管。

## 2. 方式一：零克隆 GHCR 预构建镜像部署（推荐）

### 一键脚本安装

```bash
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/bootstrap.sh | bash
```

可选参数：`--dir /opt/one-host-pilot`、`--port 19113`、`--probe-url http://203.0.113.10:19114`、`--tag latest`、`--with-local-probe`、`--no-local-probe`、`--skip-legacy-check`。脚本会自动探测服务器 IPv4（未传 `--probe-url` 时自动填入 `OHP_DEFAULT_PROBE_SERVER_URL`）、创建 `./data/{postgres,ssh,claude}` 并设置正确权限（`data/ssh` `0700`、`data/claude` `1000:1000`）、下载 `deploy/docker/docker-compose.ghcr.yml`、生成强随机 `.env`（权限 `0600`，绝不覆盖已有 `.env`）、拉取多架构（`linux/amd64` + `linux/arm64`）GHCR 镜像启动，并在 Linux + systemd 环境下询问 `[Y/n]` 是否同时安装本机只读探针（macOS / WSL / 容器等非 systemd 环境或无 TTY 时自动优雅跳过，绝不报错）；`ohp-api` 首次启动会自动在 `./data/ssh` 中生成主控 SSH 密钥，结尾输出包含访问地址、探针状态与初始密钥的完整汇总卡片。

### 默认安装与运行配置速查

| 配置项 | 默认值 | 说明 / 修改方式 |
| :--- | :--- | :--- |
| **安装目录** | `/opt/one-host-pilot` | 可用 `--dir <路径>` 修改 |
| **数据目录** | `${INSTALL_DIR}/data/{postgres,ssh,claude}` | 一键脚本自动创建；`data/ssh` `0700`、`data/claude` `1000:1000` |
| **Web 面板端口** | `19113` | `--port` / `OHP_WEB_PORT` 可改（与本地开发 `bun run dev` 的 `5173` 错开） |
| **探针上报端口** | `19114` | 纯探针隔离端口，仅开放探针上报与安装脚本分发，管理接口恒返回 `404` |
| **内部服务端口** | `ohp-api` `127.0.0.1:18090`、`ohp-claude` 容器内 `18095`、`ohp-postgres` 容器内 `5432` | 均不对外暴露（`ohp-claude` 与 `ohp-postgres` 零宿主机端口） |
| **镜像标签** | `latest` | `--tag` / `OHP_IMAGE_TAG` 可改 |
| **配置文件** | `${INSTALL_DIR}/.env`（`0600`） | 已有绝不覆盖；首次自动随机生成 `POSTGRES_PASSWORD`、`OHP_SECRET_KEY`、`OHP_ADMIN_KEY` 与 `OHP_CLAUDE_RUNNER_SECRET` |
| **探针上报地址** | 自动探测公网/本机 IPv4（回退 `http://your-master-ip:19114`） | `OHP_DEFAULT_PROBE_SERVER_URL`，可用 `--probe-url` 预设，也可在 `/onboarding` 或「插件与设置」中覆盖 |
| **本机只读探针** | Linux + systemd 交互询问 `[Y/n]` | 可用 `--with-local-probe` / `--no-local-probe` 显式控制；非 systemd 环境自动跳过 |

> **首次登录初始化引导（`/onboarding`）**：启动后打开 `http://<主控IP>:19113` 输入初始 `OHP_ADMIN_KEY` 登录，全新实例会自动进入 4 步初始化引导（确认探针上报地址、可选自定义管理密钥存库覆盖 `.env`、接入首台主机、按需启用扩展）；已有主机的旧实例升级时会自动标记完成。完成后随时可在「插件与设置」修改配置或点击「重新打开初始化引导」（`/onboarding?revisit=1`）。若忘记数据库自定义管理密钥，可在 `.env` 临时加入 `OHP_FORCE_ENV_ADMIN_KEY=true` 并重启 `ohp-api` 应急回退至 `.env` 中的 `OHP_ADMIN_KEY`。

> **旧版命名卷防误覆盖保护**：若本机存在旧版 Docker 命名卷 `one-host-pilot_ohp-pgdata` 且目标目录 `data/postgres` 为空，脚本会自动中止并打印迁移步骤，避免误启动空数据库；确认需要全新安装时可传入 `--skip-legacy-check`。

### 手动 3 步部署

```bash
mkdir -p /opt/one-host-pilot && cd /opt/one-host-pilot
mkdir -p data/postgres data/ssh data/claude && chmod 700 data/ssh && chown 1000:1000 data/claude
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/docker/docker-compose.ghcr.yml -o docker-compose.yml
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/.env.docker.example -o .env
chmod 600 .env   # 编辑填入强随机 POSTGRES_PASSWORD、OHP_SECRET_KEY、OHP_ADMIN_KEY、OHP_CLAUDE_RUNNER_SECRET
docker compose --env-file .env up -d
```

升级到最新镜像：

```bash
cd /opt/one-host-pilot && docker compose --env-file .env pull && docker compose --env-file .env up -d
```

## 3. 方式二：本地源码构建部署

在仓库根目录使用根 `docker-compose.yml` 与同目录 `.env`（`chmod 600`，`./data/` 已加入 `.gitignore` 与 `.dockerignore`）：

```bash
mkdir -p data/postgres data/ssh data/claude && chmod 700 data/ssh && chown 1000:1000 data/claude
cp .env.docker.example .env && chmod 600 .env
# 编辑 .env 填入强随机密钥；./data/ssh 若为空会在首次启动时由 api-entrypoint.sh 自动初始化
docker compose --env-file .env up -d --build
```

查看状态与自检：

```bash
docker compose --env-file .env ps
curl -fsS http://127.0.0.1:18090/api/v1/health
curl -sS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:19114/api/v1/hosts  # 必须为 404
```

## 4. 将 Docker 宿主机作为标准节点接入

1. 在面板或容器内获取主控 SSH 公钥并写入目标机 `/root/.ssh/authorized_keys`：

   ```bash
   docker exec ohp-api cat /etc/ohp/ssh/ohp_ed25519.pub
   ```

2. 在面板中将宿主机的 **SSH 主机** 设为 `host.docker.internal`（端口 `22`，用户 `root`）并点击「测试 SSH 连通」。若绑定本机宝塔面板，面板地址请设为 `http://host.docker.internal:8888`。
3. 在宿主机安装或无损升级只读探针：

   ```bash
   curl -fsSL http://127.0.0.1:19114/install/probe.sh | sudo bash -s -- --server http://127.0.0.1:19114
   ```

## 5. 数据备份与恢复

全部持久化状态均集中在安装目录下（`docker-compose.yml`、`.env`、`data/{postgres,ssh,claude}`），误执行 `docker compose down -v` 也不会删除 `./data/`。为保证 PostgreSQL 事务一致性，在线备份仍建议使用 `pg_dump`（或先 `docker compose stop ohp-postgres` 再打包整个目录），并妥善保管 `.env` 中的 `OHP_SECRET_KEY`：

```bash
# 逻辑备份（输出 SQL 文件）
docker exec ohp-postgres pg_dump -U ohp -d ohp > ohp-backup-$(date +%Y%m%d-%H%M%S).sql

# 打包主控 SSH 密钥与 known_hosts
tar czf ohp-ssh-$(date +%Y%m%d-%H%M%S).tar.gz -C ./data/ssh .

# 恢复备份（先确保目标库为空或使用 DROP DATABASE ... WITH (FORCE)）
docker exec -i ohp-postgres psql -U ohp -d ohp < ohp-backup.sql
```
