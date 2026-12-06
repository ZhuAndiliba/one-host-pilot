#!/usr/bin/env bash
set -euo pipefail

# One-Host Pilot (OH Pilot) 一键零克隆 Docker 部署脚本
# 用法示例：
#   curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/bootstrap.sh | bash
#   bash deploy/bootstrap.sh --dir /opt/one-host-pilot --port 19113 --probe-url http://203.0.113.10:19114

INSTALL_DIR="/opt/one-host-pilot"
WEB_PORT="19113"
PROBE_URL=""
IMAGE_TAG="latest"
USE_LOCAL=0
DRY_RUN=0
SKIP_LEGACY_CHECK=0
LOCAL_PROBE_MODE="ask" # ask | yes | no
COMPOSE_RAW_URL="https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/docker/docker-compose.ghcr.yml"

usage() {
  cat <<'EOF'
One-Host Pilot (OH Pilot) 一键部署脚本

用法:
  bootstrap.sh [选项]

选项:
  --dir <path>         安装目录（默认: /opt/one-host-pilot）
  --port <port>        Web 面板宿主机端口（默认: 19113）
  --probe-url <url>    远端节点探针默认上报地址（默认自动探测本机 IPv4，兜底 http://your-master-ip:19114）
  --tag <image-tag>    GHCR 镜像标签（默认: latest）
  --with-local-probe   在 Linux + systemd 宿主机上直接安装本机只读探针（不交互询问）
  --no-local-probe     跳过本机只读探针安装（不交互询问）
  --local              从本地仓库复制 deploy/docker/docker-compose.ghcr.yml，不访问 GitHub
  --dry-run            仅生成目录、docker-compose.yml 与 .env 并校验配置，不执行 pull/up
  --skip-legacy-check  跳过旧版 Docker 命名卷检测（仅在有意执行全新安装时使用）
  -h, --help           显示此帮助信息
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
    --with-local-probe)
      LOCAL_PROBE_MODE="yes"
      shift
      ;;
    --no-local-probe)
      LOCAL_PROBE_MODE="no"
      shift
      ;;
    --local)
      USE_LOCAL=1
      shift
      ;;
    --dry-run)
      DRY_RUN=1
      shift
      ;;
    --skip-legacy-check)
      SKIP_LEGACY_CHECK=1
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

is_valid_ipv4() {
  local ip="${1:-}"
  if ! [[ "$ip" =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}$ ]]; then
    return 1
  fi
  local IFS='.'
  local o1 o2 o3 o4
  read -r o1 o2 o3 o4 <<< "$ip"
  if (( o1 > 255 || o2 > 255 || o3 > 255 || o4 > 255 )); then
    return 1
  fi
  # Exclude loopback and unspecified addresses.
  if (( o1 == 0 || o1 == 127 )); then
    return 1
  fi
  return 0
}

detect_host_ip() {
  local candidate=""
  if command -v curl >/dev/null 2>&1; then
    for url in "https://api.ipify.org" "https://ifconfig.me/ip"; do
      candidate="$(curl -fsS --max-time 2 "$url" 2>/dev/null | tr -d ' \r\n' || true)"
      if is_valid_ipv4 "$candidate"; then
        printf '%s' "$candidate"
        return 0
      fi
    done
  fi
  if command -v ip >/dev/null 2>&1; then
    candidate="$(ip -4 route get 1.1.1.1 2>/dev/null | awk '{for(i=1;i<=NF;i++) if($i=="src") {print $(i+1); exit}}' || true)"
    if is_valid_ipv4 "$candidate"; then
      printf '%s' "$candidate"
      return 0
    fi
  fi
  if command -v hostname >/dev/null 2>&1; then
    for candidate in $(hostname -I 2>/dev/null || true); do
      if is_valid_ipv4 "$candidate"; then
        printf '%s' "$candidate"
        return 0
      fi
    done
  fi
  return 0
}

json_escape_str() {
  printf '%s' "${1:-}" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g' | tr -d '\r\n'
}

json_get_str() {
  local json="$1" key="$2"
  printf '%s' "$json" | sed -nE "s/.*\"${key}\"[[:space:]]*:[[:space:]]*\"([^\"]*)\".*/\1/p" | head -n1
}

read_env_value() {
  local file="$1" key="$2"
  grep -E "^${key}=" "$file" 2>/dev/null | head -n1 | cut -d= -f2- | tr -d '\r' || true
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
  if [[ "$SKIP_LEGACY_CHECK" -eq 0 ]] \
    && docker volume inspect one-host-pilot_ohp-pgdata >/dev/null 2>&1 \
    && [[ -z "$(ls -A "${INSTALL_DIR}/data/postgres" 2>/dev/null)" ]]; then
    cat >&2 <<EOF
错误: 检测到旧版 Docker 命名卷 one-host-pilot_ohp-pgdata，但本地数据目录 ${INSTALL_DIR}/data/postgres 为空！
为防止意外覆盖 docker-compose.yml 并启动空数据库，已中止安装。

请先按以下步骤无损迁移旧卷数据，再重新运行本脚本：
  1. 停止当前容器：
     cd "${INSTALL_DIR}" && docker compose stop
  2. 创建本地数据目录并保留权限复制旧卷内容：
     mkdir -p "${INSTALL_DIR}/data/postgres" "${INSTALL_DIR}/data/ssh" "${INSTALL_DIR}/data/claude"
     cp -a /var/lib/docker/volumes/one-host-pilot_ohp-pgdata/_data/. "${INSTALL_DIR}/data/postgres/"
     cp -a /var/lib/docker/volumes/one-host-pilot_ohp-ssh/_data/. "${INSTALL_DIR}/data/ssh/"
     cp -a /var/lib/docker/volumes/one-host-pilot_ohp-claude-data/_data/. "${INSTALL_DIR}/data/claude/"
     chmod 700 "${INSTALL_DIR}/data/ssh" && chown 1000:1000 "${INSTALL_DIR}/data/claude"
  3. 重新运行 bootstrap.sh 启动。

若你明确希望忽略旧卷并执行全新空库安装，可追加 --skip-legacy-check 参数。
EOF
    exit 1
  fi
fi

DETECTED_IP="$(detect_host_ip || true)"
DISPLAY_IP="${DETECTED_IP:-<主控IP>}"

echo "==> [1/5] 准备安装目录与本地数据目录: ${INSTALL_DIR}/data/{postgres,ssh,claude}"
mkdir -p "${INSTALL_DIR}/data/postgres" "${INSTALL_DIR}/data/ssh" "${INSTALL_DIR}/data/claude"
chmod 700 "${INSTALL_DIR}/data/ssh"
if [[ "$(id -u)" -eq 0 ]]; then
  chown 1000:1000 "${INSTALL_DIR}/data/claude"
  chmod 755 "${INSTALL_DIR}/data/claude"
elif [[ "$(id -u)" -eq 1000 ]]; then
  chmod 755 "${INSTALL_DIR}/data/claude"
else
  echo "提示: 当前非 root 且 UID=$(id -u) != 1000；若 ohp-claude 提示权限不足，请执行：" >&2
  echo "      sudo chown -R 1000:1000 \"${INSTALL_DIR}/data/claude\"" >&2
fi

COMPOSE_DST="${INSTALL_DIR}/docker-compose.yml"
echo "==> [2/5] 获取 docker-compose.yml（GHCR 预构建镜像版）"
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
  echo "==> [3/5] 检测到已有 ${ENV_FILE}，保持原密钥与配置不变（绝不覆盖）"
  chmod 600 "$ENV_FILE" 2>/dev/null || true
else
  echo "==> [3/5] 生成随机安全密钥并写入 ${ENV_FILE}（权限 0600）"
  PG_PASS="$(rand_hex 24)"
  SECRET_KEY="$(rand_hex 32)"
  GENERATED_ADMIN_KEY="ohp_$(rand_hex 16)"
  RUNNER_SECRET="$(rand_hex 32)"
  if [[ -n "$PROBE_URL" ]]; then
    EFFECTIVE_PROBE_URL="$PROBE_URL"
  elif [[ -n "$DETECTED_IP" ]]; then
    EFFECTIVE_PROBE_URL="http://${DETECTED_IP}:19114"
  else
    EFFECTIVE_PROBE_URL="http://your-master-ip:19114"
  fi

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
  echo "==> [4/5] --dry-run 模式：校验 Compose 配置（不执行 pull/up 与本机探针安装）"
  if command -v docker >/dev/null 2>&1 && docker compose version >/dev/null 2>&1; then
    (cd "$INSTALL_DIR" && docker compose --env-file "$ENV_FILE" -f "$COMPOSE_DST" config --quiet)
    echo "    docker compose config 校验通过。"
  else
    echo "    已跳过 docker compose config（未检测到 docker compose）。"
  fi
  echo ""
  echo "Dry-run 完成：已生成 ${COMPOSE_DST}、${ENV_FILE} 与 ${INSTALL_DIR}/data/{postgres,ssh,claude}"
  exit 0
fi

echo "==> [4/5] 拉取 GHCR 镜像并启动 4 容器控制面"
(
  cd "$INSTALL_DIR"
  docker compose --env-file "$ENV_FILE" -f "$COMPOSE_DST" pull
  docker compose --env-file "$ENV_FILE" -f "$COMPOSE_DST" up -d
)

wait_for_api_health() {
  local i
  for i in $(seq 1 30); do
    if command -v curl >/dev/null 2>&1 && curl -fsS --max-time 2 "http://127.0.0.1:18090/api/v1/health" >/dev/null 2>&1; then
      return 0
    fi
    sleep 1
  done
  return 1
}

install_local_readonly_probe() {
  local admin_key hosts_resp reg_payload reg_resp reg_host_id reg_cred_id reg_token
  local raw_host safe_host host_id host_name probe_script
  local sudo_cmd=()

  if [[ "$(id -u)" -ne 0 ]]; then
    if command -v sudo >/dev/null 2>&1; then
      sudo_cmd=(sudo)
    else
      echo "警告: 安装 systemd 只读探针需要 root 或 sudo 权限，已跳过。" >&2
      LOCAL_PROBE_STATUS="未安装（需要 root 或 sudo 权限；可在首次引导页手动一键安装）"
      return 0
    fi
  fi

  if ! command -v curl >/dev/null 2>&1; then
    echo "警告: 缺少 curl，跳过本机只读探针安装。" >&2
    LOCAL_PROBE_STATUS="安装未完成（缺少 curl；可在首次引导页手动一键安装）"
    return 0
  fi

  if systemctl is-active --quiet ohp-probe 2>/dev/null; then
    echo "    检测到本机 ohp-probe.service 已在运行，保留现有本机探针配置。"
    LOCAL_PROBE_STATUS="已运行（保留现有本机探针）"
    return 0
  fi

  admin_key="$(read_env_value "$ENV_FILE" "OHP_ADMIN_KEY")"

  local auth_args=()
  if [[ -n "$admin_key" ]]; then
    auth_args=(-H "X-OHP-Admin-Key: ${admin_key}")
  fi

  hosts_resp="$(curl -fsS --max-time 5 "${auth_args[@]}" "http://127.0.0.1:18090/api/v1/hosts" 2>/dev/null || true)"
  if [[ -z "$hosts_resp" ]]; then
    echo "警告: 无法通过当前 .env 密钥访问控制面主机列表（若已在面板自定义修改密钥，请在首次引导页安装本机探针）。" >&2
    LOCAL_PROBE_STATUS="安装未完成（可在首次引导页手动一键安装）"
    return 0
  fi

  if printf '%s' "$hosts_resp" | grep -q '"id"[[:space:]]*:'; then
    echo "    检测到控制面已有接入主机，跳过自动重复注册。"
    LOCAL_PROBE_STATUS="已跳过（控制面已有接入主机，避免重复注册）"
    return 0
  fi

  raw_host="$(hostname -s 2>/dev/null || hostname 2>/dev/null || echo 'master')"
  safe_host="$(printf '%s' "$raw_host" | tr '[:upper:]' '[:lower:]' | sed -E 's/[^a-z0-9-]+/-/g; s/^-+//; s/-+$//' | cut -c1-40)"
  [[ -n "$safe_host" ]] || safe_host="local-master"
  host_id="host-${safe_host}"
  host_name="主控宿主机 (${raw_host})"

  reg_payload="$(printf '{"id":"%s","name":"%s","hostname":"%s","ip":"%s","role":"主控宿主机","actor":"bootstrap"}' \
    "$(json_escape_str "$host_id")" \
    "$(json_escape_str "$host_name")" \
    "$(json_escape_str "$raw_host")" \
    "$(json_escape_str "$DETECTED_IP")")"

  reg_resp="$(curl -fsS --max-time 10 -X POST \
    -H "Content-Type: application/json" \
    "${auth_args[@]}" \
    -d "$reg_payload" \
    "http://127.0.0.1:18090/api/v1/hosts/register" 2>/dev/null || true)"

  reg_host_id="$(json_get_str "$reg_resp" "hostId")"
  reg_cred_id="$(json_get_str "$reg_resp" "credentialId")"
  reg_token="$(json_get_str "$reg_resp" "token")"

  if [[ -z "$reg_host_id" || -z "$reg_cred_id" || -z "$reg_token" ]]; then
    echo "警告: 自动注册本机宿主机失败，跳过本机探针安装（不影响控制面运行）。" >&2
    LOCAL_PROBE_STATUS="安装未完成（可在首次引导页手动一键安装）"
    return 0
  fi

  probe_script="$(mktemp /tmp/ohp-install-probe.XXXXXX.sh)"
  if ! curl -fsS --max-time 15 "http://127.0.0.1:19114/install/probe.sh" -o "$probe_script" 2>/dev/null; then
    rm -f "$probe_script"
    echo "警告: 下载 http://127.0.0.1:19114/install/probe.sh 失败。" >&2
    LOCAL_PROBE_STATUS="安装未完成（可在首次引导页手动一键安装）"
    return 0
  fi

  if "${sudo_cmd[@]}" bash "$probe_script" \
      --server "http://127.0.0.1:19114" \
      --host-id "$reg_host_id" \
      --cred-id "$reg_cred_id" \
      --token "$reg_token"; then
    rm -f "$probe_script"
    LOCAL_PROBE_STATUS="已安装并启动（${reg_host_id}，仅只读上报，未修改 SSH 密钥）"
  else
    rm -f "$probe_script"
    echo "警告: 本机只读探针安装脚本返回非零退出码（不影响控制面运行）。" >&2
    LOCAL_PROBE_STATUS="安装未完成（可在首次引导页手动一键安装）"
  fi
}

echo "==> [5/5] 等待控制面就绪并检查本机只读探针"
LOCAL_PROBE_STATUS="已跳过"
API_READY=0
if wait_for_api_health; then
  API_READY=1
  echo "    ohp-api 健康检查通过（http://127.0.0.1:18090/api/v1/health）。"
else
  echo "警告: 等待 30s 后 ohp-api 尚未就绪，跳过本机探针安装（请稍后检查 docker compose logs ohp-api）。" >&2
  LOCAL_PROBE_STATUS="已跳过（控制面尚未在 30s 内就绪；就绪后可在首次引导页安装）"
fi

if [[ "$API_READY" -eq 1 ]]; then
  if [[ "$(uname -s)" != "Linux" ]] || [[ ! -d /run/systemd/system ]] || ! command -v systemctl >/dev/null 2>&1; then
    echo "    当前环境非 Linux systemd（如 macOS / WSL / 容器），已自动跳过本机只读探针安装。"
    LOCAL_PROBE_STATUS="已跳过（当前环境非 Linux systemd）"
  elif [[ "$LOCAL_PROBE_MODE" == "no" ]]; then
    LOCAL_PROBE_STATUS="已跳过（--no-local-probe；可在首次引导页随时安装）"
  elif [[ "$LOCAL_PROBE_MODE" == "yes" ]]; then
    install_local_readonly_probe || LOCAL_PROBE_STATUS="安装未完成（可在首次引导页手动一键安装）"
  else
    # Interactive default ("ask")
    if [[ -r /dev/tty && -w /dev/tty ]]; then
      printf '是否同时安装本机只读探针（用于监控当前宿主机）？[Y/n] ' >/dev/tty
      IFS= read -r PROBE_ANS </dev/tty || PROBE_ANS="n"
      case "${PROBE_ANS:-Y}" in
        y|Y|yes|YES)
          install_local_readonly_probe || LOCAL_PROBE_STATUS="安装未完成（可在首次引导页手动一键安装）"
          ;;
        *)
          LOCAL_PROBE_STATUS="已跳过（可在首次引导页随时一键安装）"
          ;;
      esac
    else
      echo "    检测到非交互终端，已跳过本机只读探针安装（可附加 --with-local-probe 自动安装）。"
      LOCAL_PROBE_STATUS="已跳过（非交互终端；可加 --with-local-probe 或在首次引导页安装）"
    fi
  fi
fi

echo ""
echo "=================================================================="
echo "  One-Host Pilot (OH Pilot) 部署完成"
echo "=================================================================="
echo "  安装目录   : ${INSTALL_DIR}"
echo "  数据目录   : ${INSTALL_DIR}/data/{postgres,ssh,claude}"
echo "  服务器 IP  : ${DISPLAY_IP}"
echo "  Web 面板   : http://${DISPLAY_IP}:${WEB_PORT}（本机: http://127.0.0.1:${WEB_PORT}）"
echo "  探针端口   : http://${DISPLAY_IP}:19114（仅接受探针上报与安装脚本分发）"
echo "  本机探针   : ${LOCAL_PROBE_STATUS}"
if [[ -n "$GENERATED_ADMIN_KEY" ]]; then
  echo "  初始管理密钥 (OHP_ADMIN_KEY，请妥善保存):"
  echo "    ${GENERATED_ADMIN_KEY}"
  echo "    提示：首次登录后可在初始化引导页自定义修改此密钥。"
else
  echo "  管理密钥   : 继续沿用已有密钥（若已在面板自定义修改，以数据库内密钥为准）"
fi
echo ""
echo "  下一步:"
echo "    浏览器打开上述 Web 面板并输入管理密钥，系统将自动进入首次初始化引导。"
echo ""
echo "  常用运维命令:"
echo "    cd ${INSTALL_DIR} && docker compose --env-file .env ps"
echo "    cd ${INSTALL_DIR} && docker compose --env-file .env logs -f ohp-api"
echo "=================================================================="
