# 快速安装与首次登录

预计耗时 **约 3 分钟**。一行脚本即可在 Linux 服务器上拉起 **4 个轻量 Docker 容器**组成的完整控制面，免配运行环境、数据单目录收口；装完打开浏览器走完 4 步初始化引导即可开始纳管服务器。

---

## 第 1 步：确认最低环境要求

| 项目 | 最低要求与实测资源 |
| :--- | :--- |
| **主控系统与运行时** | Linux（`linux/amd64` 或 `linux/arm64`，推荐 Ubuntu 22.04+ / Debian 12+），已安装 Docker Engine 24+ 与 Docker Compose v2（确认 `docker compose version` 可用） |
| **主控硬件资源** | 推荐 **1–2 vCPU / 2 GB 内存**；1 GB 开 Swap 也可运行（512 MB 或无 AI 容器方案见 [FAQ Q6](./faq.md#q6-claude-oom)） |
| **被管探针与端口** | 被管端探针二进制约 **6 MB**、常驻内存约 **10–25 MB**（256 MB 小鸡无压力）；主控默认监听 Web 面板 `19113`、纯探针端口 `19114`（与本地开发 `5173` 错开） |

---

## 第 2 步：一行脚本安装控制面

官方 `deploy/bootstrap.sh` 会自动探测服务器 IPv4、初始化单目录数据布局（`./data/{postgres,ssh,claude}`）、生成权限为 `0600` 的随机密钥 `.env` 并启动 4 容器控制面；在 Linux + systemd 环境下还会询问是否顺手安装本机只读探针。

```bash
# 最简执行（默认安装到 /opt/one-host-pilot，Web 面板端口 19113，探针端口 19114）
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/bootstrap.sh | bash
```

实际部署到公网服务器时，建议顺手通过 `--probe-url` 指定主控公网 IP（或探针域名），后续添加主机时会自动预填正确地址：

```bash
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/bootstrap.sh | bash -s -- \
  --dir /opt/one-host-pilot \
  --port 19113 \
  --probe-url http://203.0.113.10:19114 \
  --tag latest
```

::: warning 安装后务必做两件事：保存初始密钥 & 放行公网访问来源
1. **保存初始 `OHP_ADMIN_KEY`**：脚本执行完毕后会在终端打印随机生成的 `OHP_ADMIN_KEY`，首次登录面板需要用到它（登录后可在引导页自定义修改）。
2. **放行公网访问来源**：用公网 IP 或域名访问时，把地址加进 `/opt/one-host-pilot/.env` 的 `OHP_CORS_ORIGINS`，执行 `cd /opt/one-host-pilot && docker compose --env-file .env up -d` 生效；详见 [FAQ Q1](./faq.md#q1-cors)。
:::

---

## 第 3 步：首次登录与 4 步初始化引导

浏览器打开 `http://<你的主控IP>:19113`（或已配好的 HTTPS 域名），输入初始 `OHP_ADMIN_KEY` 登录（登录会话默认保持 7 天）。全新部署会自动进入 **4 步初始化引导**，已有主机的升级实例会自动跳过。

![首次初始化引导页](/images/guide/onboarding.png)

1. **基础与安全配置（必填）**：核对数据库、主控 SSH 公钥与 AI 容器 3 项自检状态；确认主控探针上报地址；可顺手设置 8 位以上更好记的管理密码，加密存库。
2. **接入第一台主机（可稍后再接）**：若安装脚本已装好本机探针，此处会自动亮出在线卡片；也可直接生成**当前宿主机**或**远端 Linux 服务器**的一键安装命令，页面会自动轮询首次上线并支持顺手测通 SSH。
3. **按需启用扩展能力（可一键跳过）**：快速开关并按需配置 **域名与 DNS 巡检**、**宝塔面板联动** 或 **AI 运维助手**（可填入 Cloudflare / 阿里云 / 腾讯云 / DNSPod 账号或模型 API Key 并测通）。
4. **就绪总览并进入控制台**：核对探针地址与已上线主机数，点击 **完成初始化并进入控制台** 即可开始日常运维。

::: tip 后续随时可修改或重走引导
后续随时在 **插件与设置 → 系统设置** 修改默认探针地址、切换主题、轮换管理密钥、配置 AI 权限，或重新打开初始化引导（安全回访，不丢失既有主机与配置）。
:::

---

## 进阶参考与自检清单

::: details 查看默认安装目录、端口规划与 bootstrap.sh 全部参数

`bootstrap.sh` 内置多项防误操作保护：
- **自动探测服务器 IPv4**：未传 `--probe-url` 时自动探测当前主机公网或主网卡 IPv4 并填入 `OHP_DEFAULT_PROBE_SERVER_URL`（失败则安全回退 `http://your-master-ip:19114`）。
- **可选一键安装本机只读探针**：Linux + systemd 环境下默认交互询问 `[Y/n]`（可传 `--with-local-probe` 或 `--no-local-probe` 免交互；macOS / WSL / 非 systemd 或无 TTY 管道模式会自动优雅跳过）。
- **单目录持久化与旧卷保护**：数据全部收口在 `./data/`，误执行 `docker compose down -v` 也不会删库；重复执行绝不覆盖已有 `.env`；若检测到旧版命名卷 `one-host-pilot_ohp-pgdata` 且 `data/postgres` 为空会自动停机提醒迁移（有意全新安装可加 `--skip-legacy-check`）。
- **自动初始化主控 SSH 密钥**：`ohp-api` 首次启动时会自动在 `./data/ssh`（容器内 `/etc/ohp/ssh`）生成 Ed25519 密钥对（`ohp_ed25519` / `ohp_ed25519.pub`）与 `known_hosts`，无需手动执行 `ssh-keygen`。

#### 默认安装与端口配置速查

| 配置项 | 默认值 | 说明 / 修改方式 |
| :--- | :--- | :--- |
| **默认安装目录** | `/opt/one-host-pilot` | 可用 `--dir <路径>` 修改 |
| **默认数据目录** | `${INSTALL_DIR}/data/{postgres,ssh,claude}` | 脚本自动创建；`data/ssh` `0700`、`data/claude` `1000:1000` |
| **默认 Web 面板端口** | `19113` | `--port` / `OHP_WEB_PORT` 可改；与本地开发 `5173` 错开互不冲突 |
| **默认探针上报端口** | `19114` | 纯探针隔离端口，仅开放探针上报与安装脚本分发，不暴露管理接口 |
| **内部服务端口（不对外暴露）** | `ohp-api` `127.0.0.1:18090`、`ohp-claude` 容器内 `18095`、`ohp-postgres` 容器内 `5432` | 后两者 0 宿主机端口，仅在 `ohp-net` 内网通信 |
| **默认镜像标签** | `latest` | `--tag` / `OHP_IMAGE_TAG` 可改 |
| **默认配置文件** | `${INSTALL_DIR}/.env`（`0600`） | 已有绝不覆盖；首次自动生成 `POSTGRES_PASSWORD`、`OHP_SECRET_KEY`、`OHP_ADMIN_KEY` 与 `OHP_CLAUDE_RUNNER_SECRET` |
| **默认探针上报地址** | 自动探测公网/本机 IPv4（回退 `http://your-master-ip:19114`） | `OHP_DEFAULT_PROBE_SERVER_URL`，可用 `--probe-url` 预设或在引导页/系统设置覆盖 |
| **本机只读探针** | Linux + systemd 交互询问 `[Y/n]` | 可传 `--with-local-probe` / `--no-local-probe` 免交互 |

#### `bootstrap.sh` 全部可选参数

| 参数 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `--dir <path>` | `/opt/one-host-pilot` | 存放 `docker-compose.yml`、`.env` 与 `data/` 的安装目录 |
| `--port <port>` | `19113` | Web 面板宿主机监听端口 |
| `--probe-url <url>` | 自动探测 IPv4（回退 `http://your-master-ip:19114`） | 面板生成探针命令时默认预填的上报地址 |
| `--tag <image-tag>` | `latest` | GHCR 预构建镜像标签 |
| `--with-local-probe` | 交互询问 | Linux + systemd 环境下直接安装本机只读探针，不再提示 `[Y/n]` |
| `--no-local-probe` | 交互询问 | 跳过本机只读探针安装，不再提示 `[Y/n]` |
| `--dry-run` | 关闭 | 仅生成目录、配置并执行 `docker compose config` 校验，不执行 `pull` / `up` |
| `--local` | 关闭 | 从本地克隆仓库复制 Compose 文件，不访问 GitHub |
| `--skip-legacy-check` | 关闭 | 跳过旧版 Docker 命名卷检测（仅在有意全新安装时使用） |

#### 默认安装目录结构

```text
/opt/one-host-pilot/
├── docker-compose.yml
├── .env                     # 0600
└── data/
    ├── postgres/            # -> /var/lib/postgresql
    ├── ssh/                 # -> /etc/ohp/ssh (0700)
    └── claude/              # -> /home/claude/.claude (uid 1000:1000)
```

#### 脚本执行完成输出示例

```text
==> [1/5] 准备安装目录与数据目录: /opt/one-host-pilot
==> [2/5] 获取 docker-compose.yml（GHCR 预构建镜像版）
==> [3/5] 生成随机安全密钥并写入 /opt/one-host-pilot/.env（权限 0600）
==> [4/5] 拉取 GHCR 镜像并启动 4 容器控制面
==> [5/5] 等待控制面就绪并按需安装本机只读探针

==================================================================
  One-Host Pilot (OH Pilot) 启动完成
==================================================================
  安装目录   : /opt/one-host-pilot
  数据目录   : /opt/one-host-pilot/data/{postgres,ssh,claude}
  服务器 IP  : 203.0.113.10
  Web 面板   : http://203.0.113.10:19113（本机 http://127.0.0.1:19113）
  探针端口   : http://203.0.113.10:19114（仅接受探针上报与安装脚本分发）
  本机探针   : 已安装并运行（或按选择跳过，可在首次引导页一键安装）
  初始管理密钥 (OHP_ADMIN_KEY，请妥善保存):
    ohp_9a3f7c2e1b8d4065a1c2e3f4d5b6a708
    （首次登录后可在初始化引导页自定义修改）

  下一步:
    浏览器打开上述 Web 面板输入密钥，系统将自动进入首次初始化引导

  常用运维命令:
    cd /opt/one-host-pilot && docker compose --env-file .env ps
    cd /opt/one-host-pilot && docker compose --env-file .env logs -f ohp-api
==================================================================
```

:::

::: details 不想用一键脚本？手动部署与完整 .env 模板

按下面 3 步手工创建目录、准备密钥并启动：

```bash
# 1. 创建安装与数据目录（设置 SSH 0700 及 ohp-claude uid=1000 属主）并下载 GHCR 编排文件
mkdir -p /opt/one-host-pilot && cd /opt/one-host-pilot
mkdir -p data/postgres data/ssh data/claude && chmod 700 data/ssh && chown 1000:1000 data/claude
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/docker/docker-compose.ghcr.yml -o docker-compose.yml

# 2. 生成随机密钥（复制输出填入下面的 .env）
echo "POSTGRES_PASSWORD=$(openssl rand -hex 24)"
echo "OHP_SECRET_KEY=$(openssl rand -hex 32)"
echo "OHP_ADMIN_KEY=ohp_$(openssl rand -hex 16)"
echo "OHP_CLAUDE_RUNNER_SECRET=$(openssl rand -hex 32)"
```

新建 `/opt/one-host-pilot/.env` 并填入以下完整模板：

```dotenv
# 1. 容器内 PostgreSQL 18 账号（仅内部 ohp-net 可达，不暴露 5432）
POSTGRES_USER=ohp
POSTGRES_DB=ohp
POSTGRES_PASSWORD=replace_with_48_hex_db_password

# 2. 后端数据库连接串
# 注意：这里的密码必须与上面的 POSTGRES_PASSWORD 完全一致！主机名固定为 ohp-postgres
OHP_DATABASE_URL=postgres://ohp:replace_with_48_hex_db_password@ohp-postgres:5432/ohp?sslmode=disable

# 3. 32 字节（64 位十六进制）静态加密密钥，用于加密 DNS / AI / 宝塔凭据
OHP_SECRET_KEY=replace_with_64_hex_secret_key

# 4. 面板登录管理密钥（留空会关闭登录鉴权，生产环境务必设置强随机值）
OHP_ADMIN_KEY=ohp_replace_with_32_hex_admin_key

# 5. 被管节点探针默认上报地址（指向主控对外 19114 端口，或探针专属 HTTPS 域名）
OHP_DEFAULT_PROBE_SERVER_URL=http://203.0.113.10:19114

# 6. 允许访问的浏览器来源（英文逗号分隔，末尾不要加斜杠）
# 关键：用公网 IP 或域名访问面板时，必须把对应访问地址加进来，否则登录和 API 会报跨域失败！
OHP_CORS_ORIGINS=http://localhost:19113,http://127.0.0.1:19113,http://203.0.113.10:19113,https://ops.example.com

# 7. Web 面板宿主机端口与镜像标签
OHP_WEB_PORT=19113
OHP_IMAGE_TAG=latest
OHP_ENV_FILE=.env

# 8. ohp-api 与 ohp-claude 容器内部共享鉴权密钥
OHP_CLAUDE_RUNNER_SECRET=replace_with_64_hex_runner_secret
```

设置文件权限后拉取镜像并启动：

```bash
chmod 600 .env
docker compose --env-file .env pull
docker compose --env-file .env up -d
```

若想从克隆的本地源码自行构建镜像，在仓库根目录准备目录与 `.env` 后执行：

```bash
mkdir -p data/postgres data/ssh data/claude && chmod 700 data/ssh && chown 1000:1000 data/claude
cp .env.docker.example .env && chmod 600 .env
# 编辑 .env 填入随机密钥与 OHP_CORS_ORIGINS 后启动：
docker compose --env-file .env up -d --build
```

:::

::: details 云服务器安全组与防火墙放行清单

按是否使用 HTTPS 反向代理，在主控机防火墙（以 UFW 为例）及云厂商安全组按需放行：

```bash
# 1. 必开：纯探针端口 19114（供远端被管机下载安装脚本与上报指标）
sudo ufw allow 19114/tcp comment "OH Pilot probe ingest"

# 2. 临时测试直连面板时可放行 19113；配好 HTTPS 反代后建议立即删除此规则
sudo ufw allow 19113/tcp comment "OH Pilot web UI (temp)"

# 若已配置 Nginx / Caddy HTTPS 反代（443 端口），建议关闭公网 19113 并把容器绑定到 127.0.0.1:19113
# sudo ufw delete allow 19113/tcp
# sudo ufw allow 443/tcp comment "HTTPS reverse proxy"
```

- **切勿对外放行** `5432`（PostgreSQL）、`18090`（后端管理端口）与 `18095`（Claude Runner）。
- 使用阿里云、腾讯云、AWS 或甲骨文云等带外部安全组的服务器时，请在云控制台同步放行入站 TCP `19114`（以及面板端口 `443` 或临时 `19113`）。
- 生产环境建议尽快前置 HTTPS 反代并锁定 `19113` 到本机，详见 [HTTPS 反向代理与环境变量](./docker-architecture.md)；如果忘记自定义过的管理密钥，请查看 [常见问题（FAQ）Q7](./faq.md#q7-reset-admin-key)。

:::

::: details 部署后如何自检服务健康状态（/api/v1/health）

执行以下 3 条命令，确认 4 容器健康、数据库连接正常以及 `19114` 探针端口隔离生效：

```bash
# 1. 确认 4 个容器均为 healthy
cd /opt/one-host-pilot && docker compose --env-file .env ps
```

预期输出：

```text
NAME           IMAGE                                                  STATUS
ohp-api        ghcr.io/zhuandiliba/one-host-pilot-api:latest          Up 42 seconds (healthy)
ohp-claude     ghcr.io/zhuandiliba/one-host-pilot-claude:latest       Up 48 seconds (healthy)
ohp-postgres   postgres:18-alpine                                     Up 52 seconds (healthy)
ohp-web        ghcr.io/zhuandiliba/one-host-pilot-web:latest          Up 38 seconds (healthy)
```

```bash
# 2. 通过 Web 面板端口检查控制面与数据库健康状态（源码开发模式改为 :5173）
curl -fsS http://127.0.0.1:19113/api/v1/health
```

预期返回 JSON（`status` 和 `dbStatus` 均为 `ok`）：

```json
{"status":"ok","version":"0.5.0","serverTime":"2026-04-12T08:15:30Z","dbStatus":"ok"}
```

```bash
# 3. 确认 19114 纯探针端口不暴露任何管理接口（预期输出 404）
curl -sS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:19114/api/v1/hosts
# 预期输出：404
```

:::

---

## 下一步

- 控制面就绪后，前往 [接入第一台服务器](./onboarding-hosts.md)，2 分钟完成探针上线、SSH 授权与一键服务发现。
- 如果你想在不依赖 Docker 的环境下直接运行 Go 后端与 Bun/Vite 前端进行源码开发，请查看 [源码运行与外部 MCP 接入](./development-and-mcp.md)。
