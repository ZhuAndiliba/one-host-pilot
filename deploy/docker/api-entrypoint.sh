#!/bin/sh
set -eu

KEY_PATH="${OHP_MASTER_SSH_KEY_PATH:-/etc/ohp/ssh/ohp_ed25519}"
PUB_PATH="${OHP_MASTER_SSH_PUBKEY_PATH:-${KEY_PATH}.pub}"
KNOWN_HOSTS="${OHP_MASTER_SSH_KNOWN_HOSTS:-/etc/ohp/ssh/known_hosts}"

KEY_DIR="$(dirname "$KEY_PATH")"
PUB_DIR="$(dirname "$PUB_PATH")"
KH_DIR="$(dirname "$KNOWN_HOSTS")"

mkdir -p "$KEY_DIR" "$PUB_DIR" "$KH_DIR"
if [ -w "$KEY_DIR" ]; then
    chmod 700 "$KEY_DIR" 2>/dev/null || true
fi

if [ ! -f "$KEY_PATH" ]; then
    ssh-keygen -q -t ed25519 -N "" -C "ohp-master" -f "$KEY_PATH"
    if [ "${KEY_PATH}.pub" != "$PUB_PATH" ] && [ -f "${KEY_PATH}.pub" ]; then
        mv -f "${KEY_PATH}.pub" "$PUB_PATH"
    fi
    chmod 600 "$KEY_PATH" 2>/dev/null || true
    chmod 644 "$PUB_PATH" 2>/dev/null || true
else
    # Never overwrite an existing master private key; only derive missing public key.
    if [ ! -f "$PUB_PATH" ]; then
        ssh-keygen -y -f "$KEY_PATH" > "$PUB_PATH"
        chmod 644 "$PUB_PATH" 2>/dev/null || true
    fi
fi

if [ ! -f "$KNOWN_HOSTS" ]; then
    touch "$KNOWN_HOSTS"
    chmod 600 "$KNOWN_HOSTS" 2>/dev/null || true
fi

exec "$@"
