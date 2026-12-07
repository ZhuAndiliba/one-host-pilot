# 升级、备份与迁移

日常版本升级、控制历史监控磁盘占用，以及做好定时备份并在换机时无损迁移主控端，按这篇操作即可。

::: tip 遇到报错或忘记密码？
CORS 跨域、宿主机 SSH 连不上、探针 401 断联、SSH 指纹不匹配、Web SSH / AI 断流、`ohp-claude` OOM 137、忘记管理员密码或干净卸载，请直接查看 [常见问题（FAQ）](./faq.md)。
:::

---

## 平滑升级

### 主控端升级（面板一键更新 / 手动 Compose）

数据库结构迁移会在 `ohp-api` 启动时自动幂等执行，不需要手动运行 SQL。

- **推荐方式（面板一键更新）**：打开 **插件与设置 → 系统设置 → 版本与系统**，点击 **一键更新**。更新器内置旧镜像回滚保护，新容器健康检查通过后会自动清理被替换的旧版镜像与 24 小时前的悬空层。
- **手动升级（GHCR 预构建版）**：在主控安装目录执行：

```bash
cd /opt/one-host-pilot
docker compose --env-file .env pull
docker compose --env-file .env up -d
docker compose --env-file .env ps
# 可选：手动回收悬空旧镜像层
docker image prune -f
```

::: details 早期版本（Docker 命名卷）升级迁移说明
早期安装若使用的是 Docker 命名卷（`one-host-pilot_ohp-pgdata` / `one-host-pilot_ohp-ssh` / `one-host-pilot_ohp-claude-data`），重新运行最新版 `bootstrap.sh` 时，脚本检测到旧卷存在且 `./data/postgres` 为空会**主动中止保护**，不会覆盖你的 `docker-compose.yml` 或启动空库。按终端提示先 `docker compose stop`，再用 `cp -a` 把 3 个旧卷的 `_data/.` 分别复制到 `./data/{postgres,ssh,claude}` 并校准目录权限后重新运行 `bootstrap.sh` 即可无损切换（旧命名卷可暂留作回滚快照）；若确定要丢弃旧库做全新安装，可传入 `--skip-legacy-check`。
:::

### 被管机探针一键升级

既可以在面板 **插件与设置 → 系统设置 → 版本与系统** 发起探针批量一键升级，也可以在被管机上带 `--upgrade-only` 重新执行安装脚本（会保留现有 `/etc/ohp/probe.env` 凭据与上报周期，仅替换二进制文件并重启服务）：

```bash
curl -fsSL "http://203.0.113.10:19114/install/probe.sh" | sudo bash -s -- --upgrade-only
```

---

## 历史采样保留与磁盘清理

探针默认每 15 秒上报一次，单台主机约产生 `2.6 MB/天`（约 `78 MB/月`）采样记录。为防止长期运行撑爆磁盘，`ohp-api` 默认每小时小批次自动清理超过 **30 天** 的历史采样，同时始终保留每台主机的最新快照（断联主机不受影响）。

### 在面板中直接管理

前往 **插件与设置 → 系统设置 → 版本与系统 → 数据保留与存储** 卡片：
- 实时查看 PostgreSQL 数据库总大小、历史采样表占用与行数；
- 在线调整保留天数（`7 / 14 / 30 / 90 / 180 / 365 天` 或 `不自动清理`），保存后持久化到数据库并覆盖 `.env` 中的 `OHP_METRIC_RETENTION_DAYS`；
- 点击 **立即清理过期采样**（二次确认）马上回收过期数据。

### 相关环境变量

如果希望部署前就预设保留周期，可在 `.env` 中调整 `OHP_METRIC_RETENTION_DAYS`（默认 `30`，设为 `0` 关闭自动清理，小盘机建议设为 `7`）与 `OHP_METRIC_PRUNE_INTERVAL`（默认 `1h`，也支持用 `OHP_METRIC_PRUNE_INTERVAL_SEC` 指定秒数）。完整参数见 [HTTPS 反向代理与环境变量](./docker-architecture.md)。

---

## 数据备份与无损迁移新主控机

### 备份必须包含哪 3 份数据？

默认部署把配置与状态都收口在 `/opt/one-host-pilot/{docker-compose.yml, .env, data/{postgres,ssh,claude}}` 内（相对绑定挂载，**误执行 `docker compose down -v` 也不会误删 `./data/`**）。要实现原地恢复或换机无损接管全部被管机，必须同步备份以下 3 份数据：

1. **PostgreSQL 18 数据库（`ohp` 库）**：保存主机台账、域名记录、插件配置、审计日志与 AI 对话历史。在线运行期间推荐使用 `pg_dump` 热备；若要打包整个目录做冷备，请先 `docker compose stop ohp-postgres`。
2. **主控 `.env` 文件**：最核心的是里面的 **`OHP_SECRET_KEY`**。数据库里加密保存的 DNS / Claude / 宝塔 / 1Panel 凭据全部依赖它解密——如果恢复了 SQL 备份却更换了新的 `OHP_SECRET_KEY`，所有已保存的外部密钥都无法解开，只能重新录入。
3. **主控 SSH 密钥目录（`./data/ssh`）**：GHCR 预构建版与本地源码 Compose 版的主控 Ed25519 密钥与 `known_hosts` 均持久化在 `./data/ssh`（映射至容器 `/etc/ohp/ssh`）。

### 手动导出与冷备

```bash
cd /opt/one-host-pilot

# 1. 导出 PostgreSQL 逻辑备份（gzip 压缩，在线热备推荐）
docker exec ohp-postgres pg_dump -U ohp -d ohp | gzip > ohp-db-$(date +%Y%m%d-%H%M%S).sql.gz

# 2. 备份主控 SSH 密钥（./data/ssh）
sudo tar czf ohp-ssh-$(date +%Y%m%d-%H%M%S).tar.gz -C /opt/one-host-pilot/data/ssh .

# 3. 同步异地保存 .env（含 OHP_SECRET_KEY，注意保持 0600 权限）
```

::: tip 冷备份整个安装目录
如果允许停机几十秒，也可以先优雅停止容器再一键打包整个目录（包含 `docker-compose.yml`、`.env` 与全部 `data/{postgres,ssh,claude}`）：

```bash
cd /opt/one-host-pilot && docker compose --env-file .env stop
sudo tar czf /var/backups/ohp-full-$(date +%Y%m%d-%H%M%S).tar.gz -C /opt one-host-pilot
docker compose --env-file .env start
```
:::

::: details 定时每日自动备份脚本（保留最近 7 天）

将下面脚本保存为 `/usr/local/bin/ohp-backup.sh`（默认打包 `${OHP_DIR}/data/ssh`，兼容尚未迁移的旧版命名卷，并自动清理 7 天前的旧备份）：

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

建议配合 `rclone` 或对象存储将 `/var/backups/ohp` 异步同步至异地，避免主控宿主机硬件故障时备份一起丢失。

:::

::: details 从备份恢复数据库（PostgreSQL 18）

PostgreSQL 18 支持 `DROP DATABASE ... WITH (FORCE)`，可自动断开残留连接，避免删库时卡在 `database is being accessed by other users`：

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

:::

::: details 无损迁移到一台全新的主控机（被管机零改造）

将 **原 `.env` + 数据库备份 + 主控 SSH 密钥** 一起迁移到新主控机，所有被管机几乎无需任何改动：

1. 在新主控机创建 `/opt/one-host-pilot` 与单目录数据布局，放入官方 GHCR 版 `docker-compose.yml` 与**原主控 `.env`**（务必保持 `OHP_SECRET_KEY` 不变，并设权限 `chmod 600 .env`）：
   ```bash
   mkdir -p /opt/one-host-pilot && cd /opt/one-host-pilot
   mkdir -p data/postgres data/ssh data/claude && chmod 700 data/ssh && chown 1000:1000 data/claude
   ```
2. 先单独启动数据库：`docker compose --env-file .env up -d ohp-postgres`，等其状态变为 `healthy` 后按上一节命令导入数据库备份。
3. **恢复主控 SSH 密钥到 `./data/ssh`**：
   ```bash
   sudo tar xzf /var/backups/ohp/ohp-ssh-20260601-033000.tar.gz -C /opt/one-host-pilot/data/ssh
   sudo chmod 700 /opt/one-host-pilot/data/ssh
   sudo chmod 600 /opt/one-host-pilot/data/ssh/ohp_ed25519 /opt/one-host-pilot/data/ssh/known_hosts
   ```
4. 拉起全部 4 个容器：`docker compose --env-file .env up -d`。
5. **被管机上线说明**：
   - **SSH 免改**：所有被管机的 `authorized_keys` 原本就信任主控 Ed25519 公钥，恢复同一份密钥后立刻恢复免密管控与 Web SSH。
   - **探针自动重连**：只要将原探针域名（如 `probe.example.com`）的 DNS 指向新主控 IP（或复用弹性公网 IP），所有被管机 `ohp-probe` 会在几十秒内自动重连，库内探针凭据哈希完全一致，**无需重装探针**。
   - 若探针当初直接填了旧主控裸 IP，只需在每台被管机替换 `/etc/ohp/probe.env` 中的 `OHP_SERVER` 并重启服务：
     ```bash
     sudo sed -i 's|旧主控IP|新主控IP|g' /etc/ohp/probe.env
     sudo systemctl restart ohp-probe.service
     ```

:::

---

## 下一步

- 升级或迁移后遇到连接、权限或密码问题？查看 [常见问题（FAQ）](./faq.md)。
- 需要调整反代配置或 `.env` 环境变量？查看 [HTTPS 反向代理与环境变量](./docker-architecture.md)。
