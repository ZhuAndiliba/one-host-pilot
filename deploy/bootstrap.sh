#!/usr/bin/env bash
set -euo pipefail

# One-Host Pilot (OH Pilot) 一键零克隆 Docker 部署脚本
# 用法示例：
#   curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/bootstrap.sh | bash
#   bash deploy/bootstrap.sh --dir /opt/one-host-pilot --port 5173 --probe-url http://203.0.113.10:19114

INSTALL_DIR="/opt/one-host-pilot"
WEB_PORT="5173"
PROBE_URL=""
IMAGE_TAG="latest"
USE_LOCAL=0
DRY_RUN=0
COMPOSE_RAW_URL="https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/docker/docker-compose.ghcr.yml"

usage() {
  cat <<'EOF'
One-Host Pilot (OH Pilot) 一键部署脚本

用法:
  bootstrap.sh [选项]

选项:
  --dir <path>        安装目录（默认: /opt/one-host-pilot）
  --port <port>       Web 面板宿主机端口（默认: 5173）
  --probe-url <url>   远端节点探针默认上报地址（默认: http://your-master-ip:19114）
  --tag <image-tag>   GHCR 镜像标签（默认: latest）
  --local             从本地仓库复制 deploy/docker/docker-compose.ghcr.yml，不访问 GitHub
  --dry-run           仅生成 docker-compose.yml 与 .env 并校验配置，不执行 pull/up
  -h, --help          显示此帮助信息
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --dir)
      [[ $# -ge 2 ]] || { echo "错误: --dir 需要参数" >&2; exit 1; }
      INSTALL_DIR="$2"
      shift 2
      ;;
    --port)
      [[ $# -ge 2 ]] || { echo "错误: --port 需要参数" >&2; exit 1; }
      WEB_PORT="$2"
      shift 2
      ;;
    --probe-url)
      [[ $# -ge 2 ]] || { echo "错误: --probe-url 需要参数" >&2; exit 1; }
      PROBE_URL="$2"
      shift 2
      ;;
    --tag)
      [[ $# -ge 2 ]] || { echo "错误: --tag 需要参数" >&2; exit 1; }
      IMAGE_TAG="$2"
      shift 2
      ;;
    --local)
      USE_LOCAL=1
      shift
      ;;
    --dry-run)
      DRY_RUN=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "错误: 未知参数: $1" >&2
      usage >&2
      exit 1
      ;;
  esac
done

if ! [[ "$WEB_PORT" =~ ^[0-9]+$ ]] || (( WEB_PORT < 1 || WEB_PORT > 65535 )); then
  echo "错误: --port 必须是 1-65535 的整数（当前: $WEB_PORT）" >&2
  exit 1
fi

rand_hex() {
  local bytes="$1"
  if command -v openssl >/dev/null 2>&1; then
    openssl rand -hex "$bytes"
  else
    od -An -tx1 -N "$bytes" /dev/urandom | tr -d ' \n'
  fi
}

check_docker() {
  if ! command -v docker >/dev/null 2>&1; then
    echo "错误: 未检测到 docker，请先安装 Docker Engine（https://docs.docker.com/engine/install/）" >&2
    exit 1
  fi
  if ! docker compose version >/dev/null 2>&1; then
    echo "错误: 未检测到 Docker Compose v2 插件（docker compose version 失败）" >&2
    exit 1
  fi
}

if [[ "$DRY_RUN" -eq 0 ]]; then
  check_docker
fi

echo "==> [1/4] 准备安装目录: ${INSTALL_DIR}"
mkdir -p "$INSTALL_DIR"

COMPOSE_DST="${INSTALL_DIR}/docker-compose.yml"
echo "==> [2/4] 获取 docker-compose.yml（GHCR 预构建镜像版）"
if [[ "$USE_LOCAL" -eq 1 ]]; then
  SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
  LOCAL_SRC=""
  if [[ -f "${SCRIPT_DIR}/docker/docker-compose.ghcr.yml" ]]; then
    LOCAL_SRC="${SCRIPT_DIR}/docker/docker-compose.ghcr.yml"
  elif [[ -f "./deploy/docker/docker-compose.ghcr.yml" ]]; then
    LOCAL_SRC="./deploy/docker/docker-compose.ghcr.yml"
  else
    echo "错误: --local 模式下未找到 deploy/docker/docker-compose.ghcr.yml" >&2
    exit 1
  fi
  cp "$LOCAL_SRC" "$COMPOSE_DST"
else
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL "$COMPOSE_RAW_URL" -o "$COMPOSE_DST"
  elif command -v wget >/dev/null 2>&1; then
    wget -qO "$COMPOSE_DST" "$COMPOSE_RAW_URL"
  else
    echo "错误: 需要 curl 或 wget 以下载 docker-compose.yml" >&2
    exit 1
  fi
fi

ENV_FILE="${INSTALL_DIR}/.env"
GENERATED_ADMIN_KEY=""
if [[ -f "$ENV_FILE" ]]; then
  echo "==> [3/4] 检测到已有 ${ENV_FILE}，保持原密钥与配置不变（绝不覆盖）"
  chmod 600 "$ENV_FILE" 2>/dev/null || true
else
  echo "==> [3/4] 生成随机安全密钥并写入 ${ENV_FILE}（权限 0600）"
  PG_PASS="$(rand_hex 24)"
  SECRET_KEY="$(rand_hex 32)"
  GENERATED_ADMIN_KEY="ohp_$(rand_hex 16)"
  RUNNER_SECRET="$(rand_hex 32)"
  EFFECTIVE_PROBE_URL="${PROBE_URL:-http://your-master-ip:19114}"

  (
    umask 077
    cat > "$ENV_FILE" <<EOF
# One-Host Pilot (OH Pilot) 环境配置（由 bootstrap.sh 自动生成，权限 0600，切勿泄露）

# 1. 容器内 PostgreSQL 18 凭据（仅内部 ohp-net，不对外暴露 5432）
POSTGRES_USER=ohp
POSTGRES_DB=ohp
POSTGRES_PASSWORD=${PG_PASS}

# 2. ohpd 数据库连接串
OHP_DATABASE_URL=postgres://ohp:${PG_PASS}@ohp-postgres:5432/ohp?sslmode=disable

# 3. 32 字节（64 位十六进制）AES-256-GCM 静态加密密钥
OHP_SECRET_KEY=${SECRET_KEY}

# 4. 面板单一管理密钥
OHP_ADMIN_KEY=${GENERATED_ADMIN_KEY}

# 5. 容器化控制面强制禁用本机直连执行，所有节点通过只读探针 + SSH 管控
OHP_LOCAL_HOST_ID=none

# 6. 远端节点探针默认上报地址（指向主控对外 19114 纯探针端口或 HTTPS 域名）
OHP_DEFAULT_PROBE_SERVER_URL=${EFFECTIVE_PROBE_URL}

# 7. 允许的浏览器来源、Web 端口与镜像标签
OHP_CORS_ORIGINS=http://localhost:${WEB_PORT},http://127.0.0.1:${WEB_PORT}
OHP_WEB_PORT=${WEB_PORT}
OHP_IMAGE_TAG=${IMAGE_TAG}
OHP_ENV_FILE=.env

# 8. ohp-api 与独立 ohp-claude 容器内部共享鉴权密钥
OHP_CLAUDE_RUNNER_SECRET=${RUNNER_SECRET}
EOF
  )
  chmod 600 "$ENV_FILE"
fi

if [[ "$DRY_RUN" -eq 1 ]]; then
  echo "==> [4/4] --dry-run 模式：校验 Compose 配置（不执行 pull/up）"
  if command -v docker >/dev/null 2>&1 && docker compose version >/dev/null 2>&1; then
    (cd "$INSTALL_DIR" && docker compose --env-file "$ENV_FILE" -f "$COMPOSE_DST" config --quiet)
    echo "    docker compose config 校验通过。"
  else
    echo "    已跳过 docker compose config（未检测到 docker compose）。"
  fi
  echo ""
  echo "Dry-run 完成：已生成 ${COMPOSE_DST} 与 ${ENV_FILE}"
  exit 0
fi

echo "==> [4/4] 拉取 GHCR 镜像并启动 4 容器控制面"
(
  cd "$INSTALL_DIR"
  docker compose --env-file "$ENV_FILE" -f "$COMPOSE_DST" pull
  docker compose --env-file "$ENV_FILE" -f "$COMPOSE_DST" up -d
)

echo ""
echo "=================================================================="
echo "  One-Host Pilot (OH Pilot) 启动完成"
echo "=================================================================="
echo "  安装目录   : ${INSTALL_DIR}"
echo "  Web 面板   : http://127.0.0.1:${WEB_PORT}（或 http://<主控IP>:${WEB_PORT}）"
echo "  纯探针端口 : http://<主控IP>:19114（仅接受探针上报与安装脚本下载）"
if [[ -n "$GENERATED_ADMIN_KEY" ]]; then
  echo "  初始管理密钥 (OHP_ADMIN_KEY，请妥善保存):"
  echo "    ${GENERATED_ADMIN_KEY}"
else
  echo "  管理密钥   : 继续沿用 ${ENV_FILE} 中已有的 OHP_ADMIN_KEY"
fi
echo ""
echo "  常用运维命令:"
echo "    cd ${INSTALL_DIR} && docker compose --env-file .env ps"
echo "    cd ${INSTALL_DIR} && docker compose --env-file .env logs -f ohp-api"
echo "=================================================================="
