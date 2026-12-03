# Docker 架构与反向代理

OH Pilot 默认以 **4 容器组合**运行于独立的 Docker 桥接网络 `ohp-net` 中，所有容器均遵循最小权限原则，不挂载 `/var/run/docker.sock`，不开启 `privileged` 特权模式。

---

## 4 容器拓扑与边界

| 容器名 | 镜像（GHCR 版） | 宿主机端口 | 持久化卷 | 核心安全约束 |
| :--- | :--- | :--- | :--- | :--- |
| `ohp-postgres` | `postgres:18-alpine` | **无**（仅内部 `ohp-net:5432`） | `ohp-pgdata:/var/lib/postgresql` | 零对外端口，不暴露 5432 |
| `ohp-api` | `ghcr.io/zhuandiliba/one-host-pilot-api:latest` | `127.0.0.1:18090`（管理）<br>`0.0.0.0:19114`（纯探针） | `ohp-ssh:/etc/ohp/ssh`（源码版挂载 `/etc/ohp/ssh`） | `OHP_LOCAL_HOST_ID=none`、`cap_drop: [ALL]`、`no-new-privileges:true`、注入 `host.docker.internal:host-gateway` |
| `ohp-web` | `ghcr.io/zhuandiliba/one-host-pilot-web:latest` | `${OHP_WEB_PORT:-5173}:80` | 无（只读根文件系统 + tmpfs） | `read_only: true`、`no-new-privileges:true`，内置 Nginx 反代 `/api/` 与 `/install/` |
| `ohp-claude` | `ghcr.io/zhuandiliba/one-host-pilot-claude:latest` | **无**（仅内部 `ohp-net:18095`） | `ohp-claude-data:/home/claude/.claude` | `node:22-slim` + 官方 `@anthropic-ai/claude-code`、非 root `uid=1000`、`cap_drop: [ALL]`、**无 SSH 私钥、无 DB/管理密钥** |

### `:19114` 纯探针端口隔离原理

`ohp-api` 内部同时运行两个完全独立的 HTTP 路由树：

- **`127.0.0.1:18090`（完整管理面）**：承载所有面板 API、Web SSH WebSocket、Claude AI SSE 与 `POST /api/v1/mcp`，仅允许同机回环与 `ohp-web` 容器内网访问。
- **`0.0.0.0:19114`（纯探针分发与上报面）**：**仅挂载以下 4 个白名单端点**：
  1. `GET /api/v1/health`
  2. `POST /api/v1/probe/report`（独立校验每机 SHA-256 探针 Bearer 凭据）
  3. `GET /install/probe.sh`
  4. `GET /install/bin/{filename}`（容器镜像内置交叉编译的 `linux/amd64`、`linux/arm64` `ohp-probe` 与 `ohp-docker-ro-proxy` 二进制及 `sha256sums.txt`）

在 `:19114` 上访问任何管理、登录、主机操作、Web SSH、Claude 或 MCP 路径都会直接返回 `404`。

### `ohp-claude` 隔离通信原理

`ohp-claude` 容器内不保存数据库密码、`OHP_ADMIN_KEY`、`OHP_SECRET_KEY` 或主控 SSH 私钥：

1. `ohp-api` 与 `ohp-claude` 之间通过共享密钥 `OHP_CLAUDE_RUNNER_SECRET` 鉴权。
2. 每次用户发起对话轮次时，`ohp-api` 会动态签发一个**仅限当前运行周期有效**的 `X-OHP-Run-Token`，并将其作用域严格限制在 `POST /api/v1/mcp`（访问其他管理路由立即返回 `401`，本轮结束或取消后立即吊销）。
3. `ohp-claude` 启动官方 Claude Code CLI 子进程时还会主动清洗环境变量中的 `OHP_CLAUDE_RUNNER_SECRET`，子进程仅能通过受控 MCP 工具向 `ohp-api` 请求读/写操作。

---

## 环境变量速查表

以下是 `.env`（或源码版 `/etc/ohp/docker.env`）中常用的全部变量：

| 变量名 | 必填 | 默认值 | 说明 |
| :--- | :--- | :--- | :--- |
| `POSTGRES_USER` | 否 | `ohp` | PostgreSQL 用户名 |
| `POSTGRES_DB` | 否 | `ohp` | PostgreSQL 数据库名 |
| `POSTGRES_PASSWORD` | **是** | — | PostgreSQL 强随机密码（建议 `openssl rand -hex 24`） |
| `OHP_DATABASE_URL` | **是** | — | 连接串，容器内主机名固定为 `ohp-postgres` |
| `OHP_SECRET_KEY` | **是** | — | 64 位十六进制（32 字节）AES-256-GCM 静态加密密钥（`openssl rand -hex 32`），用于加密 DNS/Claude/宝塔等凭据 |
| `OHP_ADMIN_KEY` | **强烈建议** | 留空关闭鉴权 | 面板单一管理密钥；生产环境必须配置强密钥。修改后所有既有登录 Cookie 立即失效 |
| `OHP_CLAUDE_RUNNER_SECRET` | **是** | — | `ohp-api` 与 `ohp-claude` 内部共享鉴权密钥（`openssl rand -hex 32`） |
| `OHP_LOCAL_HOST_ID` | 否 | 容器版固定 `none` | 容器部署强制设为 `none`，禁用容器内本机直连执行 |
| `OHP_DEFAULT_PROBE_SERVER_URL` | 否 | `http://your-master-ip:19114` | 面板生成探针安装命令时预填的上报地址 |
| `OHP_CORS_ORIGINS` | 否 | `http://localhost:5173,http://127.0.0.1:5173` | 允许的浏览器来源列表，逗号分隔；配置域名反代后务必加入 `https://ops.example.com` |
| `OHP_WEB_PORT` | 否 | `5173` | `ohp-web` 宿主机监听端口 |
| `OHP_IMAGE_TAG` | 否 | `latest` | GHCR 镜像标签（仅 `docker-compose.ghcr.yml` 使用） |
| `OHP_ENV_FILE` | 否 | `.env`（GHCR）/ `/etc/ohp/docker.env`（源码） | Compose 加载的环境文件路径 |
| `OHP_SESSION_TTL_HOURS` | 否 | `168`（7 天） | 浏览器管理会话 Cookie 有效期（小时） |
| `OHP_STALE_THRESHOLD_SEC` | 否 | `120` | 样本无内容变更判定为 `stale` 的阈值（秒） |
| `OHP_DISCONNECT_THRESHOLD_SEC` | 否 | `180` | 探针失联判定为 `disconnected` 的阈值（秒） |
| `OHP_REPORT_INTERVAL_SEC` | 否 | `15` | 推荐探针上报周期（秒） |

---

## 生产 HTTPS 反向代理配置

生产环境强烈建议为面板套一层 HTTPS 反向代理（域名如 `ops.example.com`），并将 `.env` 中的 `OHP_CORS_ORIGINS` 更新为 `https://ops.example.com`。

::: warning 两条长连接必须关闭缓冲
OH Pilot 包含两类关键长连接，反向代理配置必须显式透传并关闭缓冲：
1. **Web SSH 交互终端**：`GET /api/v1/hosts/{id}/terminal/ws`（WebSocket 升级 + 长超时）
2. **Claude AI 流式输出**：`POST /api/v1/claude/sessions/{id}/messages`（SSE 禁用 `proxy_buffering` + 长超时）
:::

### 方案 A：Nginx 反向代理示例

```nginx
map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      close;
}

server {
    listen 443 ssl http2;
    server_name ops.example.com;

    ssl_certificate     /etc/letsencrypt/live/ops.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/ops.example.com/privkey.pem;

    client_max_body_size 16m;

    # 1. Web SSH 交互式终端（WebSocket 长连接）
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

    # 2. Claude AI SSE 实时流（严禁缓冲，支持长时间 Diff 审批等待）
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

    # 3. 常规页面与 API 代理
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
```

### 方案 B：Caddy 反向代理示例

Caddy 自动签发 Let's Encrypt 证书且原生支持 WebSocket，只需为反代增加 `flush_interval -1` 以保证 Claude SSE 与直播终端逐块即时输出：

```text
ops.example.com {
    reverse_proxy 127.0.0.1:5173 {
        flush_interval -1
    }
}
```

### 可选：为探针上报也启用 HTTPS

如果你希望远端探针走 TLS 上报，可以为 `probe.example.com` 单独反代至 `127.0.0.1:19114`（切勿反代到 `:18090`），并在 `.env` 中设置：

```dotenv
OHP_DEFAULT_PROBE_SERVER_URL=https://probe.example.com
```
