# Docker 架构与反向代理

OH Pilot 默认以 **4 个独立容器**运行在专属 Docker 网桥 `ohp-net` 中。所有容器都不挂载宿主机 `/var/run/docker.sock`，也不开启 `privileged` 特权模式。

---

## 为什么拆成 4 个容器

把前端、后端、数据库和 AI CLI 拆开，既方便独立升级，也把各层权限隔离开来：

| 容器名 | 镜像（GHCR 版） | 宿主机端口 | 持久化卷 | 职责与安全边界 |
| :--- | :--- | :--- | :--- | :--- |
| `ohp-postgres` | `postgres:18-alpine` | **无**（仅内网 `:5432`） | `ohp-pgdata:/var/lib/postgresql` | 存放主机元数据、探针快照、加密凭据与操作记录，不对外暴露数据库端口 |
| `ohp-api` | `ghcr.io/zhuandiliba/one-host-pilot-api:latest` | `127.0.0.1:18090`（本机管理）<br>`0.0.0.0:19114`（纯探针） | `ohp-ssh:/etc/ohp/ssh`（源码版绑定宿主机 `/etc/ohp/ssh`） | Go 控制面主程序：接收探针上报、执行 SSH 运维与远程维护、分发探针包、`cap_drop: [ALL]`、注入 `host.docker.internal` |
| `ohp-web` | `ghcr.io/zhuandiliba/one-host-pilot-web:latest` | `${OHP_WEB_PORT:-5173}:80` | 无（只读根文件系统 + tmpfs） | 静态前端页面 + 内置 Nginx 代理 `/api/` 与 `/install/`，容器文件系统设为只读 |
| `ohp-claude` | `ghcr.io/zhuandiliba/one-host-pilot-claude:latest` | **无**（仅内网 `:18095`） | `ohp-claude-data:/home/claude/.claude` | 可选容器：非 root 运行官方 `@anthropic-ai/claude-code` CLI，**容器内没有任何数据库密码、管理密钥或 SSH 私钥** |

### 日常使用中最实用的两个设计亮点

1. **被管机直接从主控 `:19114` 拉取探针，完全不需要访问 GitHub**
   `ohp-api` 镜像已经内置交叉编译好的 `linux/amd64` 与 `linux/arm64` 版 `ohp-probe`、`ohp-docker-ro-proxy` 二进制文件和 `sha256sums.txt`。给新机器装探针时，安装脚本直接从你自己的主控下载并完成 SHA-256 校验，国内云服务器和纯内网机器不需要配任何代理。
2. **1 GB 低配主控机可跳过 `ohp-claude`，直接用 Go `direct-api` 模式**
   `ohp-claude` 仅在使用官方 Node.js 版 Claude Code CLI 引擎时需要。如果主控内存吃紧（如 1 GB VPS），只启动前 3 个容器就能省下约 250–400 MB 内存：
   ```bash
   cd /opt/one-host-pilot
   docker compose --env-file .env up -d ohp-postgres ohp-api ohp-web
   ```
   登录面板后，在 **插件与设置 → 系统设置** 里将 AI 引擎选为 **直连 API（`direct-api`）**，依然可以使用 Anthropic / OpenAI / DeepSeek / Gemini / Qwen / 中转站 / 本地 Ollama 和全部 19 个内置运维工具。

### `:19114` 探针端口与 `ohp-claude` 隔离说明

- **管理与探针分端口监听**：`ohp-api` 在 `:18090` 上提供完整面板 API、Web SSH 和 AI 接口（仅绑定宿主机 `127.0.0.1` 和容器内网）；面向被管机开放的 `0.0.0.0:19114` **只允许 4 个路径**：
  1. `GET /api/v1/health`（健康检查）
  2. `POST /api/v1/probe/report`（探针指标上报，校验每台机器独立的 SHA-256 令牌）
  3. `GET /install/probe.sh`（探针安装脚本）
  4. `GET /install/bin/{filename}`（预编译探针二进制与 `sha256sums.txt`）

  任何访问 `:19114` 的管理、登录、主机操作或终端路径都会直接返回 `404`。
- **`ohp-claude` 零静态密钥**：`ohp-claude` 和 `ohp-api` 之间只通过 `OHP_CLAUDE_RUNNER_SECRET` 互相认证。每次对话时，`ohp-api` 临时签发一个只对当前轮次、仅限 `POST /api/v1/mcp` 有效的短时令牌，轮次结束或中断后立即失效；CLI 子进程本身也读取不到 `OHP_CLAUDE_RUNNER_SECRET`、数据库密码或 SSH 私钥。

---

## `.env` 环境变量速查表

以下是 `.env` 中可配置的主要变量（Compose 文件里固定写死的项目如 `OHP_LOCAL_HOST_ID=none` 和容器内路径无需手工改动）：

| 变量名 | 必填 | 默认值 | 说明 |
| :--- | :--- | :--- | :--- |
| `POSTGRES_USER` | 否 | `ohp` | PostgreSQL 用户名 |
| `POSTGRES_DB` | 否 | `ohp` | PostgreSQL 数据库名 |
| `POSTGRES_PASSWORD` | **是** | — | PostgreSQL 强随机密码（建议 `openssl rand -hex 24`），需与 `OHP_DATABASE_URL` 内密码一致 |
| `OHP_DATABASE_URL` | **是** | — | 数据库连接串，容器内主机名固定为 `ohp-postgres` |
| `OHP_SECRET_KEY` | **是** | — | 64 位十六进制（32 字节）AES-256-GCM 静态加密密钥（`openssl rand -hex 32`），用于加密 DNS / AI / 宝塔凭据 |
| `OHP_ADMIN_KEY` | **强烈建议** | 留空关闭鉴权 | 面板登录管理密钥；生产环境必须设置。修改后既有登录会话全部自动失效 |
| `OHP_CLAUDE_RUNNER_SECRET` | **是** | — | `ohp-api` 与 `ohp-claude` 内部共享鉴权密钥（`openssl rand -hex 32`） |
| `OHP_DEFAULT_PROBE_SERVER_URL` | 否 | `http://your-master-ip:19114` | 面板生成探针安装命令时自动预填的上报地址 |
| `OHP_CORS_ORIGINS` | 否 | `http://localhost:5173,http://127.0.0.1:5173` | 允许访问面板的浏览器来源（英文逗号分隔，不带末尾 `/`）；启用公网 IP 或域名反代后务必加入 |
| `OHP_WEB_PORT` | 否 | `5173` | `ohp-web` 宿主机映射端口；配置反代后可改为 `127.0.0.1:5173` 仅限本机访问 |
| `OHP_IMAGE_TAG` | 否 | `latest` | GHCR 预构建镜像标签（`docker-compose.ghcr.yml` 使用） |
| `OHP_ENV_FILE` | 否 | `.env` | Compose 读取的环境文件路径，GHCR 版与源码版默认均为 `.env` |
| `OHP_SESSION_TTL_HOURS` | 否 | `168`（7 天） | 浏览器管理登录 Cookie 有效期（小时） |
| `OHP_STALE_THRESHOLD_SEC` | 否 | `120` | 样本内容持续无更新标记为陈旧样本（`stale`）的阈值（秒） |
| `OHP_DISCONNECT_THRESHOLD_SEC` | 否 | `180` | 探针失联标记为断联（`disconnected`）的阈值（秒） |
| `OHP_REPORT_INTERVAL_SEC` | 否 | `15` | 推荐探针上报间隔（秒） |

---

## 生产 HTTPS 反向代理配置

如果面板需要从公网访问，强烈建议配好 HTTPS 反向代理（如 `https://ops.example.com`），并把 `5173` 锁定在本机回环地址，防止有人绕过 HTTPS 直接连明文端口。

### 第 1 步：把 `5173` 锁到 `127.0.0.1` 并更新 CORS

编辑 `/opt/one-host-pilot/.env`：

```dotenv
# 仅绑定本机回环，禁止公网直接访问 5173（强制走 443 HTTPS 反代）
OHP_WEB_PORT=127.0.0.1:5173

# 加入你的正式 HTTPS 域名
OHP_CORS_ORIGINS=https://ops.example.com

# 如同步给探针配置了 HTTPS 反代域名，可一并改为：
# OHP_DEFAULT_PROBE_SERVER_URL=https://probe.example.com
```

> 如果你的 `docker-compose.yml` 是自行改写的固定端口写法，直接把 `ohp-web` 的端口行改为 `- "127.0.0.1:5173:80"` 即可。

重新应用配置并核验监听地址：

```bash
cd /opt/one-host-pilot
docker compose --env-file .env up -d

# 确认 5173 仅监听 127.0.0.1，不再监听 0.0.0.0 或 [::]
sudo ss -tlnp | grep 5173
# 预期输出类似：LISTEN 0 4096 127.0.0.1:5173 0.0.0.0:*
```

::: warning 两条长连接必须关闭反向代理缓冲
OH Pilot 有两条关键长连接，配置反向代理时必须显式透传并关闭缓冲，否则终端会连不上、AI 回复会卡到整段结束才一次性弹出：
1. **Web SSH 交互终端**：`GET /api/v1/hosts/{id}/terminal/ws`（WebSocket 升级 + 长超时）
2. **AI 流式响应（SSE）**：`POST /api/v1/claude/sessions/{id}/messages`（禁用 `proxy_buffering` + 长超时）
:::

### 第 2 步：配置 Nginx 或 Caddy

#### 方案 A：Nginx 完整配置（含可选探针 HTTPS 反代）

将以下配置保存为 `/etc/nginx/sites-available/oh-pilot.conf`（按需替换域名与证书路径），软链到 `sites-enabled` 后执行 `sudo nginx -t && sudo systemctl reload nginx`：

```nginx
map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      close;
}

# HTTP 自动跳转 HTTPS
server {
    listen 80;
    server_name ops.example.com;
    return 301 https://$host$request_uri;
}

# 主控 Web 面板（HTTPS）
server {
    listen 443 ssl http2;
    server_name ops.example.com;

    ssl_certificate     /etc/letsencrypt/live/ops.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/ops.example.com/privkey.pem;

    client_max_body_size 16m;

    # 1. Web SSH 交互终端（WebSocket 长连接）
    location ~ ^/api/v1/hosts/[^/]+/terminal/ws$ {
        proxy_pass http://127.0.0.1:5173;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $connection_upgrade;
        proxy_set_header Host $http_host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_buffering off;
        proxy_read_timeout 3600s;
        proxy_send_timeout 3600s;
    }

    # 2. AI 实时流式输出（SSE 严禁缓冲，支持长时间等待 Diff 审批）
    location ~ ^/api/v1/claude/sessions/[^/]+/messages$ {
        proxy_pass http://127.0.0.1:5173;
        proxy_http_version 1.1;
        proxy_set_header Host $http_host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Connection "";
        proxy_buffering off;
        proxy_cache off;
        chunked_transfer_encoding on;
        proxy_read_timeout 3600s;
        proxy_send_timeout 3600s;
        add_header X-Accel-Buffering no;
    }

    # 3. 常规前端资源与管理 API
    location / {
        proxy_pass http://127.0.0.1:5173;
        proxy_http_version 1.1;
        proxy_set_header Host $http_host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Connection "";
        proxy_read_timeout 120s;
    }
}

# 可选：为远端探针上报提供独立 HTTPS 入口（只反代到纯探针端口 19114，切勿反代到 18090！）
server {
    listen 443 ssl http2;
    server_name probe.example.com;

    ssl_certificate     /etc/letsencrypt/live/probe.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/probe.example.com/privkey.pem;

    client_max_body_size 8m;

    location / {
        proxy_pass http://127.0.0.1:19114;
        proxy_http_version 1.1;
        proxy_set_header Host $http_host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_read_timeout 60s;
    }
}
```

#### 方案 B：Caddy 完整配置（自动签发 TLS 证书）

Caddy 会自动申请并续期 Let's Encrypt 证书，且原生透传 WebSocket；加上 `flush_interval -1` 即可确保 AI SSE 逐块实时输出：

```text
# 主控 Web 面板
ops.example.com {
    reverse_proxy 127.0.0.1:5173 {
        flush_interval -1
    }
}

# 可选：纯探针 HTTPS 上报入口（仅反代到 19114）
probe.example.com {
    reverse_proxy 127.0.0.1:19114
}
```

如果启用了 `probe.example.com`，别忘了把 `.env` 里的 `OHP_DEFAULT_PROBE_SERVER_URL` 改成 `https://probe.example.com` 并重启 `ohp-api`，如果全部节点都改走 HTTPS 上报，防火墙里甚至可以关闭公网 `19114` 端口。

---

### 注意：Cloudflare 小黄云（Proxy）的 100 秒超时坑

如果你把 `ops.example.com` 托管在 Cloudflare 并开启了橙色代理（小黄云），要注意 Cloudflare Free/Pro 套餐对空闲或长耗时 HTTP 连接强制执行 **100 秒超时限制**：

- **典型症状**：打开 Web SSH 空闲一分多钟后突然断线，或者 AI 在执行耗时排查工具 / 等待你审批 Diff 时直接断流并报 `524 A Timeout Occurred`。
- **推荐做法**：在 Cloudflare DNS 里把 `ops.example.com`（以及 `probe.example.com`）切换为 **仅 DNS（灰云）**，直连你的 Nginx / Caddy HTTPS 证书；或者只通过 Tailscale / WireGuard 内网访问面板。

---

### 第 3 步：反向代理配置完成后自检

套好反代后，用下面几条命令核对常规接口、长连接透传与探针隔离是否全部正常：

```bash
# 1. 验证 HTTPS 健康检查（预期返回 200 且 dbStatus 为 ok）
curl -fsS https://ops.example.com/api/v1/health

# 2. 验证 WebSocket 升级请求能顺利到达 ohp-api
# 未登录状态下返回 401 Unauthorized 是正常的（说明反代已透传升级头给后端，没有被反代拦成 400/502）
curl -i -N --max-time 5 \
  -H "Connection: Upgrade" \
  -H "Upgrade: websocket" \
  -H "Sec-WebSocket-Version: 13" \
  -H "Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==" \
  https://ops.example.com/api/v1/hosts/test-check/terminal/ws

# 3. 验证 AI SSE 路由关闭了代理缓冲（检查响应头与及时返回，不要挂起缓冲）
# 未登录状态会立即返回 401，确认 nginx/caddy 未出现 502/504；
# 如已带登录 Cookie 测试，可观察响应头中包含 X-Accel-Buffering: no 且数据逐行即时输出
curl -i -N --max-time 5 -X POST \
  -H "Content-Type: application/json" \
  -d '{"content":"ping"}' \
  https://ops.example.com/api/v1/claude/sessions/test-check/messages

# 4. 如配置了探针域名 probe.example.com，核对管理接口严格返回 404、健康检查返回 200
curl -sS -o /dev/null -w "health=%{http_code}\n" https://probe.example.com/api/v1/health
curl -sS -o /dev/null -w "hosts=%{http_code}\n"  https://probe.example.com/api/v1/hosts
# 预期输出：health=200 且 hosts=404
```

---

## 下一步

- 反向代理配置妥当后，前往 [接入宿主机与远端节点](./onboarding-hosts.md) 接入你的服务器。
- 想配置定时自动备份、迁移新主控或排查常见问题？查看 [安全模型、备份与排错](./security-and-troubleshooting.md)。
