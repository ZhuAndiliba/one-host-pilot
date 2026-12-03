# 快速开始

本指南提供三种部署方式，推荐使用 **方式一（一键脚本）** 或 **方式二（纯 GHCR 预构建镜像）**，无需克隆仓库，约 30 秒即可拉起完整的 4 容器控制面。

---

## 环境要求

| 项目 | 最低要求 / 建议 |
| :--- | :--- |
| **主控操作系统** | Linux（`x86_64` / `arm64`，推荐 Ubuntu 22.04+ 或 Debian 12+） |
| **容器运行时** | Docker Engine 24+ 与 Docker Compose v2（`docker compose version` 可用） |
| **硬件资源** | 最低 1 vCPU / 1 GB 内存；启用官方 Claude Code 容器推荐 2 GB+ 内存 |
| **端口规划** | Web 面板默认 `5173`（建议前置 HTTPS 反代）；纯探针上报端口 `19114`（需对被管机可达） |

---

## 方式一：一键脚本部署（推荐）

执行官方 `bootstrap.sh` 脚本即可自动完成全部初始化：

```bash
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/bootstrap.sh | bash
```

如需自定义安装目录、面板端口、探针上报地址或镜像标签，可通过 `bash -s --` 传参：

```bash
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/bootstrap.sh | bash -s -- \
  --dir /opt/one-host-pilot \
  --port 5173 \
  --probe-url http://203.0.113.10:19114 \
  --tag latest
```

### `bootstrap.sh` 支持的参数

| 参数 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `--dir <path>` | `/opt/one-host-pilot` | 安装目录，用于存放 `docker-compose.yml` 与 `.env` |
| `--port <port>` | `5173` | Web 面板宿主机暴露端口（`1–65535`） |
| `--probe-url <url>` | `http://your-master-ip:19114` | 远端节点默认探针上报地址（建议替换为真实公网/内网 IP 或 HTTPS 域名） |
| `--tag <image-tag>` | `latest` | GHCR 预构建镜像标签 |
| `--local` | 关闭 | 从本地仓库复制 `deploy/docker/docker-compose.ghcr.yml`，不访问 GitHub |
| `--dry-run` | 关闭 | 仅生成并校验 `docker-compose.yml` 与 `.env`，不执行 `pull` / `up` |

::: info 幂等与密钥保护
- 若目标目录已存在 `.env`，脚本会**原样保留既有密钥与配置，绝不覆盖**，可安全用于重复拉取更新。
- 首次运行时，脚本会自动以 `0600` 权限生成随机 `POSTGRES_PASSWORD`、`OHP_SECRET_KEY`、`OHP_ADMIN_KEY` 与 `OHP_CLAUDE_RUNNER_SECRET`，并在终端打印初始管理密钥，请妥善保存。
- 首次启动容器时，`ohp-api` 入口脚本会自动在命名卷 `ohp-ssh` 内生成主控专用 Ed25519 SSH 密钥（`/etc/ohp/ssh/ohp_ed25519`）与 `known_hosts`。
:::

---

## 方式二：纯 GHCR 镜像 3 步部署（免拉代码）

如果你偏好手动审阅 Compose 文件与环境变量，只需 3 步即可使用 GHCR 预构建镜像启动：

### 第 1 步：下载编排文件并创建目录

```bash
mkdir -p /opt/one-host-pilot && cd /opt/one-host-pilot

curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/docker/docker-compose.ghcr.yml \
  -o docker-compose.yml

curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/.env.docker.example \
  -o .env
chmod 600 .env
```

### 第 2 步：填入随机安全密钥

生成所需随机值后写入 `.env`（请确保 `OHP_DATABASE_URL` 中的密码与 `POSTGRES_PASSWORD` 一致）：

```bash
# 分别生成 4 组强随机值
echo "POSTGRES_PASSWORD=$(openssl rand -hex 24)"
echo "OHP_SECRET_KEY=$(openssl rand -hex 32)"
echo "OHP_ADMIN_KEY=ohp_$(openssl rand -hex 16)"
echo "OHP_CLAUDE_RUNNER_SECRET=$(openssl rand -hex 32)"
```

同时检查 `.env` 中的以下关键配置：

```dotenv
OHP_LOCAL_HOST_ID=none
OHP_DEFAULT_PROBE_SERVER_URL=http://203.0.113.10:19114
OHP_CORS_ORIGINS=http://localhost:5173,http://127.0.0.1:5173
OHP_WEB_PORT=5173
OHP_ENV_FILE=.env
```

::: warning 修改域名或公网 IP 访问时务必更新 CORS
若你通过 `https://ops.example.com` 或 `http://203.0.113.10:5173` 访问面板，请将对应来源加入 `OHP_CORS_ORIGINS`（多个来源以英文逗号分隔），否则浏览器会拦截跨域接口请求。
:::

### 第 3 步：拉取镜像并启动

```bash
docker compose --env-file .env pull
docker compose --env-file .env up -d
```

GHCR 预构建镜像清单：
- `ghcr.io/zhuandiliba/one-host-pilot-api:latest`
- `ghcr.io/zhuandiliba/one-host-pilot-web:latest`
- `ghcr.io/zhuandiliba/one-host-pilot-claude:latest`
- `postgres:18-alpine`（官方镜像）

---

## 方式三：源码本地构建

适用于二次开发或需要自行编译前后端与探针二进制的场景：

```bash
git clone https://github.com/ZhuAndiliba/one-host-pilot.git
cd one-host-pilot

# 1. 准备主控 SSH 目录（源码版 docker-compose.yml 挂载宿主机 /etc/ohp/ssh）
sudo mkdir -p /etc/ohp/ssh && sudo chmod 700 /etc/ohp/ssh

# 2. 创建并编辑环境文件（权限必须为 0600）
sudo cp .env.docker.example /etc/ohp/docker.env
sudo chmod 600 /etc/ohp/docker.env
sudo nano /etc/ohp/docker.env

# 3. 构建并启动 4 容器控制面
docker compose --env-file /etc/ohp/docker.env up -d --build
```

---

## 首次登录与健康自检清单

启动完成后，请依次执行以下 4 项检查，确认控制面与端口隔离均处于预期状态：

```bash
# 1. 确认 4 个容器均显示 Up (healthy)
docker compose --env-file .env ps

# 2. 校验内部管理面健康检查（返回 {"ok":true,...}）
curl -fsS http://127.0.0.1:18090/api/v1/health

# 3. 校验 :19114 纯探针端口严格隔离管理路由（必须输出 404）
curl -sS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:19114/api/v1/hosts

# 4. 校验 Web 前端容器健康检查（返回 ok）
curl -fsS http://127.0.0.1:5173/healthz
```

确认全部通过后：

1. 在浏览器打开 `http://your-master-ip:5173`（或已配置的 HTTPS 域名）。
2. 输入 `.env` 中设置的 `OHP_ADMIN_KEY` 完成登录（会话 Cookie 默认有效期 7 天）。
3. 进入左侧 **插件与设置** 查看主控状态与自动生成的 Ed25519 公钥。
4. 前往 [接入宿主机与远端节点](./onboarding-hosts.md) 接入你的第一台服务器。
