#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
US_HOST="${US_HOST:-gcp-us}"
REMOTE_DIR="${REMOTE_DIR:-/opt/messagefeed}"
SERVICE_NAME="${SERVICE_NAME:-messagefeed.service}"
TMP_BIN="/tmp/messagefeed-linux-amd64"

cleanup() {
  rm -f "$TMP_BIN"
}
trap cleanup EXIT

cd "$ROOT_DIR"
echo "[1/4] Building linux/amd64 static binary..."
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$TMP_BIN" ./cmd/api

echo "[2/4] Uploading binary & migrations to ${US_HOST}..."
scp -o ConnectTimeout=10 "$TMP_BIN" "${US_HOST}:${REMOTE_DIR}/messagefeed.new"
rsync -az --delete -e "ssh -o ConnectTimeout=10" migrations/ "${US_HOST}:${REMOTE_DIR}/migrations/" 2>/dev/null \
  || scp -r -o ConnectTimeout=10 migrations "${US_HOST}:${REMOTE_DIR}/"

echo "[3/4] Swapping binary and restarting ${SERVICE_NAME}..."
ssh -n -o ConnectTimeout=10 "$US_HOST" "bash -s" <<EOF
set -euo pipefail
if [[ -f "${REMOTE_DIR}/messagefeed" ]]; then
  cp -f "${REMOTE_DIR}/messagefeed" "${REMOTE_DIR}/messagefeed.prev"
fi
mv -f "${REMOTE_DIR}/messagefeed.new" "${REMOTE_DIR}/messagefeed"
chmod 755 "${REMOTE_DIR}/messagefeed"
sudo systemctl restart "${SERVICE_NAME}"
EOF

echo "[4/4] Verifying local /readyz (with automatic rollback on failure)..."
if ssh -n -o ConnectTimeout=10 "$US_HOST" '
  for i in $(seq 1 20); do
    if curl -fsS http://127.0.0.1:60001/readyz >/dev/null 2>&1; then
      exit 0
    fi
    sleep 1
  done
  exit 1
'; then
  echo "Deploy succeeded!"
  ssh -n -o ConnectTimeout=10 "$US_HOST" 'curl -fsS http://127.0.0.1:60001/readyz; echo ""'
else
  echo "Readyz check failed! Rolling back to messagefeed.prev..." >&2
  ssh -n -o ConnectTimeout=10 "$US_HOST" "bash -s" <<EOF
set -euo pipefail
if [[ -f "${REMOTE_DIR}/messagefeed.prev" ]]; then
  mv -f "${REMOTE_DIR}/messagefeed.prev" "${REMOTE_DIR}/messagefeed"
  sudo systemctl restart "${SERVICE_NAME}"
fi
EOF
  exit 1
fi
