# Docker 架构与反向代理

OH Pilot 默认以 **4 个独立容器**运行在专属 Docker 网桥 `ohp-net` 中。所有容器都不挂载宿主机 `/var/run/docker.sock`，也不开启 `privileged` 特权模式。

---

## 为什么拆成 4 个容器

把前端、后端、数据库和 AI CLI 拆开，既方便独立升级，也把各层权限隔离开来：

| 容器名 | 镜像（GHCR 版） | 宿主机端口 | 持久化目录（相对挂载） | 职责与安全边界 |
| :--- | :--- | :--- | :--- | :--- |
| `ohp-postgres` | `postgres:18-alpine` | **无**（仅内网 `:5432`） | `./data/postgres:/var/lib/postgresql` | 存放主机元数据、探针快照、加密凭据与操作记录，不对外暴露数据库端口 |
| `ohp-api` | `ghcr.io/zhuandiliba/one-host-pilot-api:latest` | `127.0.0.1:18090`（本机管理）<br>`0.0.0.0:19114`（纯探针） | `./data/ssh:/etc/ohp/ssh`（`0700`） | Go 控制面主程序：接收探针上报、执行 SSH 运维与远程维护、分发探针包、`cap_drop: [ALL]`、注入 `host.docker.internal` |
| `ohp-web` | `ghcr.io/zhuandiliba/one-host-pilot-web:latest` | `${OHP_WEB_PORT:-19113}:80` | 无（只读根文件系统 + tmpfs） | 静态前端页面 + 内置 Nginx 代理 `/api/` 与 `/install/`，容器文件系统设为只读（与探针 `:19114` 相邻成对，且与本地开发 `:5173` 错开） |
| `ohp-claude` | `ghcr.io/zhuandiliba/one-host-pilot-claude:latest` | **无**（仅内网 `:18095`） | `./data/claude:/home/claude/.claude`（`1000:1000`） | 可选容器：非 root 运行官方 `@anthropic-ai/claude-code` CLI，**容器内没有任何数据库密码、管理密钥或 SSH 私钥** |

### 单目录数据布局（告别隐式命名卷）

无论是 `bootstrap.sh` 一键部署、手动下载 `docker-compose.ghcr.yml`，还是在克隆仓库根目录使用 `docker-compose.yml` 本地源码构建，所有持久化数据都统一收口在安装目录的 `./data/` 下：

```text
/opt/one-host-pilot/
├── docker-compose.yml
├── .env                     # 0600
└── data/
    ├── postgres/            # -> /var/lib/postgresql
    ├── ssh/                 # -> /etc/ohp/ssh (0700)
    └── claude/              # -> /home/claude/.claude (uid 1000:1000)
```

采用相对绑定挂载而不是 Docker 隐式命名卷，有两个直接收益：
- **防误删**：即使误执行 `docker compose down -v`，宿主机 `./data/` 中的数据库、SSH 私钥与会话数据也毫发无损。
- **易盘点与迁移**：配置、密钥和全部持久化状态都在同一个文件夹内；手动部署前只需执行一次 `mkdir -p data/postgres data/ssh data/claude && chmod 700 data/ssh && chown 1000:1000 data/claude` 即可确保权限就绪。

### 日常使用中最实用的三个设计亮点

1. **被管机直接从主控 `:19114` 拉取探针，完全不需要访问 GitHub**
   `ohp-api` 镜像已经内置交叉编译好的 `linux/amd64` 与 `linux/arm64` 版 `ohp-probe`、`ohp-docker-ro-proxy` 二进制文件和 `sha256sums.txt`。给新机器装探针时，安装脚本直接从你自己的主控下载并完成 SHA-256 校验，国内云服务器和纯内网机器不需要配任何代理。
2. **1 GB 低配主控机可跳过 `ohp-claude`，直接用 Go `direct-api` 模式**
   `ohp-claude` 仅在使用官方 Node.js 版 Claude Code CLI 引擎时需要。如果主控内存吃紧（如 512 MB–1 GB VPS），只启动前 3 个容器就能省下约 750 MB 镜像磁盘与 300–600 MB 峰值内存：
   ```bash
   cd /opt/one-host-pilot
   docker compose --env-file .env up -d ohp-postgres ohp-api ohp-web
   ```
   登录面板后，在 **插件与设置 → 系统设置 → Claude AI 与权限** 里将 AI 引擎选为 **直连 API（`direct-api`）**，依然可以使用 Anthropic / OpenAI / DeepSeek / Gemini / Qwen / 中转站 / 本地 Ollama 和全部内置运维与官方 API 工具。
3. **内置日志轮转、内存上限与历史采样自动清理**
   - 4 个容器均已内置 Docker `json-file` 日志轮转（`max-size: 10m`、`max-file: 3`，全栈日志封顶 120 MB），长期运行不会撑爆宿主机磁盘。
   - `ohp-claude` 默认限制容器内存 `768m` 且设置 `NODE_OPTIONS=--max-old-space-size=384`，防止 AI 复杂排查时峰值内存连坐影响数据库。
   - `ohp-api` 默认保留最近 **30 天** 的历史监控采样并每小时小批次自动清理（始终保留每台主机的最新快照，含断联主机）；也可在 **插件与设置 → 系统设置 → 版本与系统 → 数据保留与存储** 中直接查看数据库体积、修改保留天数或一键立即清理。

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
| `OHP_CORS_ORIGINS` | 否 | `http://localhost:19113,http://127.0.0.1:19113` | 允许访问面板的浏览器来源（英文逗号分隔，不带末尾 `/`）；启用公网 IP 或域名反代后务必加入 |
| `OHP_WEB_PORT` | 否 | `19113` | `ohp-web` 宿主机映射端口（与本地 `bun run dev` 的 `5173` 错开）；配置反代后可改为 `127.0.0.1:19113` 仅限本机访问 |
| `OHP_IMAGE_TAG` | 否 | `latest` | GHCR 预构建镜像标签（`docker-compose.ghcr.yml` 使用） |
| `OHP_ENV_FILE` | 否 | `.env` | Compose 读取的环境文件路径，GHCR 版与源码版默认均为 `.env` |
| `OHP_SESSION_TTL_HOURS` | 否 | `168`（7 天） | 浏览器管理登录 Cookie 有效期（小时） |
| `OHP_STALE_THRESHOLD_SEC` | 否 | `120` | 样本内容持续无更新标记为陈旧样本（`stale`）的阈值（秒） |
| `OHP_DISCONNECT_THRESHOLD_SEC` | 否 | `180` | 探针失联标记为断联（`disconnected`）的阈值（秒） |
| `OHP_REPORT_INTERVAL_SEC` | 否 | `15` | 推荐探针上报间隔（秒） |
| `OHP_METRIC_RETENTION_DAYS` | 否 | `30` | 历史监控采样默认保留天数（`0` 关闭自动清理，小盘机建议 `7`）；在面板「数据保留与存储」修改后以数据库配置为准 |
| `OHP_METRIC_PRUNE_INTERVAL` | 否 | `1h` | 后台分批清理过期历史采样的执行周期（支持 Go 时长如 `30m`/`1h`，也可用 `OHP_METRIC_PRUNE_INTERVAL_SEC` 指定秒数） |
| `OHP_CLAUDE_MEM_LIMIT` | 否 | `768m` | `ohp-claude` 容器内存上限，防止 AI CLI 峰值占用影响同机服务与数据库 |
| `OHP_CLAUDE_NODE_OPTIONS` | 否 | `--max-old-space-size=384` | 传递给 `ohp-claude` 容器内 Node.js 的堆上限参数 |

---

## 反向代理接入要点

无论你用 Nginx、Caddy、Traefik、宝塔、1Panel、NPM 还是 Tailscale Serve，按自己习惯配好 HTTPS 后，满足下面 4 点即可：

1. **上游端口与 `.env` 同步**
   - **Web 面板**：反代到 `127.0.0.1:19113`，并在 `.env` 中将 `OHP_WEB_PORT` 改为 `127.0.0.1:19113`（禁止公网直连明文端口），把访问域名加入 `OHP_CORS_ORIGINS=https://ops.example.com` 后执行 `docker compose --env-file .env up -d`。
   - **探针上报（可选套 HTTPS）**：只反代到 `127.0.0.1:19114`（切勿指向 `18090`），并同步更新 `.env` 的 `OHP_DEFAULT_PROBE_SERVER_URL`；全部节点均走 HTTPS 后可在防火墙关闭公网 `19114`。
2. **两条长连接路由关闭缓冲并拉长超时**

| 路由 | 协议 / 用途 | 反代必需配置 |
| :--- | :--- | :--- |
| `GET /api/v1/hosts/{id}/terminal/ws` | Web SSH（WebSocket） | 透传 `Upgrade` / `Connection` 升级头、关闭缓冲、读写超时建议 ≥ `3600s` |
| `POST /api/v1/claude/sessions/{id}/messages` | AI 流式响应（SSE） | **禁用响应缓冲**（如 Nginx `proxy_buffering off` / Caddy `flush_interval -1`）、读写超时建议 ≥ `3600s` |

3. **Cloudflare 小黄云（Proxy）100s 超时坑**：Cloudflare Free/Pro 代理会掐断超过 100 秒的空闲或长耗时 HTTP 连接，容易导致 Web SSH 空闲断线或 AI 耗时排查/等待审批时 `524` 断流。面板域名建议改为 **仅 DNS（灰云）**，或走 Tailscale / WireGuard 内网访问。
4. **验证**：打开 HTTPS 面板能正常登录、Web SSH 可交互、AI 回复能逐字流式输出即可。

<details>
<summary>参考片段（Nginx / Caddy 核心要点，按需展开）</summary>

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

</details>

---

## 下一步

- 反向代理配置妥当后，前往 [接入宿主机与远端节点](./onboarding-hosts.md) 接入你的服务器。
- 想配置定时自动备份、迁移新主控或排查常见问题？查看 [安全模型、备份与排错](./security-and-troubleshooting.md)。
