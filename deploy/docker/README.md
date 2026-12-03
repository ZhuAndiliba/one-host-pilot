# One-Host Pilot (OH Pilot) Docker Compose 部署运维手册

本文档说明如何以容器化方式运行 OH Pilot 4 容器控制面（`ohp-postgres` + `ohp-api` + `ohp-web` + `ohp-claude`），支持 **零克隆 GHCR 预构建镜像部署** 与 **本地源码构建部署** 两种模式。

## 1. 架构与安全边界

| 服务 | 镜像 | 监听端口 | 说明 |
| :--- | :--- | :--- | :--- |
| `ohp-postgres` | `postgres:18-alpine` | 仅内部 `ohp-net:5432` | 挂载命名卷 `ohp-pgdata:/var/lib/postgresql`，**不暴露宿主机端口** |
| `ohp-api` | `one-host-pilot-api` | `127.0.0.1:18090`（管理）<br>`0.0.0.0:19114`（纯探针） | `OHP_LOCAL_HOST_ID=none`，`cap_drop: [ALL]`，`no-new-privileges`，首次启动由 `api-entrypoint.sh` 自动生成并持久化主控 Ed25519 SSH 密钥与 `known_hosts` |
| `ohp-web` | `one-host-pilot-web` | `${OHP_WEB_PORT:-5173}:80` | 只读根文件系统 Nginx，反代 `/api/`（含 WebSocket/SSE）与 `/install/` 至内部 `ohp-api:18090` |
| `ohp-claude` | `one-host-pilot-claude` | 仅内部 `ohp-net:18095` | 独立非 root 官方 Claude Code 容器，挂载 `ohp-claude-data:/home/claude/.claude`，**不暴露宿主机端口、不挂载 SSH 私钥、不注入数据库/管理密钥**，通过短生命周期 `X-OHP-Run-Token` 调用 `ohp-api` MCP |

- `19114` 端口仅开放 `/api/v1/health`、`POST /api/v1/probe/report` 与 `/install/*`，所有管理接口、Claude 接口、MCP 与 Web SSH 均返回 `404`。
- `ohp-api` 容器内不挂载 `/var/run/docker.sock`、不开启特权模式；包括 Docker 宿主机在内的所有受控机统一通过只读探针（`:19114`）与主控 Ed25519 SSH 通道（宿主机地址 `host.docker.internal`）纳管。

## 2. 方式一：零克隆 GHCR 预构建镜像部署（推荐）

### 一键脚本安装

```bash
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/bootstrap.sh | bash
```

可选参数：`--dir /opt/one-host-pilot`、`--port 5173`、`--probe-url http://your-master-ip:19114`、`--tag latest`。脚本自动下载 `deploy/docker/docker-compose.ghcr.yml`、生成强随机 `.env`（权限 `0600`，绝不覆盖已有 `.env`）并拉取多架构（`linux/amd64` + `linux/arm64`）GHCR 镜像启动；`ohp-api` 首次启动会自动在命名卷 `ohp-ssh` 中生成主控 SSH 密钥，无需手动执行 `ssh-keygen`。

### 手动 3 步部署

```bash
mkdir -p /opt/one-host-pilot && cd /opt/one-host-pilot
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

在仓库根目录使用根 `docker-compose.yml` 与宿主机 `/etc/ohp/docker.env`（`chmod 600`）：

```bash
sudo cp .env.docker.example /etc/ohp/docker.env
sudo chmod 600 /etc/ohp/docker.env
# 填入强随机密钥；宿主机挂载的 /etc/ohp/ssh 若为空也会在首次启动时由 api-entrypoint.sh 自动初始化
docker compose --env-file /etc/ohp/docker.env up -d --build
```

查看状态与自检：

```bash
docker compose --env-file /etc/ohp/docker.env ps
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

## 5. 数据库备份与恢复

```bash
# 逻辑备份（输出 SQL 文件）
docker exec ohp-postgres pg_dump -U ohp -d ohp > ohp-backup-$(date +%Y%m%d-%H%M%S).sql

# 恢复备份（先确保目标库为空或使用 --clean）
docker exec -i ohp-postgres psql -U ohp -d ohp < ohp-backup.sql
```
