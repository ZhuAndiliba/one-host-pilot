# 安全、备份迁移与排错

本页汇总 OH Pilot 的核心安全机制、**数据备份 / 自动轮转 / 无损迁移新主控机**的完整操作步骤、平滑升级方法，以及 8 个最常见报错的精确排查命令。

---

## 安全机制速览

- **管理登录与接口鉴权**：面板使用 `.env` 中的 `OHP_ADMIN_KEY` 登录，成功后签发 `HMAC-SHA256` 签名的 `HttpOnly` Cookie（默认 `168` 小时有效，可通过 `OHP_SESSION_TTL_HOURS` 调整）。同一 IP 在 5 分钟内登录失败达 10 次会触发 `429` 限流；修改 `OHP_ADMIN_KEY` 并重建 `ohp-api` 后，所有旧会话立即作废。CLI 与外部 MCP 支持 `X-OHP-Admin-Key` 或 `Authorization: Bearer` 鉴权。
- **凭据静态加密与探针哈希**：DNS 服务商 API Token、Claude API Key 和宝塔密钥全部由 `OHP_SECRET_KEY` 经 **AES-256-GCM 加密**存入 PostgreSQL；各主机探针令牌数据库仅保留 `SHA-256` 摘要，可单机随时轮换或吊销。
- **节点状态判定与断联禁写**：探针缺失的字段直接显示为「缺测」或 `—`（不伪装成 `0%`）；样本超过 `120s` 无实质变化标为 `stale`（样本停滞）；超过 `180s` 未收到有效上报标为 `disconnected`（保留历史告警不误报恢复，且**拒绝所有写操作与 AI 写工具并返回 `409 Conflict`**）。
- **容器最小权限与 `:19114` 端口隔离**：4 容器的权限边界、只读探针端口白名单与反向代理配置详见 [Docker 架构与反向代理](./docker-architecture.md)。

---

## 数据备份、自动轮转与无损迁移新主控机

### 备份必须包含哪 3 份数据？

要做到随时可原地恢复、甚至换一台新服务器无损接管所有被管机，必须同步备份以下 3 样：

1. **PostgreSQL 18 数据库（`ohp` 库）**：保存主机台账、域名记录、插件配置、审计日志与 AI 对话历史。
2. **主控 `.env` 文件**：最关键的是里面的 **`OHP_SECRET_KEY`**。数据库里加密存着的 DNS / Claude / 宝塔凭据都靠它解密——如果只恢复了 SQL 备份却换了新 `OHP_SECRET_KEY`，所有已保存的外部密钥都无法解开，只能重新录入。
3. **主控 SSH 密钥目录（按部署方式区分）**：
   - **GHCR 预构建版（`deploy/docker/docker-compose.ghcr.yml`，默认）**：密钥在 Docker 命名卷 **`one-host-pilot_ohp-ssh`** 中（映射到容器 `/etc/ohp/ssh`）。
   - **源码 Compose 版（仓库根目录 `docker-compose.yml`）**：密钥直接挂载在宿主机目录 **`/etc/ohp/ssh`** 中。

### 手动导出数据库与 SSH 密钥

```bash
# 1. 导出 PostgreSQL 逻辑备份（gzip 压缩）
docker exec ohp-postgres pg_dump -U ohp -d ohp | gzip > ohp-db-$(date +%Y%m%d-%H%M%S).sql.gz

# 2A. 备份主控 SSH 密钥 —— GHCR 命名卷版（默认）
docker run --rm \
  -v one-host-pilot_ohp-ssh:/src:ro \
  -v "$(pwd)":/backup \
  alpine:3.21 tar czf /backup/ohp-ssh-$(date +%Y%m%d-%H%M%S).tar.gz -C /src .

# 2B. 备份主控 SSH 密钥 —— 源码 Compose 宿主机目录版
sudo tar czf ohp-ssh-$(date +%Y%m%d-%H%M%S).tar.gz -C /etc/ohp/ssh .
```

### 定时每日自动备份脚本（保留最近 7 天）

将下面脚本保存为 `/usr/local/bin/ohp-backup.sh`（自动识别 GHCR 命名卷与源码挂载目录，并自动清理 7 天前的旧备份）：

```bash
sudo tee /usr/local/bin/ohp-backup.sh >/dev/null <<'EOF'
#!/usr/bin/env bash
set -euo pipefail

OHP_DIR="/opt/one-host-pilot"
BACKUP_DIR="/var/backups/ohp"
RETENTION_DAYS=7
TS="$(date +%Y%m%d-%H%M%S)"

mkdir -p "${BACKUP_DIR}"
chmod 700 "${BACKUP_DIR}"

# 1. 备份 PostgreSQL 数据库
docker exec ohp-postgres pg_dump -U ohp -d ohp | gzip > "${BACKUP_DIR}/ohp-db-${TS}.sql.gz"

# 2. 备份 .env（包含 OHP_SECRET_KEY）
if [[ -f "${OHP_DIR}/.env" ]]; then
  cp "${OHP_DIR}/.env" "${BACKUP_DIR}/ohp-env-${TS}.env"
  chmod 600 "${BACKUP_DIR}/ohp-env-${TS}.env"
fi

# 3. 备份主控 SSH 密钥（自动适配 GHCR 命名卷 / 源码宿主机目录）
if docker volume inspect one-host-pilot_ohp-ssh >/dev/null 2>&1; then
  docker run --rm \
    -v one-host-pilot_ohp-ssh:/src:ro \
    -v "${BACKUP_DIR}":/backup \
    alpine:3.21 tar czf "/backup/ohp-ssh-${TS}.tar.gz" -C /src .
elif [[ -d /etc/ohp/ssh ]]; then
  tar czf "${BACKUP_DIR}/ohp-ssh-${TS}.tar.gz" -C /etc/ohp/ssh .
fi

chmod 600 "${BACKUP_DIR}"/*-"${TS}".*

# 4. 删除超过 7 天的过期备份
find "${BACKUP_DIR}" -maxdepth 1 -type f -name 'ohp-*' -mtime +"${RETENTION_DAYS}" -delete
echo "[$(date '+%F %T')] OH Pilot backup completed: ${BACKUP_DIR}/ohp-*-${TS}.*"
EOF

sudo chmod +x /usr/local/bin/ohp-backup.sh
```

先手动试跑一次确认无报错，再写入 root 的 `crontab`（每天凌晨 03:30 自动备份）：

```bash
# 手动测试一次
sudo /usr/local/bin/ohp-backup.sh && sudo ls -lh /var/backups/ohp

# 加入定时任务（每天 03:30 执行）
(sudo crontab -l 2>/dev/null | grep -v '/usr/local/bin/ohp-backup.sh'; \
 echo '30 3 * * * /usr/local/bin/ohp-backup.sh >> /var/log/ohp-backup.log 2>&1') | sudo crontab -
```

建议配合 `rclone` 或对象存储把 `/var/backups/ohp` 异步同步到异地，避免主控宿主机硬件损坏时备份跟着丢失。

### 从备份恢复数据库（PostgreSQL 18）

PostgreSQL 18 支持 `DROP DATABASE ... WITH (FORCE)`，可以自动断开残留连接，避免删库时卡在 `database is being accessed by other users`：

```bash
cd /opt/one-host-pilot

# 1. 停止应用写入，保持数据库容器运行
docker compose --env-file .env stop ohp-api ohp-claude

# 2. 强制重建空库
docker exec -i ohp-postgres psql -U ohp -d postgres \
  -c "DROP DATABASE IF EXISTS ohp WITH (FORCE);" \
  -c "CREATE DATABASE ohp;"

# 3. 导入备份（如果是 .sql.gz）
gunzip -c /var/backups/ohp/ohp-db-20260601-033000.sql.gz \
  | docker exec -i ohp-postgres psql -U ohp -d ohp
# 如果备份文件是未压缩的 .sql，改为：
# docker exec -i ohp-postgres psql -U ohp -d ohp < ohp-db-backup.sql

# 4. 启动全部容器
docker compose --env-file .env up -d
```

### 无损迁移到一台全新的主控机（被管机零改造）

只要把 **原 `.env` + 数据库备份 + 主控 SSH 密钥** 一起迁到新主控机，所有被管机几乎不用动：

1. 在新主控机创建 `/opt/one-host-pilot`，放入 `docker-compose.yml`（从官方下载 GHCR 版）以及**原主控的 `.env`**（确保 `OHP_SECRET_KEY` 保持不变，权限设为 `chmod 600 .env`）。
2. 先单独启动数据库：`docker compose --env-file .env up -d ohp-postgres`，等它 `healthy` 后按上一节命令导入数据库备份。
3. **恢复主控 SSH 密钥**：
   ```bash
   # GHCR 命名卷版（默认）：先创建同名卷再解压
   docker volume create one-host-pilot_ohp-ssh
   docker run --rm \
     -v one-host-pilot_ohp-ssh:/dst \
     -v /var/backups/ohp:/backup:ro \
     alpine:3.21 sh -c "tar xzf /backup/ohp-ssh-20260601-033000.tar.gz -C /dst && chmod 600 /dst/ohp_ed25519"

   # 源码 Compose 宿主机目录版：
   # sudo mkdir -p /etc/ohp/ssh && sudo tar xzf /var/backups/ohp/ohp-ssh-20260601-033000.tar.gz -C /etc/ohp/ssh
   ```
4. 拉起全部 4 容器：`docker compose --env-file .env up -d`。
5. **为什么被管机可以零改造直接上线？**
   - **SSH 免改**：所有被管机的 `authorized_keys` 里原本就信任了你的主控 Ed25519 公钥，恢复同一份密钥后立刻恢复免密管控与 Web SSH。
   - **探针自动重连**：只要你把原探针域名（如 `probe.example.com`）的 DNS 指向新主控 IP（或复用弹性公网 IP），所有被管机 `ohp-probe` 会在几十秒内自动重连上线，数据库里的探针凭据哈希完全一致，**无需重装探针**。
   - 若探针当初直接填了旧主控的裸 IP，也只需在每台被管机替换 `/etc/ohp/probe.env` 中的 `OHP_SERVER` 并重启服务即可：
     ```bash
     sudo sed -i 's|旧主控IP|新主控IP|g' /etc/ohp/probe.env
     sudo systemctl restart ohp-probe.service
     ```

---

## 平滑升级

### 1. 升级主控 4 容器（GHCR 预构建版）

数据库结构迁移会在 `ohp-api` 启动时自动幂等执行，不需要手动跑 SQL：

```bash
cd /opt/one-host-pilot
docker compose --env-file .env pull
docker compose --env-file .env up -d
docker compose --env-file .env ps
```

### 2. 无损升级被管机探针

在被管机上带 `--upgrade-only` 重新执行安装脚本，会保留现有的 `/etc/ohp/probe.env` 凭据与上报周期，只替换二进制文件并重启服务：

```bash
curl -fsSL "http://203.0.113.10:19114/install/probe.sh" | sudo bash -s -- --upgrade-only
```

---

## 常见问题排查（FAQ）

### Q1：用公网 IP 或域名打开面板登录，报跨域错误（CORS）？

**典型报错**：浏览器控制台出现
`Access to fetch at 'http://203.0.113.10:5173/api/v1/auth/login' from origin 'http://203.0.113.10:5173' has been blocked by CORS policy`（或输入密钥点登录无响应 / 接口被拦）。

**原因与解决**：`.env` 里的 `OHP_CORS_ORIGINS` 默认只放行了 `localhost:5173` 和 `127.0.0.1:5173`。把浏览器地址栏当前的**完整协议 + 域名或 IP + 端口（末尾不要加 `/`）**加进去（多个地址用英文逗号分隔）：

```bash
cd /opt/one-host-pilot
# 例如同时允许域名和公网 IP 访问：
# OHP_CORS_ORIGINS=https://ops.example.com,http://203.0.113.10:5173
nano .env

# 重建 ohp-api 使其读取新环境变量
docker compose --env-file .env up -d --force-recreate ohp-api
```

---

### Q2：接入主控宿主机自身时，`host.docker.internal:22` 连不上？

**典型报错**：
- 填了 `127.0.0.1`：`dial tcp 127.0.0.1:22: connect: connection refused`
- 填了 `host.docker.internal` 但被宿主机防火墙拦截：`dial tcp 172.18.0.1:22: i/o timeout` 或 `connection refused`

**解决步骤**：

1. 在该主机的 **主机设置** 中确认 SSH 地址填写的是 **`host.docker.internal`**（不是 `127.0.0.1`，容器内 `127.0.0.1` 指向容器自身）。
2. 如果宿主机开启了 UFW，放行来自 OH Pilot Docker 网桥子网的 22 端口（若改过 SSH 端口请替换 `22`）：
   ```bash
   # 查看 ohp-net 实际分配的子网（例如 172.18.0.0/16）
   OHP_SUBNET=$(docker network inspect one-host-pilot_ohp-net -f '{{(index .IPAM.Config 0).Subnet}}')
   echo "OHP Docker 子网: ${OHP_SUBNET}"

   # 仅放行该 Docker 内网子网访问宿主机 SSH 端口
   sudo ufw allow in from "${OHP_SUBNET}" to any port 22 proto tcp comment 'ohp-api ssh to host'
   ```
3. 确认宿主机 `sshd` 没有被限制成只监听 `127.0.0.1`：
   ```bash
   sudo ss -tlnp | grep ':22'
   # 正常应能看到 0.0.0.0:22 或 *:22
   ```

---

### Q3：探针日志报 `401`（`invalid or revoked probe credential`）或一直显示断联？

**典型报错**（在被管机 `journalctl` 日志中）：
- 凭据不匹配：`report failed: server returned HTTP 401: {"error":"invalid or revoked probe credential"}`
- 网络不通：`report failed: Post "http://203.0.113.10:19114/api/v1/probe/report": dial tcp ...: i/o timeout`

**排查步骤**：

1. 在被管机查看探针最新日志：
   ```bash
   sudo journalctl -u ohp-probe.service -n 50 --no-pager
   ```
2. **如果日志是 `HTTP 401`**：说明这台主机的探针凭据在面板里被轮换或吊销过，或者 `/etc/ohp/probe.env` 里的 `OHP_HOST_ID` / `OHP_CRED_ID` / `OHP_TOKEN` 填错了。在面板进入该主机 **主机设置**，重新轮换生成新凭据，复制最新安装命令在被管机直接覆盖重跑即可。
3. **如果日志是超时或 `connection refused`**：在被管机直接测一下主控 `:19114` 健康接口，确认主控云安全组与宿主机防火墙已对被管机放行 `19114/tcp`：
   ```bash
   curl -fsS http://203.0.113.10:19114/api/v1/health
   ```

---

### Q4：被管机重装系统后，SSH 报错主机指纹不匹配（`knownhosts: key mismatch`）？

**典型报错**：面板提示
`SSH 主机指纹与 known_hosts 不匹配（198.51.100.20:22），可能存在中间人攻击或主机已重装，已拒绝连接`（底层报错 `ssh: handshake failed: knownhosts: key mismatch`）。

**解决方法**：先确认这台机器确实是你主动重装了系统（而非中间人劫持），然后从主控 `known_hosts` 中移除旧指纹（若目标机是非 22 端口如 `2222`，把 IP 换成 `"[198.51.100.20]:2222"`）：

```bash
# GHCR 命名卷版（默认）
docker exec ohp-api ssh-keygen -f /etc/ohp/ssh/known_hosts -R 198.51.100.20

# 源码挂载宿主机 /etc/ohp/ssh 版
sudo ssh-keygen -f /etc/ohp/ssh/known_hosts -R 198.51.100.20
```

清理后回到该主机的 **主机设置** 点击 **测试 SSH 连通**，系统会自动信任并记录新指纹。

---

### Q5：Web SSH 空闲一会儿就断，或者 AI 回复到一半断流 / 卡住最后一起弹出？

**典型现象**：
- 终端突然打印 `[连接已断开 (1006)]`；
- AI 思考或等待审批接近 100 秒时连接中断（套 Cloudflare 时报 `524 A Timeout Occurred`），或者文字不是逐字流出而是卡半天最后整段蹦出来。

**排查重点**：

1. **检查 Nginx / Caddy 反向代理配置**：
   - Web SSH 路由 `/api/v1/hosts/{id}/terminal/ws` 必须透传 `Upgrade` / `Connection` 且设置 `proxy_read_timeout 3600s;`。
   - Claude 流式路由 `/api/v1/claude/sessions/{id}/messages` 必须关闭代理缓冲（`proxy_buffering off;`、`proxy_cache off;`、`add_header X-Accel-Buffering no;`、`proxy_read_timeout 600s;`；Caddy 需配 `flush_interval -1`）。
   - 完整反代模板见 [Docker 架构与反向代理](./docker-architecture.md)。
2. **检查是否给面板域名开了 Cloudflare 小黄云**：
   - Cloudflare 免费/Pro 版代理对单次 HTTP 请求有 **100 秒超时限制**，AI 深度推理或等待你点 Diff 审批一旦超过 100 秒就会被 Cloudflare 直接掐断。
   - **建议**：把 OH Pilot 面板专属子域名（如 `ops.example.com`）在 Cloudflare 中切为 **仅 DNS（灰云）**，直连你的源站 Nginx/Caddy HTTPS 反代。

---

### Q6：`ohp-claude` 容器 OOM 退出（Exit 137）或显示「容器离线」？

**典型报错**：执行 `docker ps -a` 看到 `ohp-claude` 状态为 `Exited (137)`，或设置页提示 `ohp-claude` 容器离线。

**排查与解决**：

```bash
# 1. 确认是否是内存耗尽（OOMKilled=true 即确认 OOM）
docker inspect ohp-claude --format 'OOMKilled={{.State.OOMKilled}} ExitCode={{.State.ExitCode}}'

# 2. 查看容器退出前日志
cd /opt/one-host-pilot
docker compose --env-file .env logs -n 80 ohp-claude
```

- **如果确认是小内存机器 OOM（例如 1 GB 内存 VPS）**：
  - **推荐做法**：进入 **`插件与设置 → 系统设置 → Claude AI → 配置`**，把运行引擎切换为 **轻量直连 API（`direct-api`）**（同样支持 Anthropic 与 OpenAI 兼容模型、实时直播终端和 Diff 审批），然后停掉 `ohp-claude` 容器释放内存：
    ```bash
    docker compose --env-file .env stop ohp-claude
    ```
  - 如果想保留 `claude-code` 容器，可给宿主机补 `1–2 GB` Swap，并在长对话时及时点击聊天栏的 **压缩（`/compact`）**。
- **如果不是 OOM 而是启动报错**：核对 `.env` 中 `OHP_CLAUDE_RUNNER_SECRET` 非空且未被删改，然后重启容器：`docker compose --env-file .env up -d --force-recreate ohp-api ohp-claude`。

---

### Q7：忘记 `OHP_ADMIN_KEY` 登录密码怎么重置？

不需要重装，也不会影响已有数据。管理密钥直接从主控 `.env` 读取，按下面 3 行命令即可重置：

```bash
cd /opt/one-host-pilot

# 1. 生成新密钥并打印保存
NEW_KEY="ohp_$(openssl rand -hex 16)"
echo "新的 OHP_ADMIN_KEY: ${NEW_KEY}"

# 2. 写回 .env（也可以直接 nano .env 手动改）
sed -i "s|^OHP_ADMIN_KEY=.*|OHP_ADMIN_KEY=${NEW_KEY}|" .env

# 3. 重建 ohp-api 使新密钥生效（所有旧登录 Cookie 会同时失效）
docker compose --env-file .env up -d --force-recreate ohp-api
```

如果你在外部配置过 MCP 客户端（Cursor / Claude Desktop / Claude Code CLI），记得同步更新其中的 `X-OHP-Admin-Key`。

---

### Q8：如何干净卸载主控端与被管机探针？

#### 1. 卸载被管机探针

在每台安装了探针的被管机上执行（不会影响机器上任何业务容器或服务）：

```bash
sudo systemctl disable --now ohp-probe.service ohp-docker-ro-proxy.service 2>/dev/null || true
sudo rm -f /etc/systemd/system/ohp-probe.service /etc/systemd/system/ohp-docker-ro-proxy.service
sudo systemctl daemon-reload
sudo rm -f /usr/local/bin/ohp-probe /usr/local/bin/ohp-docker-ro-proxy
sudo rm -rf /etc/ohp /run/ohp
sudo userdel ohp-probe 2>/dev/null || true
```

如需一并撤销主控机的 SSH 登录信任，编辑 `~/.ssh/authorized_keys`，删掉末尾注释为 `ohp-master` 的那一行公钥即可。

#### 2. 卸载主控端

```bash
cd /opt/one-host-pilot

# 方案 A：仅停止并删除容器（保留数据库卷与主控 SSH 密钥卷，日后可原地重装）
docker compose --env-file .env down

# 方案 B：彻底清空容器、数据库卷、SSH 密钥卷与安装目录（操作不可逆！）
docker compose --env-file .env down -v
cd / && sudo rm -rf /opt/one-host-pilot
# 如果之前用的是源码 Compose 版，按需删除宿主机密钥目录：
# sudo rm -rf /etc/ohp/ssh
```

::: info 顺带一提：访问 `:19114/api/v1/hosts` 或 `:19114/api/v1/mcp` 返回 `404` 正常吗？
**完全正常。** `:19114` 是纯探针端口，只开放探针健康检查、上报与安装包下载 4 个端点，任何面板管理或 MCP 请求在 `:19114` 上都会直接返回 `404`。请通过面板端口（默认 `5173`）或已配好的 HTTPS 域名访问管理界面与 MCP。
:::
