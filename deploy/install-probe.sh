#!/usr/bin/env bash
# One-Host Pilot (OH Pilot) — Master-Direct Read-Only Probe Installer
#
# Fresh install:
#   curl -fsSL "<server>/install/probe.sh" | sudo bash -s -- \
#     --server "https://ohp.example.com" \
#     --host-id "my-node-01" \
#     --cred-id "cred_xxxx" \
#     --token "<one-time-token>" \
#     [--interval 15s] [--no-docker-ro] [--insecure] \
#     [--ssh-pubkey "ssh-ed25519 AAAA... ohp-master"] [--ssh-user root]
#
# Idempotent upgrade / server URL update on an existing probe host (preserves credentials in /etc/ohp/probe.env):
#   curl -fsSL "<server>/install/probe.sh" | sudo bash -s -- \
#     --upgrade-only [--server "http://127.0.0.1:19114"] [--interval 15s] \
#     [--ssh-pubkey "ssh-ed25519 AAAA... ohp-master"] [--ssh-user root]
#
# Security guarantees:
#   - Outbound-only telemetry probe (ZERO listening TCP/UDP ports).
#   - Runs as dedicated non-root user `ohp-probe` with systemd hardening
#     (NoNewPrivileges=true, ProtectSystem=strict, ReadOnlyPaths=/, empty capabilities).
#   - Optional read-only Docker Unix socket proxy (/run/ohp/docker-ro.sock) allows
#     strictly GET metadata/stats only; `ohp-probe` is NEVER added to the `docker` group.
#   - Never prints or logs the probe bearer token.
#   - Strictly opt-in SSH public key authorization: when --ssh-pubkey is omitted,
#     ~/.ssh/authorized_keys is NEVER modified; sshd_config is NEVER modified.

set -euo pipefail

PROBE_ENV_PATH="/etc/ohp/probe.env"
SERVER=""
HOST_ID=""
CRED_ID=""
TOKEN=""
INTERVAL=""
SSH_PUBKEY=""
SSH_USER="root"
SSH_PUBKEY_CLEAN=""
SSH_PUBKEY_TYPE=""
SSH_PUBKEY_BLOB=""
SSH_HOME=""
SSH_GID=""
SSH_PUBKEY_STATUS=""
UPGRADE_ONLY=0
NO_DOCKER_RO=0
INSECURE=0
TMP_DIR=""
SUMS_FILE=""
HAS_SUMS=0
CURL_ARGS=()

usage() {
  cat <<'EOF'
One-Host Pilot (OH Pilot) Read-Only Probe Installer

Usage (fresh install):
  install-probe.sh --server <URL> --host-id <ID> --cred-id <CRED_ID> --token <TOKEN> [options]

Usage (upgrade existing node preserving /etc/ohp/probe.env credentials):
  install-probe.sh --upgrade-only [--server <URL>] [--interval <DUR>] [--no-docker-ro] [--insecure] [--ssh-pubkey <PUBKEY>] [--ssh-user <USER>]

Required flags (for fresh install):
  --server <URL>         Control-plane base URL (e.g. https://ohp.example.com or http://127.0.0.1:19114)
  --host-id <ID>         Registered host ID
  --cred-id <CRED_ID>    Per-host probe credential ID
  --token <TOKEN>        Per-host probe bearer token

Optional flags:
  --upgrade-only         Preserve omitted fields (host-id/cred-id/token/server/interval) from /etc/ohp/probe.env
  --interval <DUR>       Reporting interval (default: 15s, or existing value in --upgrade-only mode)
  --no-docker-ro         Skip installing ohp-docker-ro-proxy even if Docker is present
  --insecure             Pass -k to curl for self-signed HTTPS certificates
  --ssh-pubkey <PUBKEY>  Optional single-line OpenSSH public key to append idempotently to ~/.ssh/authorized_keys (omitted = never touch authorized_keys)
  --ssh-user <USER>      Target Linux account for --ssh-pubkey authorized_keys (default: root)
  -h, --help             Show this help message
EOF
}

log_info() {
  printf '[ohp-install] %s\n' "$*"
}

log_warn() {
  printf '[ohp-install] WARN: %s\n' "$*" >&2
}

die() {
  printf '[ohp-install] ERROR: %s\n' "$*" >&2
  exit 1
}

require_value() {
  local flag="$1"
  local val="${2:-}"
  if [[ -z "${val}" || "${val}" == --* ]]; then
    printf '[ohp-install] ERROR: missing value for %s\n' "${flag}" >&2
    usage >&2
    exit 2
  fi
}

validate_no_newline() {
  local name="$1"
  local val="$2"
  if [[ "${val}" == *$'\n'* || "${val}" == *$'\r'* ]]; then
    die "${name} must not contain newline characters"
  fi
}

validate_ssh_pubkey() {
  local raw="$1"
  local LC_ALL=C

  if [[ "${raw}" == *$'\n'* || "${raw}" == *$'\r'* || "${raw}" =~ [[:cntrl:]] ]]; then
    die "--ssh-pubkey must be a single line without newlines or control characters"
  fi

  # Trim leading/trailing spaces only
  local trimmed="${raw#"${raw%%[! ]*}"}"
  trimmed="${trimmed%"${trimmed##*[! ]}"}"

  local pubkey_re='^(ssh-ed25519|ssh-rsa|ecdsa-sha2-nistp256|ecdsa-sha2-nistp384|ecdsa-sha2-nistp521|sk-ssh-ed25519@openssh\.com|sk-ecdsa-sha2-nistp256@openssh\.com) +([A-Za-z0-9+/]+={0,2})( +.+)?$'
  if [[ ! "${trimmed}" =~ ${pubkey_re} ]]; then
    die "--ssh-pubkey is not a valid OpenSSH public key (supported types: ssh-ed25519, ssh-rsa, ecdsa-sha2-nistp256/384/521, sk-ssh-ed25519@openssh.com, sk-ecdsa-sha2-nistp256@openssh.com)"
  fi

  local key_type="${BASH_REMATCH[1]}"
  local key_blob="${BASH_REMATCH[2]}"
  if [[ "${#key_blob}" -lt 20 ]]; then
    die "--ssh-pubkey key blob is too short (must be at least 20 base64 characters)"
  fi

  SSH_PUBKEY_CLEAN="${trimmed}"
  SSH_PUBKEY_TYPE="${key_type}"
  SSH_PUBKEY_BLOB="${key_blob}"
}

validate_ssh_user() {
  local user="$1"
  local LC_ALL=C
  local user_re='^[a-z_][a-z0-9_-]{0,31}$'

  if [[ ! "${user}" =~ ${user_re} ]]; then
    die "--ssh-user '${user}' is invalid (must match ^[a-z_][a-z0-9_-]{0,31}$)"
  fi

  local passwd_entry ssh_gid ssh_home
  passwd_entry="$(getent passwd "${user}" 2>/dev/null || true)"
  if [[ -z "${passwd_entry}" ]]; then
    die "--ssh-user '${user}' does not exist on this host (getent passwd returned empty)"
  fi

  IFS=':' read -r _ _ _ ssh_gid _ ssh_home _ <<< "${passwd_entry}"
  if [[ ! "${ssh_gid}" =~ ^[0-9]+$ ]]; then
    die "Invalid primary GID '${ssh_gid}' for --ssh-user '${user}'"
  fi
  if [[ -z "${ssh_home}" || "${ssh_home}" != /* || "${ssh_home}" =~ ^/+$ ]]; then
    die "Refusing to write authorized_keys: invalid home directory '${ssh_home}' for user '${user}'"
  fi

  # Normalize trailing slashes (safe since we already rejected ^/+$)
  while [[ "${ssh_home}" == */ ]]; do
    ssh_home="${ssh_home%/}"
  done

  if [[ ! -d "${ssh_home}" ]]; then
    die "Home directory '${ssh_home}' for --ssh-user '${user}' does not exist"
  fi

  SSH_HOME="${ssh_home}"
  SSH_GID="${ssh_gid}"
}

check_sshd_preflight() {
  local target_user="${1:-${SSH_USER}}"
  local sshd_bin=""
  if command -v sshd >/dev/null 2>&1; then
    sshd_bin="$(command -v sshd)"
  elif [[ -x /usr/sbin/sshd ]]; then
    sshd_bin="/usr/sbin/sshd"
  elif [[ -x /sbin/sshd ]]; then
    sshd_bin="/sbin/sshd"
  fi

  if [[ -z "${sshd_bin}" ]]; then
    return 0
  fi

  local sshd_cfg=""
  sshd_cfg="$("${sshd_bin}" -T </dev/null 2>/dev/null || true)"
  if [[ -z "${sshd_cfg}" ]]; then
    return 0
  fi

  local pubkey_auth permit_root
  pubkey_auth="$(printf '%s\n' "${sshd_cfg}" | awk 'tolower($1) == "pubkeyauthentication" { print tolower($2); exit }')"
  permit_root="$(printf '%s\n' "${sshd_cfg}" | awk 'tolower($1) == "permitrootlogin" { print tolower($2); exit }')"

  if [[ "${pubkey_auth}" == "no" ]]; then
    printf '\n[警告] 检测到目标机 SSH 服务端关闭了公钥认证（PubkeyAuthentication no），面板测试 SSH 将报 Permission denied (password)！\n' >&2
    printf '请手动执行以下命令开启公钥认证并重载 sshd：\n' >&2
    printf "  printf '\\\\nPubkeyAuthentication yes\\\\n' >> /etc/ssh/sshd_config && (systemctl reload sshd 2>/dev/null || systemctl reload ssh)\n\n" >&2
  fi

  if [[ "${target_user}" == "root" && "${permit_root}" == "no" ]]; then
    printf '\n[警告] 检测到 PermitRootLogin no，root 用户无法通过 SSH 登录；请改为 PermitRootLogin prohibit-password 或使用 --ssh-user 指定非 root 用户。\n\n' >&2
  fi
}

install_ssh_pubkey() {
  local ssh_dir="${SSH_HOME}/.ssh"
  local auth_keys="${ssh_dir}/authorized_keys"

  mkdir -p "${ssh_dir}"
  chmod 700 "${ssh_dir}"
  touch "${auth_keys}"
  chmod 600 "${auth_keys}"

  local normalized_active=""
  normalized_active="$(grep -v '^[[:space:]]*#' "${auth_keys}" 2>/dev/null | tr -s '[:blank:]' ' ' | sed 's/^/ /; s/$/ /' || true)"

  if printf '%s\n' "${normalized_active}" | grep -Fq -- " ${SSH_PUBKEY_TYPE} ${SSH_PUBKEY_BLOB} "; then
    log_info "主控 SSH 公钥已存在，跳过重复写入（${auth_keys}）"
    SSH_PUBKEY_STATUS="already present (${auth_keys})"
  else
    if [[ -s "${auth_keys}" ]] && [[ "$(tail -c 1 "${auth_keys}" | wc -l)" -eq 0 ]]; then
      printf '\n' >> "${auth_keys}"
    fi
    printf '%s\n' "${SSH_PUBKEY_CLEAN}" >> "${auth_keys}"
    log_info "已写入主控 SSH 公钥至 ${auth_keys}"
    SSH_PUBKEY_STATUS="written (${auth_keys})"
  fi

  chown "${SSH_USER}:${SSH_GID}" "${ssh_dir}" "${auth_keys}"
  chmod 700 "${ssh_dir}"
  chmod 600 "${auth_keys}"

  check_sshd_preflight "${SSH_USER}"
}

# Safely parse KEY=VALUE entries from an existing /etc/ohp/probe.env without
# sourcing arbitrary shell code. Only fills variables not already set via CLI.
load_existing_probe_env() {
  local env_file="$1"
  local line key val
  while IFS= read -r line || [[ -n "${line}" ]]; do
    line="${line%$'\r'}"
    # Trim leading whitespace
    line="${line#"${line%%[![:space:]]*}"}"
    [[ -z "${line}" || "${line}" == \#* ]] && continue
    [[ "${line}" == export\ * ]] && line="${line#export }"
    [[ "${line}" != *=* ]] && continue

    key="${line%%=*}"
    val="${line#*=}"
    # Trim trailing whitespace on key
    key="${key%"${key##*[![:space:]]}"}"
    # Strip matching surrounding quotes on value
    if [[ "${#val}" -ge 2 ]]; then
      if [[ ( "${val:0:1}" == '"' && "${val: -1}" == '"' ) || ( "${val:0:1}" == "'" && "${val: -1}" == "'" ) ]]; then
        val="${val:1:${#val}-2}"
      fi
    fi

    case "${key}" in
      OHP_SERVER|OHP_SERVER_URL)
        [[ -z "${SERVER}" ]] && SERVER="${val}"
        ;;
      OHP_HOST_ID)
        [[ -z "${HOST_ID}" ]] && HOST_ID="${val}"
        ;;
      OHP_CRED_ID|OHP_CREDENTIAL_ID)
        [[ -z "${CRED_ID}" ]] && CRED_ID="${val}"
        ;;
      OHP_TOKEN|OHP_PROBE_TOKEN)
        [[ -z "${TOKEN}" ]] && TOKEN="${val}"
        ;;
      OHP_INTERVAL)
        [[ -z "${INTERVAL}" ]] && INTERVAL="${val}"
        ;;
    esac
  done < "${env_file}"
}

cleanup() {
  if [[ -n "${TMP_DIR}" && -d "${TMP_DIR}" ]]; then
    rm -rf "${TMP_DIR}"
  fi
}

compute_sha256() {
  local file="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "${file}" | awk '{print tolower($1)}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "${file}" | awk '{print tolower($1)}'
  else
    return 1
  fi
}

verify_sha256() {
  local file="$1"
  local artifact="$2"
  if [[ "${HAS_SUMS}" -ne 1 ]]; then
    return 0
  fi
  local expected
  expected="$(awk -v name="${artifact}" '{
    f=$2; sub(/^\.\//, "", f); sub(/^\*/, "", f);
    if (f == name) { print tolower($1); exit }
  }' "${SUMS_FILE}")"
  if [[ -z "${expected}" ]]; then
    log_warn "No checksum entry for ${artifact} in sha256sums.txt; skipping verification for this file."
    return 0
  fi
  local actual
  actual="$(compute_sha256 "${file}")" || die "Neither sha256sum nor shasum found to verify ${artifact}"
  if [[ "${actual}" != "${expected}" ]]; then
    die "SHA-256 checksum mismatch for ${artifact}! expected=${expected} actual=${actual}"
  fi
  log_info "SHA-256 verified for ${artifact}"
}

download_binary() {
  local artifact="$1"
  local dest="$2"
  local tmp_bin="${TMP_DIR}/${artifact}"
  log_info "Downloading ${artifact} ..."
  curl "${CURL_ARGS[@]}" -o "${tmp_bin}" "${SERVER}/install/bin/${artifact}" </dev/null \
    || die "Failed to download ${SERVER}/install/bin/${artifact}"
  verify_sha256 "${tmp_bin}" "${artifact}"
  install -m 0755 -o root -g root "${tmp_bin}" "${dest}"
}

# Wrap all execution in main() and invoke `main "$@"` on the final line so
# `curl ... | sudo bash -s -- ...` reads the entire script before running any command.
main() {
  # Parse CLI flags before root check so --help and argument errors work cleanly.
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --server)
        require_value "$1" "${2:-}"
        SERVER="$2"
        shift 2
        ;;
      --server=*)
        SERVER="${1#*=}"
        shift
        ;;
      --host-id)
        require_value "$1" "${2:-}"
        HOST_ID="$2"
        shift 2
        ;;
      --host-id=*)
        HOST_ID="${1#*=}"
        shift
        ;;
      --cred-id)
        require_value "$1" "${2:-}"
        CRED_ID="$2"
        shift 2
        ;;
      --cred-id=*)
        CRED_ID="${1#*=}"
        shift
        ;;
      --token)
        require_value "$1" "${2:-}"
        TOKEN="$2"
        shift 2
        ;;
      --token=*)
        TOKEN="${1#*=}"
        shift
        ;;
      --interval)
        require_value "$1" "${2:-}"
        INTERVAL="$2"
        shift 2
        ;;
      --interval=*)
        INTERVAL="${1#*=}"
        shift
        ;;
      --ssh-pubkey)
        require_value "$1" "${2:-}"
        SSH_PUBKEY="$2"
        shift 2
        ;;
      --ssh-pubkey=*)
        SSH_PUBKEY="${1#*=}"
        require_value "--ssh-pubkey" "${SSH_PUBKEY}"
        shift
        ;;
      --ssh-user)
        require_value "$1" "${2:-}"
        SSH_USER="$2"
        shift 2
        ;;
      --ssh-user=*)
        SSH_USER="${1#*=}"
        require_value "--ssh-user" "${SSH_USER}"
        shift
        ;;
      --upgrade-only)
        UPGRADE_ONLY=1
        shift
        ;;
      --no-docker-ro)
        NO_DOCKER_RO=1
        shift
        ;;
      --insecure)
        INSECURE=1
        shift
        ;;
      -h|--help)
        usage
        exit 0
        ;;
      *)
        printf '[ohp-install] ERROR: unknown option: %s\n' "$1" >&2
        usage >&2
        exit 2
        ;;
    esac
  done

  if [[ "${UPGRADE_ONLY}" -eq 1 ]]; then
    if [[ "${EUID}" -ne 0 ]]; then
      die "This installer must be run as root (e.g. via sudo bash -s -- ...). / 请使用 root 或 sudo 运行此安装脚本。"
    fi
    if [[ ! -r "${PROBE_ENV_PATH}" ]]; then
      die "--upgrade-only requires an existing readable ${PROBE_ENV_PATH}; run a fresh install with --server/--host-id/--cred-id/--token instead."
    fi
    load_existing_probe_env "${PROBE_ENV_PATH}"
    log_info "Loaded existing configuration from ${PROBE_ENV_PATH} (credentials preserved)."
  fi

  if [[ -z "${INTERVAL}" ]]; then
    INTERVAL="15s"
  fi

  local missing=()
  [[ -z "${SERVER}" ]] && missing+=("--server")
  [[ -z "${HOST_ID}" ]] && missing+=("--host-id")
  [[ -z "${CRED_ID}" ]] && missing+=("--cred-id")
  [[ -z "${TOKEN}" ]] && missing+=("--token")

  if [[ ${#missing[@]} -gt 0 ]]; then
    printf '[ohp-install] ERROR: missing required flag(s): %s\n' "${missing[*]}" >&2
    usage >&2
    exit 2
  fi

  validate_no_newline "--server" "${SERVER}"
  validate_no_newline "--host-id" "${HOST_ID}"
  validate_no_newline "--cred-id" "${CRED_ID}"
  validate_no_newline "--token" "${TOKEN}"
  validate_no_newline "--interval" "${INTERVAL}"
  validate_no_newline "--ssh-user" "${SSH_USER}"

  if [[ -n "${SSH_PUBKEY}" ]]; then
    validate_ssh_pubkey "${SSH_PUBKEY}"
    validate_ssh_user "${SSH_USER}"
  fi

  SERVER="${SERVER%/}"
  if [[ ! "${SERVER}" =~ ^https?:// ]]; then
    die "--server must start with http:// or https:// (got: ${SERVER})"
  fi

  if [[ "${EUID}" -ne 0 ]]; then
    die "This installer must be run as root (e.g. via sudo bash -s -- ...). / 请使用 root 或 sudo 运行此安装脚本。"
  fi

  command -v curl >/dev/null 2>&1 || die "curl is required but not installed."
  command -v systemctl >/dev/null 2>&1 || die "systemd (systemctl) is required on the target host."

  local raw_arch arch
  raw_arch="$(uname -m)"
  case "${raw_arch}" in
    x86_64|amd64)
      arch="amd64"
      ;;
    aarch64|arm64)
      arch="arm64"
      ;;
    *)
      die "Unsupported CPU architecture: ${raw_arch} (supported: amd64, arm64)"
      ;;
  esac

  CURL_ARGS=(-fsSL --connect-timeout 10 --max-time 120)
  if [[ "${INSECURE}" -eq 1 ]]; then
    CURL_ARGS+=(-k)
  fi

  TMP_DIR="$(mktemp -d /tmp/ohp-probe-install.XXXXXX)"
  trap cleanup EXIT

  SUMS_FILE="${TMP_DIR}/sha256sums.txt"
  HAS_SUMS=0

  log_info "Detected architecture: ${arch} (${raw_arch})"
  log_info "Downloading checksum manifest from ${SERVER}/install/bin/sha256sums.txt ..."
  if curl "${CURL_ARGS[@]}" -o "${SUMS_FILE}" "${SERVER}/install/bin/sha256sums.txt" </dev/null 2>/dev/null; then
    HAS_SUMS=1
  else
    log_warn "sha256sums.txt unavailable at ${SERVER}/install/bin/sha256sums.txt; proceeding without checksum verification."
  fi

  # 1. Download and install ohp-probe binary
  local probe_artifact="ohp-probe-linux-${arch}"
  download_binary "${probe_artifact}" "/usr/local/bin/ohp-probe"
  local probe_version="unknown"
  probe_version="$(/usr/local/bin/ohp-probe --version </dev/null 2>/dev/null || echo "unknown")"

  # 2. Create dedicated non-root system user `ohp-probe` (never in docker group)
  if ! id -u ohp-probe >/dev/null 2>&1; then
    local nologin_shell="/usr/sbin/nologin"
    if [[ ! -x "${nologin_shell}" ]]; then
      if [[ -x "/sbin/nologin" ]]; then
        nologin_shell="/sbin/nologin"
      else
        nologin_shell="/bin/false"
      fi
    fi
    useradd --system --no-create-home --shell "${nologin_shell}" --user-group ohp-probe </dev/null
    log_info "Created dedicated non-root system user: ohp-probe"
  else
    log_info "Using existing system user: ohp-probe"
  fi

  # 3. Create /etc/ohp and write /etc/ohp/probe.env (0640 root:ohp-probe, never print token)
  install -d -m 0750 -o root -g ohp-probe /etc/ohp
  local env_tmp="${TMP_DIR}/probe.env"
  (
    umask 077
    {
      printf 'OHP_SERVER=%s\n' "${SERVER}"
      printf 'OHP_HOST_ID=%s\n' "${HOST_ID}"
      printf 'OHP_CRED_ID=%s\n' "${CRED_ID}"
      printf 'OHP_TOKEN=%s\n' "${TOKEN}"
      printf 'OHP_INTERVAL=%s\n' "${INTERVAL}"
    } > "${env_tmp}"
  )
  install -m 0640 -o root -g ohp-probe "${env_tmp}" "${PROBE_ENV_PATH}"
  rm -f "${env_tmp}"
  log_info "Wrote ${PROBE_ENV_PATH} (0640 root:ohp-probe)"

  # 4. Optional read-only Docker Unix socket proxy when Docker is present
  local docker_ro_installed=0
  if [[ "${NO_DOCKER_RO}" -eq 0 && -S /var/run/docker.sock ]]; then
    local proxy_artifact="ohp-docker-ro-proxy-linux-${arch}"
    download_binary "${proxy_artifact}" "/usr/local/bin/ohp-docker-ro-proxy"

    cat > /etc/systemd/system/ohp-docker-ro-proxy.service <<'EOF'
[Unit]
Description=One-Host Pilot Read-Only Docker Unix Socket Proxy (ohp-docker-ro-proxy)
Documentation=https://github.com/one-host-pilot/one-host-pilot
After=docker.service
Wants=docker.service

[Service]
Type=simple
User=root
Group=ohp-probe
RuntimeDirectory=ohp
RuntimeDirectoryMode=0750
ExecStart=/usr/local/bin/ohp-docker-ro-proxy --listen /run/ohp/docker-ro.sock --upstream /var/run/docker.sock --group ohp-probe --mode 0660
Restart=always
RestartSec=3s

# Minimal hardening (Unix-socket only, no TCP/UDP, read-only filesystem except /run/ohp)
NoNewPrivileges=true
ProtectSystem=strict
ReadWritePaths=/run/ohp
ProtectHome=true
PrivateTmp=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectKernelLogs=true
ProtectControlGroups=true
RestrictRealtime=true
RestrictSUIDSGID=true
LockPersonality=true
MemoryDenyWriteExecute=true
RestrictNamespaces=true
RestrictAddressFamilies=AF_UNIX
CapabilityBoundingSet=CAP_CHOWN CAP_FOWNER
AmbientCapabilities=
UMask=0007

[Install]
WantedBy=multi-user.target
EOF
    chmod 0644 /etc/systemd/system/ohp-docker-ro-proxy.service
    docker_ro_installed=1
    log_info "Installed read-only Docker Unix socket proxy unit (/etc/systemd/system/ohp-docker-ro-proxy.service)"
  elif [[ "${NO_DOCKER_RO}" -eq 1 ]]; then
    log_info "Skipping ohp-docker-ro-proxy (--no-docker-ro specified)"
  else
    log_info "Docker socket not found (/var/run/docker.sock); skipping ohp-docker-ro-proxy"
  fi

  # 5. Write hardened /etc/systemd/system/ohp-probe.service
  local probe_after="network-online.target"
  local probe_wants="network-online.target"
  if [[ "${docker_ro_installed}" -eq 1 ]]; then
    probe_after="network-online.target ohp-docker-ro-proxy.service"
    probe_wants="network-online.target ohp-docker-ro-proxy.service"
  fi

  cat > /etc/systemd/system/ohp-probe.service <<EOF
[Unit]
Description=One-Host Pilot Read-Only Outbound Telemetry Probe (ohp-probe)
Documentation=https://github.com/one-host-pilot/one-host-pilot
After=${probe_after}
Wants=${probe_wants}

[Service]
Type=simple
User=ohp-probe
Group=ohp-probe
EnvironmentFile=/etc/ohp/probe.env
ExecStart=/usr/local/bin/ohp-probe --config /etc/ohp/probe.env
Restart=always
RestartSec=5s

# Security Hardening (Read-Only, Zero Inbound Ports, Minimal Privilege)
NoNewPrivileges=true
ProtectSystem=strict
ReadOnlyPaths=/
ProtectHome=read-only
PrivateTmp=true
PrivateDevices=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectKernelLogs=true
ProtectControlGroups=true
RestrictRealtime=true
RestrictSUIDSGID=true
LockPersonality=true
MemoryDenyWriteExecute=true
RestrictNamespaces=true
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX
CapabilityBoundingSet=
AmbientCapabilities=
UMask=0077

[Install]
WantedBy=multi-user.target
EOF
  chmod 0644 /etc/systemd/system/ohp-probe.service
  log_info "Installed hardened probe unit (/etc/systemd/system/ohp-probe.service)"

  # 6. Optional opt-in master SSH public key installation & read-only sshd preflight
  if [[ -n "${SSH_PUBKEY}" ]]; then
    install_ssh_pubkey
  fi

  # 7. Best-effort read-only ACLs (strictly read-only, NEVER expose private keys)
  if ! command -v setfacl >/dev/null 2>&1 && command -v apt-get >/dev/null 2>&1; then
    log_info "setfacl not found; attempting best-effort install of 'acl' package ..."
    (DEBIAN_FRONTEND=noninteractive apt-get update -qq </dev/null >/dev/null 2>&1 \
      && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq acl </dev/null >/dev/null 2>&1) || true
  fi

  if command -v setfacl >/dev/null 2>&1; then
    log_info "Applying best-effort read-only ACLs for UFW / Nginx / SSH public keys ..."

    local f d
    # UFW rules (read-only)
    if [[ -d /etc/ufw ]]; then
      setfacl -m u:ohp-probe:x /etc/ufw </dev/null 2>/dev/null || true
      for f in /etc/ufw/ufw.conf /etc/ufw/user.rules /etc/ufw/user6.rules; do
        [[ -f "${f}" ]] && setfacl -m u:ohp-probe:r "${f}" </dev/null 2>/dev/null || true
      done
    fi

    # Standard Nginx configs (read-only)
    for d in /etc/nginx /etc/nginx/sites-enabled /etc/nginx/conf.d; do
      if [[ -d "${d}" ]]; then
        setfacl -m u:ohp-probe:rx "${d}" </dev/null 2>/dev/null || true
        find "${d}" -maxdepth 1 -type f -name '*.conf' -exec setfacl -m u:ohp-probe:r {} + </dev/null 2>/dev/null || true
      fi
    done

    # Baota Nginx vhosts & public TLS certificates ONLY (NEVER privkey.pem!)
    if [[ -d /www/server/panel/vhost/nginx ]]; then
      for d in /www /www/server /www/server/panel /www/server/panel/vhost; do
        [[ -d "${d}" ]] && setfacl -m u:ohp-probe:x "${d}" </dev/null 2>/dev/null || true
      done
      setfacl -m u:ohp-probe:rx /www/server/panel/vhost/nginx </dev/null 2>/dev/null || true
      find /www/server/panel/vhost/nginx -maxdepth 1 -type f -name '*.conf' -exec setfacl -m u:ohp-probe:r {} + </dev/null 2>/dev/null || true
      if [[ -d /www/server/panel/vhost/nginx/proxy ]]; then
        setfacl -m u:ohp-probe:rx /www/server/panel/vhost/nginx/proxy </dev/null 2>/dev/null || true
        find /www/server/panel/vhost/nginx/proxy -maxdepth 1 -type f -name '*.conf' -exec setfacl -m u:ohp-probe:r {} + </dev/null 2>/dev/null || true
      fi
    fi
    if [[ -d /www/server/panel/vhost/cert ]]; then
      setfacl -m u:ohp-probe:x /www/server/panel/vhost/cert </dev/null 2>/dev/null || true
      find /www/server/panel/vhost/cert -mindepth 1 -maxdepth 1 -type d -exec setfacl -m u:ohp-probe:x {} + </dev/null 2>/dev/null || true
      find /www/server/panel/vhost/cert -maxdepth 2 -type f \( -name 'fullchain.pem' -o -name 'cert.pem' -o -name '*.crt' \) \
        ! -name '*privkey*' ! -name '*key.pem' \
        -exec setfacl -m u:ohp-probe:r {} + </dev/null 2>/dev/null || true
    fi

    # Root SSH authorized_keys ONLY (traverse-only on /root and /root/.ssh; NEVER private keys!)
    if [[ -f /root/.ssh/authorized_keys ]]; then
      setfacl -m u:ohp-probe:x /root </dev/null 2>/dev/null || true
      setfacl -m u:ohp-probe:x /root/.ssh </dev/null 2>/dev/null || true
      setfacl -m u:ohp-probe:r /root/.ssh/authorized_keys </dev/null 2>/dev/null || true
    fi
  else
    log_info "setfacl not installed; skipping optional read-only ACLs (probe will gracefully report restricted collectors)."
  fi

  # 8. Reload systemd and start services (</dev/null prevents stdin consumption when piped)
  systemctl daemon-reload </dev/null

  if [[ "${docker_ro_installed}" -eq 1 ]]; then
    systemctl enable ohp-docker-ro-proxy.service </dev/null >/dev/null
    systemctl restart ohp-docker-ro-proxy.service </dev/null
    sleep 1
    if ! systemctl is-active --quiet ohp-docker-ro-proxy.service </dev/null; then
      log_warn "ohp-docker-ro-proxy.service is not active; check 'journalctl -u ohp-docker-ro-proxy -n 30'"
    fi
  fi

  systemctl enable ohp-probe.service </dev/null >/dev/null
  systemctl restart ohp-probe.service </dev/null
  sleep 1

  if ! systemctl is-active --quiet ohp-probe.service </dev/null; then
    die "ohp-probe.service failed to start. Check logs with: journalctl -u ohp-probe -n 30 --no-pager"
  fi

  local proxy_state="skipped"
  if [[ "${docker_ro_installed}" -eq 1 ]]; then
    proxy_state="$(systemctl is-active ohp-docker-ro-proxy.service </dev/null || echo inactive)"
  fi
  local probe_state
  probe_state="$(systemctl is-active ohp-probe.service </dev/null || echo inactive)"

  cat <<EOF

========================================================================
 One-Host Pilot (OH Pilot) Probe 安装完成 / Installation Complete
========================================================================
  Host ID          : ${HOST_ID}
  Credential ID    : ${CRED_ID}
  Control Plane    : ${SERVER}
  Binary Version   : ${probe_version}
  Architecture     : linux/${arch}
  Report Interval  : ${INTERVAL}
  ohp-probe        : ${probe_state} (User=ohp-probe, Read-Only, 0 listening ports)
  docker-ro-proxy  : ${proxy_state} (GET-only Unix socket, no TCP/UDP ports)
EOF
  if [[ -n "${SSH_PUBKEY_STATUS}" ]]; then
    printf '  SSH Public Key   : %s (user=%s)\n' "${SSH_PUBKEY_STATUS}" "${SSH_USER}"
  fi
  cat <<EOF

Security Summary / 安全基线:
  - Outbound-only HTTPS/HTTP POST (不监听任何 TCP/UDP 端口)
  - Non-root user \`ohp-probe\` with NoNewPrivileges=true, ProtectSystem=strict, ReadOnlyPaths=/
  - Token written strictly to ${PROBE_ENV_PATH} (0640 root:ohp-probe), never printed.

Useful Commands / 常用命令:
  systemctl status ohp-probe --no-pager
  journalctl -u ohp-probe -n 30 -f
========================================================================
EOF
}

main "$@"
