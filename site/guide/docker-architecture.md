# HTTPS 反向代理与环境变量

准备绑定域名上线公网，或调整监控采样保留、日志轮转与 AI 容器内存限制时看这篇。  
如果你想先了解 4 容器隔离拓扑与 `:19114` 探针口设计原理，可直接查看 [工作原理与安全架构](./introduction.md)。

---

## 反向代理接入要点

无论使用 Nginx、Caddy、Traefik、宝塔、1Panel、NPM 还是 Tailscale Serve，配好 HTTPS 后务必满足下面 **3 条黄金规则**：

1. **反代上游指向 `127.0.0.1:19113` 并同步 `.env`**：
   - 将 `.env` 中的 `OHP_WEB_PORT` 改为 `127.0.0.1:19113`（禁止公网直连明文端口），把公网域名写入 `OHP_CORS_ORIGINS=https://ops.example.com`，再执行 `docker compose --env-file .env up -d` 生效。
   - **探针上报（可选套 HTTPS）**：只反代到 `127.0.0.1:19114`（切勿指向 `18090`），并同步更新 `.env` 的 `OHP_DEFAULT_PROBE_SERVER_URL`；全部节点均切到 HTTPS 后，即可在防火墙关闭公网 `19114`。
2. **Web SSH 放行 WebSocket 升级头**：`GET /api/v1/hosts/{id}/terminal/ws` 必须透传 `Upgrade` / `Connection` 升级头、关闭缓冲，并将读写超时拉长至 ≥ `3600s`。
3. **AI 流式响应禁用响应缓冲并拉长超时**：`POST /api/v1/claude/sessions/{id}/messages` 走 SSE 流式推送，必须关闭代理缓冲（Nginx `proxy_buffering off` / Caddy `flush_interval -1`）且读写超时 ≥ `3600s`，否则回复会整段卡顿或在等待审批时断流。

::: warning Cloudflare 小黄云（Proxy）100s 超时坑
Cloudflare Free / Pro 代理会强制掐断超过 100 秒的空闲或长耗时 HTTP 连接，容易导致 Web SSH 空闲断线，或 AI 耗时排查与等待审批时返回 `524` 断流。面板域名建议切为 **仅 DNS（灰云）**，或通过 Tailscale / WireGuard 内网访问。
:::

配好后建议做一次快速验收：通过 HTTPS 打开面板可正常登录、Web SSH 能流畅交互、AI 助手回复能逐字流式输出即配置无误。

::: details Nginx / Caddy 反向代理参考配置

**Nginx（仅列关键 `location`，TLS 证书与 80 跳 443 按你现有站点模板配置）：**

```nginx
# Web SSH（WebSocket）
location ~ ^/api/v1/hosts/[^/]+/terminal/ws$ {
    proxy_pass http://127.0.0.1:19113;
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
    proxy_set_header Host $http_host;
    proxy_buffering off;
    proxy_read_timeout 3600s;
    proxy_send_timeout 3600s;
}

# AI 流式响应（SSE，严禁缓冲）
location ~ ^/api/v1/claude/sessions/[^/]+/messages$ {
    proxy_pass http://127.0.0.1:19113;
    proxy_http_version 1.1;
    proxy_set_header Host $http_host;
    proxy_set_header Connection "";
    proxy_buffering off;
    proxy_cache off;
    proxy_read_timeout 3600s;
    proxy_send_timeout 3600s;
}

# 其余页面与管理 API
location / {
    proxy_pass http://127.0.0.1:19113;
    proxy_http_version 1.1;
    proxy_set_header Host $http_host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
}
```

**Caddy：**

```text
ops.example.com {
    reverse_proxy 127.0.0.1:19113 {
        flush_interval -1
    }
}

# 可选：探针独立 HTTPS 上报入口（仅反代 19114）
probe.example.com {
    reverse_proxy 127.0.0.1:19114
}
```

:::

---

## `.env` 环境变量速查表

下表列出公网接入与日常调优最常修改的参数（Compose 文件里固定写死的容器内路径与 `OHP_LOCAL_HOST_ID=none` 无需手工改动）。修改 `.env` 后执行 `docker compose --env-file .env up -d`（仅修改后端变量时可执行 `docker compose --env-file .env up -d --force-recreate ohp-api`）使其生效。

### 常用公网与运维调优

| 变量名 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `OHP_WEB_PORT` | `19113` | `ohp-web` 宿主机映射端口（与本地 `bun run dev` 的 `5173` 错开）；配好反代后建议改为 `127.0.0.1:19113` 仅限本机访问 |
| `OHP_CORS_ORIGINS` | `http://localhost:19113,http://127.0.0.1:19113` | 允许访问面板的浏览器来源（英文逗号分隔，不带末尾 `/`）；启用公网 IP 或域名反代后务必加入 |
| `OHP_DEFAULT_PROBE_SERVER_URL` | `http://your-master-ip:19114` | 面板生成探针安装命令时自动预填的上报地址 |
| `OHP_METRIC_RETENTION_DAYS` | `30` | 历史监控采样默认保留天数（`0` 关闭自动清理，小盘机建议 `7`）；在面板「数据保留与存储」修改后以数据库配置为准 |
| `OHP_METRIC_PRUNE_INTERVAL` | `1h` | 后台分批清理过期历史采样的执行周期（支持 Go 时长如 `30m` / `1h`，也可用 `OHP_METRIC_PRUNE_INTERVAL_SEC` 指定秒数） |
| `OHP_CLAUDE_MEM_LIMIT` | `768m` | `ohp-claude` 容器内存上限，防止 AI CLI 峰值占用影响同机服务与数据库 |
| `OHP_CLAUDE_NODE_OPTIONS` | `--max-old-space-size=384` | 传递给 `ohp-claude` 容器内 Node.js 的堆上限参数 |
| `OHP_IMAGE_TAG` | `latest` | GHCR 预构建镜像标签（`docker-compose.ghcr.yml` 使用） |

::: details 查看全部环境变量与默认值（自动生成密钥 / 进阶阈值）

**必填与核心密钥**

| 变量名 | 必填 | 默认值 | 说明 |
| :--- | :--- | :--- | :--- |
| `POSTGRES_PASSWORD` | **是** | — | PostgreSQL 强随机密码（建议 `openssl rand -hex 24`），需与 `OHP_DATABASE_URL` 内密码一致 |
| `OHP_DATABASE_URL` | **是** | — | 数据库连接串，容器内主机名固定为 `ohp-postgres` |
| `OHP_SECRET_KEY` | **是** | — | 64 位十六进制（32 字节）AES-256-GCM 静态加密密钥（`openssl rand -hex 32`），用于加密 DNS / AI / 宝塔 / 1Panel 凭据 |
| `OHP_ADMIN_KEY` | **强烈建议** | 留空关闭鉴权 | 面板登录管理密钥；生产环境必须设置。修改后既有登录会话全部自动失效 |
| `OHP_CLAUDE_RUNNER_SECRET` | **是** | — | `ohp-api` 与 `ohp-claude` 内部共享鉴权密钥（`openssl rand -hex 32`） |

**进阶与数据库参数**

| 变量名 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `POSTGRES_USER` | `ohp` | PostgreSQL 用户名 |
| `POSTGRES_DB` | `ohp` | PostgreSQL 数据库名 |
| `OHP_ENV_FILE` | `.env` | Compose 读取的环境文件路径，GHCR 版与源码版默认均为 `.env` |
| `OHP_SESSION_TTL_HOURS` | `168`（7 天） | 浏览器管理登录 Cookie 有效期（小时） |
| `OHP_STALE_THRESHOLD_SEC` | `120` | 样本内容持续无更新标记为陈旧样本（`stale`）的阈值（秒） |
| `OHP_DISCONNECT_THRESHOLD_SEC` | `180` | 探针失联标记为断联（`disconnected`）的阈值（秒） |
| `OHP_REPORT_INTERVAL_SEC` | `15` | 推荐探针上报间隔（秒） |
| `OHP_FORCE_ENV_ADMIN_KEY` | `false` | 忘记在面板自定义的数据库管理密钥时，临时设为 `true` 可强制回退校验 `.env` 中的 `OHP_ADMIN_KEY` 恢复登录 |

:::

---

## 单目录持久化与资源控制

- **单目录持久化（`./data/`）**：数据库、SSH 密钥与 AI 会话统一以相对绑定挂载收口在 `./data/{postgres,ssh,claude}`，即使误执行 `docker compose down -v` 也不会删库；完整目录结构与手动权限初始化见 [快速安装与首次登录](./quick-start.md)。
- **日志封顶与内存护栏**：4 个容器默认开启 `json-file` 日志轮转（`max-size: 10m`、`max-file: 3`，总计封顶 120 MB）；`ohp-claude` 默认限制内存 `768m`（Node 堆上限 `384 MB`），`ohp-api` 每小时分批清理 30 天前历史采样。
- **低配机免启 `ohp-claude`（512 MB–1 GB VPS）**：内存吃紧时仅拉起 `ohp-postgres`、`ohp-api`、`ohp-web` 即可省下约 750 MB 镜像磁盘与 300–600 MB 峰值内存，在 **插件与设置 → 系统设置 → Claude AI 与权限** 切为 **直连 API（`direct-api`）** 照常使用全部工具；OOM 排查与处理见 [FAQ：`ohp-claude` OOM 137](./faq.md#q6-claude-oom)。

---

## 下一步

- 反向代理配置妥当后，前往 [接入第一台服务器](./onboarding-hosts.md) 接入你的服务器。
- 需要配置定时自动备份、平滑升级或迁移新主控？继续阅读 [升级、备份与迁移](./security-and-troubleshooting.md)。
- 遇到 CORS、Web SSH 断线或 OOM 等报错？直接查 [常见问题（FAQ）](./faq.md)。
