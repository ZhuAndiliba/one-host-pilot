# One-Host Pilot (OH Pilot) Docker Compose 部署运维手册

本文档说明如何以容器化方式运行 OH Pilot 控制面（`ohp-postgres` + `ohp-api` + `ohp-web` + `ohp-claude`），并将 Docker 宿主机自身作为标准受控节点接入（只读探针 + 主控 SSH 运维通道）。

## 1. 架构与安全边界

| 服务 | 镜像 | 监听端口 | 说明 |
| :--- | :--- | :--- | :--- |
| `ohp-postgres` | `postgres:18-alpine` | 仅内部 `ohp-net:5432` | 挂载命名卷 `ohp-pgdata:/var/lib/postgresql`，**不暴露宿主机端口** |
| `ohp-api` | `ohp-api:local` | `127.0.0.1:18090`（管理）<br>`0.0.0.0:19114`（纯探针） | `OHP_LOCAL_HOST_ID=none`，`cap_drop: [ALL]`，`no-new-privileges`，挂载 `/etc/ohp/ssh` |
| `ohp-web` | `ohp-web:local` | `${OHP_WEB_PORT:-5173}:80` | 只读根文件系统 Nginx，反代 `/api/` 与 `/install/` 至内部 `ohp-api:18090` |
| `ohp-claude` | `ohp-claude:local` | 仅内部 `ohp-net:18095` | 独立非 root 官方 Claude Code 容器，挂载 `ohp-claude-data:/home/claude/.claude`，**不暴露宿主机端口、不挂载 SSH 私钥、不注入数据库/管理密钥**，通过短生命周期 `X-OHP-Run-Token` 调用 `ohp-api` MCP |

- `19114` 端口仅开放 `/api/v1/health`、`POST /api/v1/probe/report` 与 `/install/*`，所有管理接口均返回 `404`。
- `ohp-api` 容器内不挂载 `/var/run/docker.sock`、不开启特权模式；包括 Docker 宿主机在内的所有受控机统一通过：
  - **只读采集**：宿主机部署非 root `ohp-probe`（+ 可选 `ohp-docker-ro-proxy`）单向主动上报至 `:19114`；
  - **受控写操作**：通过主控专用 Ed25519 SSH 密钥（`/etc/ohp/ssh/ohp_ed25519`）连接目标机（宿主机地址为 `host.docker.internal`）。

## 2. 首次准备

1. 生成主控专用 SSH 密钥（若尚未存在）：

   ```bash
   sudo mkdir -p /etc/ohp/ssh && sudo chmod 700 /etc/ohp/ssh
   sudo ssh-keygen -t ed25519 -N "" -C "ohp-master@one-host-pilot" -f /etc/ohp/ssh/ohp_ed25519
   sudo touch /etc/ohp/ssh/known_hosts && sudo chmod 600 /etc/ohp/ssh/ohp_ed25519 /etc/ohp/ssh/known_hosts
   ```

2. 创建环境文件 `/etc/ohp/docker.env`（权限必须为 `0600`）：

   ```bash
   sudo cp .env.docker.example /etc/ohp/docker.env
   sudo chmod 600 /etc/ohp/docker.env
   # 编辑填入强随机 POSTGRES_PASSWORD、OHP_SECRET_KEY、OHP_ADMIN_KEY、OHP_CLAUDE_RUNNER_SECRET 与 OHP_DEFAULT_PROBE_SERVER_URL
   ```

3. 允许主控通过 SSH 管控本机（Docker 宿主机）：

   ```bash
   PUB=$(cat /etc/ohp/ssh/ohp_ed25519.pub)
   grep -qxF "$PUB" /root/.ssh/authorized_keys 2>/dev/null || printf '\n%s\n' "$PUB" >> /root/.ssh/authorized_keys
   chmod 600 /root/.ssh/authorized_keys
   ```

## 3. 构建、启动与升级

```bash
# 构建并启动全部控制面容器
docker compose --env-file /etc/ohp/docker.env up -d --build

# 查看容器状态与健康检查
docker compose --env-file /etc/ohp/docker.env ps

# 查看 ohp-api 日志
docker compose --env-file /etc/ohp/docker.env logs -f ohp-api

# 验证健康检查与 19114 路由隔离
curl -fsS http://127.0.0.1:18090/api/v1/health
curl -sS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:19114/api/v1/hosts  # 必须为 404
```

## 4. 将 Docker 宿主机作为标准节点接入

- 在面板中将宿主机的 **SSH 主机** 设为 `host.docker.internal`（端口 `22`，用户 `root`）并点击「测试 SSH 连通」。
- 若该宿主机绑定了本机宝塔面板，请将面板地址设为 `http://host.docker.internal:8888`（容器内 `127.0.0.1` 指向容器自身）。
- 在宿主机上通过纯探针端口升级/安装只读探针：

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
