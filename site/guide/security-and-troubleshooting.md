# 安全、备份迁移与排错

本页汇总 OH Pilot 的核心安全机制、**数据备份 / 自动轮转 / 无损迁移新主控机**的完整操作步骤、平滑升级方法，以及 8 个最常见报错的精确排查命令。

---

## 安全机制速览

- **管理登录与接口鉴权**：面板默认使用 `.env` 中的 `OHP_ADMIN_KEY` 登录，也支持在首次初始化引导（`/onboarding`）或 **插件与设置** 中自定义管理密钥（以加盐 `PBKDF2-HMAC-SHA256` 哈希存于 PostgreSQL `system_onboarding` 表并覆盖 `.env`）。登录成功后签发 `HMAC-SHA256` 签名的 `HttpOnly` Cookie（默认 `168` 小时有效，可通过 `OHP_SESSION_TTL_HOURS` 调整）。同一 IP 在 5 分钟内登录失败达 10 次会触发 `429` 限流；轮换管理密钥后所有其他浏览器上的旧会话立即作废。若忘记自定义数据库密钥，可在 `.env` 临时设置 `OHP_FORCE_ENV_ADMIN_KEY=true` 回退至 `.env` 密钥恢复登录。CLI 与外部 MCP 支持 `X-OHP-Admin-Key` 或 `Authorization: Bearer` 鉴权。
- **凭据静态加密与探针哈希**：DNS 服务商 API Token、Claude API Key 和宝塔密钥全部由 `OHP_SECRET_KEY` 经 **AES-256-GCM 加密**存入 PostgreSQL；各主机探针令牌数据库仅保留 `SHA-256` 摘要，可单机随时轮换或吊销。
- **节点状态判定与断联禁写**：探针缺失的字段直接显示为「缺测」或 `—`（不伪装成 `0%`）；样本超过 `120s` 无实质变化标为 `stale`（样本停滞）；超过 `180s` 未收到有效上报标为 `disconnected`（保留历史告警不误报恢复，且**拒绝所有写操作与 AI 写工具并返回 `409 Conflict`**）。
- **AI 能力权限矩阵、动态白名单与密钥零泄露**：在 **插件与设置 → 系统设置 → Claude AI 与权限**（`/plugins?tab=settings&section=ai`）中，34 项内置/MCP 工具（6 大能力域）支持按能力域与单工具 3 态控制（`自动` / `审批` / `禁用`——`禁用` 自动移出 MCP `tools/list`，`审批` 在 `full_access` 主机上亦强制弹窗确认）；SSH 排查支持可编辑的命令/目录白名单、实时规则测试器与自定义黑名单（`custom_deny`），且所有主机（含 `full_access` 与 `ssh_debug_exec`）均无条件受 **L0 安全红线** 与 `custom_deny` 强约束。DNS、宝塔与 1Panel v1/v2 官方 API 工具均由 `ohp-api` 服务端持钥调用（复用单机并发写锁与绑定校验），其中 `bt_set_site_ssl` 支持 `copyFromSite` 零泄露复用同机证书（PEM 私钥永不进入 LLM 上下文且审批卡自动脱敏），且 `one-panel` 插件未启用时 7 项 `onepanel_*` 工具自动从 MCP `tools/list` 隐藏。
- **容器最小权限与 `:19114` 端口隔离**：4 容器的权限边界、只读探针端口白名单与反向代理配置详见 [Docker 架构与反向代理](./docker-architecture.md)。

---

## 数据备份、自动轮转与无损迁移新主控机

### 备份必须包含哪 3 份数据？

默认部署把所有配置与状态都收口在同一个文件夹内（`/opt/one-host-pilot/{docker-compose.yml, .env, data/{postgres,ssh,claude}}`），**误执行 `docker compose down -v` 也不会误删 `./data/`**。

要做到随时可原地恢复、甚至换一台新服务器无损接管所有被管机，必须同步备份以下 3 样：

1. **PostgreSQL 18 数据库（`ohp` 库）**：保存主机台账、域名记录、插件配置、审计日志与 AI 对话历史。为保证事务一致性，在线运行期间请使用 `pg_dump` 导出（若想直接打包整个目录做冷备，请先 `docker compose stop ohp-postgres`）。
2. **主控 `.env` 文件**：最关键的是里面的 **`OHP_SECRET_KEY`**。数据库里加密存着的 DNS / Claude / 宝塔凭据都靠它解密——如果只恢复了 SQL 备份却换了新 `OHP_SECRET_KEY`，所有已保存的外部密钥都无法解开，只能重新录入。
3. **主控 SSH 密钥目录（`./data/ssh`）**：无论是 GHCR 预构建版还是本地源码 Compose 版，主控 Ed25519 密钥与 `known_hosts` 均默认持久化在安装目录下的 **`./data/ssh`**（映射到容器内 `/etc/ohp/ssh`）。

### 手动导出数据库与 SSH 密钥

```bash
cd /opt/one-host-pilot

# 1. 导出 PostgreSQL 逻辑备份（gzip 压缩，在线热备推荐）
docker exec ohp-postgres pg_dump -U ohp -d ohp | gzip > ohp-db-$(date +%Y%m%d-%H%M%S).sql.gz

# 2. 备份主控 SSH 密钥（./data/ssh）
sudo tar czf ohp-ssh-$(date +%Y%m%d-%H%M%S).tar.gz -C /opt/one-host-pilot/data/ssh .

# 3. 同步异地保存 .env（含 OHP_SECRET_KEY，注意保持 0600 权限）
```

::: tip 冷备份整个安装目录
如果允许停机几十秒，也可以先优雅停止容器再一键打包整个文件夹（包含 `docker-compose.yml`、`.env` 与全部 `data/{postgres,ssh,claude}`）：
```bash
cd /opt/one-host-pilot && docker compose --env-file .env stop
sudo tar czf /var/backups/ohp-full-$(date +%Y%m%d-%H%M%S).tar.gz -C /opt one-host-pilot
docker compose --env-file .env start
```
:::

### 定时每日自动备份脚本（保留最近 7 天）

将下面脚本保存为 `/usr/local/bin/ohp-backup.sh`（默认打包 `${OHP_DIR}/data/ssh`，并兼容尚未迁移的旧版命名卷，自动清理 7 天前的旧备份）：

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

# 3. 备份主控 SSH 密钥（默认 ./data/ssh，兼容旧版命名卷）
if [[ -d "${OHP_DIR}/data/ssh" ]]; then
  tar czf "${BACKUP_DIR}/ohp-ssh-${TS}.tar.gz" -C "${OHP_DIR}/data/ssh" .
elif docker volume inspect one-host-pilot_ohp-ssh >/dev/null 2>&1; then
  docker run --rm \
    -v one-host-pilot_ohp-ssh:/src:ro \
    -v "${BACKUP_DIR}":/backup \
    alpine:3.21 tar czf "/backup/ohp-ssh-${TS}.tar.gz" -C /src .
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

1. 在新主控机创建 `/opt/one-host-pilot` 与单目录数据布局，放入 `docker-compose.yml`（从官方下载 GHCR 版）以及**原主控的 `.env`**（确保 `OHP_SECRET_KEY` 保持不变，权限设为 `chmod 600 .env`）：
   ```bash
   mkdir -p /opt/one-host-pilot && cd /opt/one-host-pilot
   mkdir -p data/postgres data/ssh data/claude && chmod 700 data/ssh && chown 1000:1000 data/claude
   ```
2. 先单独启动数据库：`docker compose --env-file .env up -d ohp-postgres`，等它 `healthy` 后按上一节命令导入数据库备份。
3. **恢复主控 SSH 密钥到 `./data/ssh`**：
   ```bash
   sudo tar xzf /var/backups/ohp/ohp-ssh-20260601-033000.tar.gz -C /opt/one-host-pilot/data/ssh
   sudo chmod 700 /opt/one-host-pilot/data/ssh
   sudo chmod 600 /opt/one-host-pilot/data/ssh/ohp_ed25519 /opt/one-host-pilot/data/ssh/known_hosts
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

数据库结构迁移会在 `ohp-api` 启动时自动幂等执行，不需要手动跑 SQL。最简便的方式是在面板 **插件与设置 → 系统设置 → 版本与系统** 点击 **一键更新**（内置旧镜像回滚保护，健康检查通过后自动清理被替换的旧版镜像与 24 小时前的悬空层）；也可以手动执行：

```bash
cd /opt/one-host-pilot
docker compose --env-file .env pull
docker compose --env-file .env up -d
docker compose --env-file .env ps
# 可选：手动回收悬空旧镜像层
docker image prune -f
```

### 2. 历史采样保留与磁盘清理

探针默认每 15 秒上报一次，单台主机约产生 `2.6 MB/天`（~`78 MB/月`）采样记录。为防止长期运行撑爆磁盘，`ohp-api` 默认每小时小批次自动清理超过 **30 天** 的历史采样（始终保留每台主机的最新快照，断联主机不受影响）。

你可以随时前往 **插件与设置 → 系统设置 → 版本与系统 → 数据保留与存储**：
- 实时查看 PostgreSQL 数据库总大小、历史采样表占用与行数；
- 在线调整保留天数（`7 / 14 / 30 / 90 / 180 / 365 天` 或 `不自动清理`），保存后持久化到数据库并覆盖 `.env` 中的 `OHP_METRIC_RETENTION_DAYS`；
- 点击 **立即清理过期采样**（需二次确认）马上回收过期数据。

::: info 旧版 Docker 命名卷用户重新运行 `bootstrap.sh` 说明
早期安装若使用的是 Docker 命名卷（`one-host-pilot_ohp-pgdata` / `one-host-pilot_ohp-ssh` / `one-host-pilot_ohp-claude-data`），重新运行最新版 `bootstrap.sh` 时，脚本检测到旧卷存在且 `./data/postgres` 为空会**主动中止保护**，不会覆盖你的 `docker-compose.yml` 或启动空库。按终端提示先 `docker compose stop`，再用 `cp -a` 把 3 个旧卷的 `_data/.` 分别复制到 `./data/{postgres,ssh,claude}` 并校准目录权限后重新运行 `bootstrap.sh` 即可无损切换（旧命名卷可暂留作回滚快照）；若确定要丢弃旧库做全新安装，可传入 `--skip-legacy-check`。
:::

### 3. 无损升级被管机探针

在被管机上带 `--upgrade-only` 重新执行安装脚本，会保留现有的 `/etc/ohp/probe.env` 凭据与上报周期，只替换二进制文件并重启服务：

```bash
curl -fsSL "http://203.0.113.10:19114/install/probe.sh" | sudo bash -s -- --upgrade-only
```

---

## 常见问题排查（FAQ）

### Q1：用公网 IP 或域名打开面板登录，报跨域错误（CORS）？

**典型报错**：浏览器控制台出现
`Access to fetch at 'http://203.0.113.10:19113/api/v1/auth/login' from origin 'http://203.0.113.10:19113' has been blocked by CORS policy`（或输入密钥点登录无响应 / 接口被拦）。

**原因与解决**：`.env` 里的 `OHP_CORS_ORIGINS` 默认只放行了 `localhost:19113` 和 `127.0.0.1:19113`。把浏览器地址栏当前的**完整协议 + 域名或 IP + 端口（末尾不要加 `/`）**加进去（多个地址用英文逗号分隔）：

```bash
cd /opt/one-host-pilot
# 例如同时允许域名和公网 IP 访问：
# OHP_CORS_ORIGINS=https://ops.example.com,http://203.0.113.10:19113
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
# 容器内直接清理（GHCR 版与本地源码版通用）
docker exec ohp-api ssh-keygen -f /etc/ohp/ssh/known_hosts -R 198.51.100.20

# 或在宿主机直接操作绑定目录 ./data/ssh
sudo ssh-keygen -f /opt/one-host-pilot/data/ssh/known_hosts -R 198.51.100.20
```

清理后回到该主机的 **主机设置** 点击 **测试 SSH 连通**，系统会自动信任并记录新指纹。

---

### Q5：Web SSH 空闲一会儿就断，或者 AI 回复到一半断流 / 卡住最后一起弹出？

**典型现象**：
- 终端突然打印 `[连接已断开 (1006)]`；
- AI 思考或等待审批接近 100 秒时连接中断（套 Cloudflare 时报 `524 A Timeout Occurred`），或者文字不是逐字流出而是卡半天最后整段蹦出来。

**排查重点**：

1. **检查反向代理的长连接与缓冲设置**：
   - Web SSH（`/api/v1/hosts/{id}/terminal/ws`）需透传 `Upgrade` / `Connection` 升级头并拉长超时（建议 ≥ `3600s`）。
   - AI 流式响应（`/api/v1/claude/sessions/{id}/messages`）需关闭代理缓冲（如 Nginx `proxy_buffering off` / Caddy `flush_interval -1`）并拉长超时（建议 ≥ `3600s`）。
   - 接入要点与参考片段见 [Docker 架构与反向代理](./docker-architecture.md)。
2. **检查是否开启了 Cloudflare 小黄云**：
   - Cloudflare Free/Pro 代理强制限制单次请求 **100 秒超时**，建议把面板域名切为 **仅 DNS（灰云）** 或改走内网隧道。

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
  - **推荐做法**：进入 **`插件与设置 → 系统设置 → Claude AI 与权限`** 点击 **配置模型与接口**，把运行引擎切换为 **轻量直连 API（`direct-api`）**（同样支持 Anthropic 与 OpenAI 兼容模型、34 项内置工具、实时直播终端和 Diff 审批），然后停掉 `ohp-claude` 容器释放内存：
    ```bash
    docker compose --env-file .env stop ohp-claude
    ```
  - 如果想保留 `claude-code` 容器，可给宿主机补 `1–2 GB` Swap，并在长对话时及时点击聊天栏的 **压缩（`/compact`）**。
- **如果不是 OOM 而是启动报错**：核对 `.env` 中 `OHP_CLAUDE_RUNNER_SECRET` 非空且未被删改，然后重启容器：`docker compose --env-file .env up -d --force-recreate ohp-api ohp-claude`。

---

### Q7：忘记 `OHP_ADMIN_KEY` 登录密码怎么重置？

不需要重装，也不会影响已有数据。根据你是否曾在初始化引导或 **插件与设置** 里自定义过管理密钥，分为两种情况：

#### 情况 A：一直使用 `.env` 初始管理密钥（未在面板自定义修改）

直接更新主控 `.env` 中的 `OHP_ADMIN_KEY` 并重建 `ohp-api` 即可：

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

#### 情况 B：曾在面板里自定义过管理密钥（数据库哈希已覆盖 `.env`）

当数据库 `system_onboarding.admin_key_hash` 生效时，单独修改 `.env` 里的 `OHP_ADMIN_KEY` 不会覆盖它。可以通过环境变量 **`OHP_FORCE_ENV_ADMIN_KEY=true`** 应急回退到 `.env` 密钥恢复登录：

```bash
cd /opt/one-host-pilot

# 1. 查看或更新 .env 中你已知的 OHP_ADMIN_KEY，并开启应急回退开关
grep -q '^OHP_FORCE_ENV_ADMIN_KEY=' .env \
  && sed -i 's|^OHP_FORCE_ENV_ADMIN_KEY=.*|OHP_FORCE_ENV_ADMIN_KEY=true|' .env \
  || echo 'OHP_FORCE_ENV_ADMIN_KEY=true' >> .env

# 2. 重建 ohp-api，立即生效（此时忽略数据库密钥，改为校验 .env 中的 OHP_ADMIN_KEY）
docker compose --env-file .env up -d --force-recreate ohp-api
```

应急登录后：
1. 进入 **插件与设置 → 系统设置 → 安全与凭据**（`/plugins?tab=settings&section=security`），重新设置一个新的自定义管理密钥（或确认继续使用 `.env` 密钥）。
2. 如需恢复由数据库接管密钥，删掉 `.env` 中的 `OHP_FORCE_ENV_ADMIN_KEY=true`（或改为 `false`）并再次执行 `docker compose --env-file .env up -d --force-recreate ohp-api`。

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

# 方案 A：仅停止并删除容器（./data/ 与 .env 完整保留，日后可原地重启恢复）
docker compose --env-file .env down

# 方案 B：彻底清空容器与整个安装/数据目录（包含 ./data/{postgres,ssh,claude} 与 .env，操作不可逆！）
docker compose --env-file .env down
cd / && sudo rm -rf /opt/one-host-pilot
```

::: info 顺带一提：访问 `:19114/api/v1/hosts` 或 `:19114/api/v1/mcp` 返回 `404` 正常吗？
**完全正常。** `:19114` 是纯探针端口，只开放探针健康检查、上报与安装包下载 4 个端点，任何面板管理或 MCP 请求在 `:19114` 上都会直接返回 `404`。请通过面板端口（默认 `19113`）或已配好的 HTTPS 域名访问管理界面与 MCP。
:::
