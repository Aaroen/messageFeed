#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
US_HOST="${US_HOST:-gcp-us}"
REMOTE_DIR="${REMOTE_DIR:-/opt/messagefeed}"
SERVICE_NAME="${SERVICE_NAME:-messagefeed.service}"
# 默认 0：仅发布 Go 二进制，保持原有行为。设为 1 时额外同步 agent-engine 源码并重启侧车。
DEPLOY_AGENT_ENGINE="${DEPLOY_AGENT_ENGINE:-0}"
AGENT_ENGINE_SERVICE="${AGENT_ENGINE_SERVICE:-messagefeed-agent-pi.service}"
# 与 messagefeed-agent-pi.service 的 WorkingDirectory 保持一致。
AGENT_ENGINE_DIR="${AGENT_ENGINE_DIR:-/opt/messagefeed-agent-pi}"
AGENT_PI_HEALTH_URL="${AGENT_PI_HEALTH_URL:-http://127.0.0.1:60010/healthz}"
TMP_BIN="/tmp/messagefeed-linux-amd64"

cleanup() {
  rm -f "$TMP_BIN"
}
trap cleanup EXIT

cd "$ROOT_DIR"
echo "[1/6] Building linux/amd64 static binary..."
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$TMP_BIN" ./cmd/api

echo "[2/6] Uploading binary & migrations to ${US_HOST}..."
scp -o ConnectTimeout=10 "$TMP_BIN" "${US_HOST}:${REMOTE_DIR}/messagefeed.new"
rsync -az --delete -e "ssh -o ConnectTimeout=10" migrations/ "${US_HOST}:${REMOTE_DIR}/migrations/" 2>/dev/null \
  || scp -r -o ConnectTimeout=10 migrations "${US_HOST}:${REMOTE_DIR}/"

echo "[3/6] Swapping binary and restarting ${SERVICE_NAME}..."
ssh -o ConnectTimeout=10 "$US_HOST" "bash -s" <<EOF
set -euo pipefail
if [[ -f "${REMOTE_DIR}/messagefeed" ]]; then
  cp -f "${REMOTE_DIR}/messagefeed" "${REMOTE_DIR}/messagefeed.prev"
fi
mv -f "${REMOTE_DIR}/messagefeed.new" "${REMOTE_DIR}/messagefeed"
chmod 755 "${REMOTE_DIR}/messagefeed"
sudo systemctl restart "${SERVICE_NAME}"
EOF

echo "[4/6] Verifying local /readyz (with automatic rollback on failure)..."
# 冷启动时 Supabase 连接池首次建连可能超过两分钟，等待窗口需覆盖该耗时。
if ssh -n -o ConnectTimeout=10 "$US_HOST" '
  for i in $(seq 1 90); do
    if curl -fsS http://127.0.0.1:60001/readyz >/dev/null 2>&1; then
      exit 0
    fi
    sleep 2
  done
  exit 1
'; then
  echo "Deploy succeeded!"
  ssh -n -o ConnectTimeout=10 "$US_HOST" 'curl -fsS http://127.0.0.1:60001/readyz; echo ""'
else
  echo "Readyz check failed! Rolling back to messagefeed.prev..." >&2
  ssh -o ConnectTimeout=10 "$US_HOST" "bash -s" <<EOF
set -euo pipefail
if [[ -f "${REMOTE_DIR}/messagefeed.prev" ]]; then
  mv -f "${REMOTE_DIR}/messagefeed.prev" "${REMOTE_DIR}/messagefeed"
  sudo systemctl restart "${SERVICE_NAME}"
fi
EOF
  exit 1
fi

if [[ "$DEPLOY_AGENT_ENGINE" == "1" ]]; then
  echo "[5/6] Syncing agent-engine and restarting ${AGENT_ENGINE_SERVICE}..."
  # 有 bun.lock 时用冻结模式保证远端依赖与仓库一致。
  FROZEN_FLAG=""
  if [[ -f agent-engine/bun.lock ]]; then
    FROZEN_FLAG="--frozen-lockfile"
  fi
  rsync -az --delete --exclude node_modules --exclude skills/ --exclude mcp.json --exclude sessions/ --exclude .env -e "ssh -o ConnectTimeout=10" agent-engine/ "${US_HOST}:${AGENT_ENGINE_DIR}/"
  ssh -o ConnectTimeout=10 "$US_HOST" "AGENT_ENGINE_DIR='${AGENT_ENGINE_DIR}' AGENT_ENGINE_SERVICE='${AGENT_ENGINE_SERVICE}' AGENT_BUN_BIN='${BUN_BIN:-}' AGENT_FROZEN_FLAG='${FROZEN_FLAG}' bash -s" <<'EOF'
set -euo pipefail
cd "$AGENT_ENGINE_DIR"
BUN_BIN_RESOLVED="$AGENT_BUN_BIN"
if [[ -z "$BUN_BIN_RESOLVED" ]] && command -v bun >/dev/null 2>&1; then
  BUN_BIN_RESOLVED="$(command -v bun)"
fi
if [[ -z "$BUN_BIN_RESOLVED" && -x "$HOME/.bun/bin/bun" ]]; then
  BUN_BIN_RESOLVED="$HOME/.bun/bin/bun"
fi
if [[ -z "$BUN_BIN_RESOLVED" ]]; then
  BUN_BIN_RESOLVED="$(ls -1d "$HOME"/.config/magpie/runtimes/bun/*/magpie-bun 2>/dev/null | sort -V | tail -1 || true)"
fi
if [[ -z "$BUN_BIN_RESOLVED" ]]; then
  echo "remote bun runtime not found; set BUN_BIN to a bun executable" >&2
  exit 1
fi
"$BUN_BIN_RESOLVED" install $AGENT_FROZEN_FLAG
sudo systemctl restart "$AGENT_ENGINE_SERVICE"
EOF
  echo "Agent engine deployed."
else
  echo "[5/6] Skipping agent-engine deploy (DEPLOY_AGENT_ENGINE=${DEPLOY_AGENT_ENGINE})."
fi

echo "[6/6] Agent availability probes on ${US_HOST}..."
# AGENT_ENGINE 取自服务端实际生效的配置，不依赖本地环境。
AGENT_ENGINE_VALUE="$(ssh -n -o ConnectTimeout=10 "$US_HOST" "sudo grep -m1 '^AGENT_ENGINE=' /etc/messagefeed/env | cut -d= -f2-")"
if [[ "$AGENT_ENGINE_VALUE" != "pi" ]]; then
  echo "AGENT_ENGINE=${AGENT_ENGINE_VALUE:-<unset>}, skipping pi sidecar probes."
  exit 0
fi

scp -o ConnectTimeout=10 deploy/us/agent-probe.sh "${US_HOST}:/tmp/messagefeed-agent-probe.sh"
ssh -n -o ConnectTimeout=10 "$US_HOST" "bash /tmp/messagefeed-agent-probe.sh && rm -f /tmp/messagefeed-agent-probe.sh"
