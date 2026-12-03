# 安全模型、备份与排错

本节汇总 OH Pilot 的核心安全红线、三条状态语义铁律、PostgreSQL 备份恢复、版本平滑升级步骤以及高频排错 FAQ。

---

## 纵深安全模型

### 1. 身份鉴权与会话保护
- **单一管理密钥（`OHP_ADMIN_KEY`）**：生产环境务必设置强随机密钥。登录成功后下发经 `HMAC-SHA256` 签名的 `HttpOnly` 会话 Cookie（默认有效期 `168` 小时，可通过 `OHP_SESSION_TTL_HOURS` 调整）。
- **在线防爆破限流**：单 IP 在 5 分钟滑动窗口内登录失败达到 10 次即自动限流拒绝。
- **密钥轮换即时作废**：修改 `.env` 中的 `OHP_ADMIN_KEY` 并重启 `ohp-api` 后，所有历史会话 Cookie 立即失效。
- **自动化接口鉴权**：CLI 或外部 MCP 客户端可通过 `X-OHP-Admin-Key` 或 `Authorization: Bearer <OHP_ADMIN_KEY>` 访问管理接口。

### 2. 凭据加密与隔离
- **AES-256-GCM 静态加密**：DNS 服务商凭据、Claude API Key、宝塔面板密钥均使用 32 字节 `OHP_SECRET_KEY` 加密后落库。
- **探针凭据仅存哈希**：每台主机拥有独立的高熵探针令牌，数据库仅保存 `SHA-256` 摘要，支持随时轮换与单条吊销。
- **容器零越权**：`ohp-postgres` 与 `ohp-claude` 零宿主机端口；`ohp-web` 启用只读根文件系统；`ohp-api` 与 `ohp-claude` 均配置 `cap_drop: [ALL]` 与 `no-new-privileges:true`；全栈零 `/var/run/docker.sock` 挂载。

### 3. 内核硬护栏（永不可绕过）
无论主机 Claude 权限设为哪一档（即便设为 `full_access` 或开启临时调试窗口），控制面硬编码阻断以下行为：
- **严禁读取或泄露敏感文件**：`/etc/ohp/*`、`ohp_ed25519`、`docker.env`、`probe.env`、`ohpd.env`、`/root/.ssh`、`/.ssh/`、`authorized_keys`、`/etc/shadow`、`/www/server/panel/config/api.json` 以及任意 `.env` / `.key` / `.pem` 路径。
- **严禁破坏控制面与防失联组件**：禁止停止、重启、禁用或销毁 `sshd` / `ssh`、`ohp-api`、`ohp-web`、`ohp-postgres`、`ohp-probe`、`ohp-docker-ro-proxy`、`ohpd`。
- **严禁高危破坏命令**：拦截 `rm -rf /`、`rm --no-preserve-root`、`mkfs`、`dd ... of=/dev/`、fork 炸弹、`shutdown` / `reboot` / `poweroff` / `halt`、`ufw disable` 与 `iptables -F`。

---

## 三条语义铁律与断联写保护

| 铁律 | 判定条件 / 阈值 | 系统行为 |
| :--- | :--- | :--- |
| **缺测 ≠ 0%** | 探针字段为 `null` 或权限不足 | 界面渲染「缺测」或 `—`，AI 提示词强制要求声明“数据缺失” |
| **重复旧样本 ≠ 新采样** | `lastSampleChangedAt` 距今超过 `120s`（可配 `OHP_STALE_THRESHOLD_SEC`） | 主机转入 `stale` 状态，提示样本内容停滞 |
| **断联 ≠ 故障恢复** | 超过 `180s` 未收到有效上报（可配 `OHP_DISCONNECT_THRESHOLD_SEC`） | 主机转入 `disconnected`：冻结最后快照、保留全部未解除告警；**所有写操作与 AI 写工具自动拒绝并返回 `409 Conflict`**，同时写入审计流水 |

---

## PostgreSQL 备份与恢复

建议通过 cron 定期备份数据库，并将 `.env`（含 `OHP_SECRET_KEY`）与主控 SSH 密钥离线异地保管。

::: warning 务必同步保管 `OHP_SECRET_KEY`
数据库内加密存储的 DNS 账号、Claude API Key 与宝塔凭据均依赖 `.env` 中的 `OHP_SECRET_KEY` 解密。若仅恢复 SQL 备份而更换了 `OHP_SECRET_KEY`，已有加密凭据将无法解密，需要重新填写。
:::

### 导出逻辑备份

```bash
docker exec ohp-postgres pg_dump -U ohp -d ohp \
  > ohp-backup-$(date +%Y%m%d-%H%M%S).sql
```

### 从备份文件恢复

```bash
# 1. 停止应用写入，保持数据库容器运行
cd /opt/one-host-pilot
docker compose --env-file .env stop ohp-api ohp-claude

# 2. 重建空库并导入（请先确认已做好当前状态备份）
docker exec -i ohp-postgres psql -U ohp -d postgres -c "DROP DATABASE IF EXISTS ohp; CREATE DATABASE ohp;"
docker exec -i ohp-postgres psql -U ohp -d ohp < ohp-backup-20260101-030000.sql

# 3. 重启控制面
docker compose --env-file .env up -d
```

### 备份主控 SSH 密钥卷（GHCR 命名卷版）

```bash
docker run --rm \
  -v one-host-pilot_ohp-ssh:/src:ro \
  -v "$(pwd)":/backup \
  alpine:3.21 tar czf /backup/ohp-ssh-backup.tar.gz -C /src .
```

---

## 平滑升级指南

### 1. 升级主控 4 容器（GHCR 预构建版）

数据库 Schema 迁移随 `ohp-api` 启动自动幂等执行，通常无需手工运行 SQL：

```bash
cd /opt/one-host-pilot
docker compose --env-file .env pull
docker compose --env-file .env up -d
docker compose --env-file .env ps
```

### 2. 无损升级被管机只读探针

在每台被管机（含宿主机自身）运行 `--upgrade-only`，保留既有 `/etc/ohp/probe.env` 凭据：

```bash
curl -fsSL "http://203.0.113.10:19114/install/probe.sh" | sudo bash -s -- --upgrade-only
```

---

## 高频排错 FAQ

### Q1：浏览器打开面板报跨域（CORS）或请求失败？
检查 `.env` 中的 `OHP_CORS_ORIGINS` 是否包含当前浏览器地址栏的**完整协议 + 域名/IP + 端口**（例如 `https://ops.example.com` 或 `http://203.0.113.10:5173`，末尾不要带斜杠），修改后重启 `ohp-api`：

```bash
cd /opt/one-host-pilot
docker compose --env-file .env up -d --force-recreate ohp-api
```

### Q2：接入 Docker 宿主机自身时提示 SSH 连接 `127.0.0.1:22` 被拒绝？
因为 `ohp-api` 运行在独立容器内，`127.0.0.1` 指向容器自身而非宿主机。请将宿主机的 SSH 主机改为 **`host.docker.internal`**（若宿主机绑定宝塔面板，面板地址同样填 `http://host.docker.internal:8888`），并确认宿主机 `sshd` 监听允许 Docker 网桥访问（例如 UFW 放行来自 `docker0` / `br-*` 网卡的 22 端口）。

### Q3：探针服务正在运行，但节点一直显示 `disconnected` 或 `stale`？
1. 在被管机查看探针日志，确认是否能连通主控 `:19114` 以及令牌是否匹配：
   ```bash
   sudo journalctl -u ohp-probe.service -n 50 --no-pager
   ```
2. 核对主控宿主机防火墙 / 云安全组是否放行 `19114/tcp` 给被管机来源 IP。
3. 在被管机直接测试连通性：
   ```bash
   curl -fsS http://203.0.113.10:19114/api/v1/health
   ```

### Q4：Web SSH 终端打不开 / 空闲不久断开，或 Claude 回复卡到最后一次性弹出？
这是前端反向代理缺少 WebSocket 升级头或开启了代理缓冲所致。请对照 [Docker 架构与反向代理](./docker-architecture.md) 检查：
- `/api/v1/hosts/{id}/terminal/ws` 必须透传 `Upgrade` / `Connection` 且 `proxy_read_timeout 3600s`；
- `/api/v1/claude/sessions/{id}/messages` 必须设置 `proxy_buffering off`、`proxy_cache off`、`add_header X-Accel-Buffering no`（Caddy 设 `flush_interval -1`）。

### Q5：Claude AI 设置页显示 `ohp-claude`「容器离线」？
1. 检查 `docker compose ps` 确认 `ohp-claude` 为 `Up (healthy)`；
2. 核对 `.env` 中 `OHP_CLAUDE_RUNNER_SECRET` 非空且已同时注入 `ohp-api` 与 `ohp-claude`；
3. 查看容器日志排查启动异常：
   ```bash
   docker compose --env-file .env logs -n 80 ohp-claude
   ```
   若暂时不想运行第 4 个容器，也可在设置页将运行引擎切换为 **轻量直连 API（`direct-api`）**。

### Q6：被管机重装系统后，SSH 测试报错提示主机密钥变更？
OH Pilot 默认启用 `known_hosts` TOFU 防中间人校验。确认目标机确实是主动重装系统后，从控制面的 `known_hosts` 中移除旧指纹并重新测试 SSH 连通即可：

```bash
# GHCR 命名卷版
docker exec ohp-api ssh-keygen -f /etc/ohp/ssh/known_hosts -R 198.51.100.20

# 源码挂载宿主机 /etc/ohp/ssh 版
sudo ssh-keygen -f /etc/ohp/ssh/known_hosts -R 198.51.100.20
```

### Q7：访问 `http://your-master-ip:19114/api/v1/hosts` 或 `/api/v1/mcp` 返回 `404` 是故障吗？
**不是故障，这是刻意设计的安全隔离。** `:19114` 是纯探针上报与安装分发端口，只开放健康检查、探针上报与二进制下载 4 个白名单端点，任何管理与 AI 接口在 `:19114` 上恒返回 `404`。请通过面板端口（默认 `5173`）或已配置的 HTTPS 域名访问管理接口与 MCP。
