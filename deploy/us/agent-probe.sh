#!/usr/bin/env bash
# Agent 可用性探针：只读校验侧车常驻、healthz、密钥一致性与 Agent 接口可用性。
# 任何输出都不包含明文密钥或 API Key。
set -euo pipefail

SERVICE_NAME="${SERVICE_NAME:-messagefeed.service}"
AGENT_ENGINE_SERVICE="${AGENT_ENGINE_SERVICE:-messagefeed-agent-pi.service}"
AGENT_PI_HEALTH_URL="${AGENT_PI_HEALTH_URL:-http://127.0.0.1:60010/healthz}"
API_BASE="${API_BASE:-http://127.0.0.1:60001}"
ENV_FILE="${ENV_FILE:-/etc/messagefeed/env}"

fail() {
  echo "AGENT PROBE FAILED: $1" >&2
  exit 1
}

# 只按 KEY=VALUE 读取，绝不 source：env 中存在含空格与 shell 元字符的值。
read_env() {
  sudo grep -m1 "^$1=" "$ENV_FILE" | cut -d= -f2-
}

bun_bin() {
  if [[ -n "${BUN_BIN:-}" ]]; then
    echo "$BUN_BIN"
    return
  fi
  if command -v bun >/dev/null 2>&1; then
    command -v bun
    return
  fi
  local candidate
  candidate="$(ls -1d /home/*/.config/magpie/runtimes/bun/*/magpie-bun 2>/dev/null | sort -V | tail -1)"
  [[ -n "$candidate" ]] || fail "no bun runtime found"
  echo "$candidate"
}

echo "[probe 1/5] sidecar residency"
[[ "$(systemctl is-enabled "$AGENT_ENGINE_SERVICE")" == "enabled" ]] || fail "sidecar is not enabled"
[[ "$(systemctl is-active "$AGENT_ENGINE_SERVICE")" == "active" ]] || fail "sidecar is not active"
echo "sidecar enabled=yes active=yes"

echo "[probe 2/5] sidecar healthz"
HEALTH="$(curl -fsS -m 5 "$AGENT_PI_HEALTH_URL")" || fail "sidecar healthz unreachable"
grep -q '"ok":true' <<<"$HEALTH" || fail "sidecar healthz not ok: $HEALTH"
echo "healthz ok=true"

echo "[probe 3/5] LLM_CONFIG_SECRET uniqueness"
DUPES="$(sudo grep -c '^LLM_CONFIG_SECRET=' "$ENV_FILE" || true)"
[[ "$DUPES" == "1" ]] || fail "LLM_CONFIG_SECRET defined ${DUPES} times in $ENV_FILE"
echo "LLM_CONFIG_SECRET defined once"

echo "[probe 4/5] provider ciphertext decryptable by the active secret"
DATABASE_URL_VALUE="$(read_env DATABASE_URL)"
[[ -n "$DATABASE_URL_VALUE" ]] || fail "DATABASE_URL missing in $ENV_FILE"
ROWS="$(psql "$DATABASE_URL_VALUE" -At -F $'\t' -c "select id, api_key_ciphertext from agent_llm_provider_configs order by id")" \
  || fail "cannot read agent_llm_provider_configs"
[[ -n "$ROWS" ]] || fail "agent_llm_provider_configs is empty"
DECRYPT_REPORT="$(printf '%s\n' "$ROWS" | PROBE_ENV_FILE="$ENV_FILE" "$(bun_bin)" -e '
const fs = require("node:fs");
const crypto = require("node:crypto");
const entries = [];
for (const raw of fs.readFileSync(process.env.PROBE_ENV_FILE, "utf8").split("\n")) {
  const m = /^([A-Za-z0-9_]+)=(.*)$/.exec(raw.replace(/\r$/, ""));
  if (m) entries.push([m[1], m[2]]);
}
const lastNonEmpty = (key) => {
  const all = entries.filter(([name]) => name === key).map(([, value]) => value);
  for (let i = all.length - 1; i >= 0; i -= 1) if (all[i].trim()) return all[i].trim();
  return "";
};
const secret = ["LLM_CONFIG_SECRET", "AUTH_OWNER_PASSWORD", "LLM_API_KEY"].map(lastNonEmpty).find((value) => value !== "") || "";
if (!secret) { console.log("no active secret"); process.exit(1); }
const key = crypto.createHash("sha256").update("agent_llm_config:v1:" + secret).digest();
let total = 0;
let ok = 0;
for (const line of fs.readFileSync(0, "utf8").split("\n")) {
  if (!line.trim()) continue;
  const index = line.indexOf("\t");
  const id = line.slice(0, index);
  const ciphertext = line.slice(index + 1);
  total += 1;
  if (!ciphertext.startsWith("v1.")) { console.log("id=" + id + " missing v1 prefix"); continue; }
  try {
    const raw = Buffer.from(ciphertext.slice(3), "base64url");
    const decipher = crypto.createDecipheriv("aes-256-gcm", key, raw.subarray(0, 12));
    decipher.setAuthTag(raw.subarray(raw.length - 16));
    Buffer.concat([decipher.update(raw.subarray(12, raw.length - 16)), decipher.final()]);
    ok += 1;
  } catch {
    console.log("id=" + id + " ciphertext not decryptable with the active secret");
  }
}
console.log("decrypted " + ok + "/" + total);
process.exit(ok === total && total > 0 ? 0 : 1);
')" || fail "provider ciphertext probe: ${DECRYPT_REPORT}"
echo "$DECRYPT_REPORT"

echo "[probe 5/5] agent model & reasoning-levels endpoints"
COOKIE_JAR="$(mktemp)"
cleanup() {
  rm -f "$COOKIE_JAR"
}
trap cleanup EXIT

OWNER_USERNAME="$(read_env AUTH_OWNER_USERNAME)"
OWNER_PASSWORD="$(read_env AUTH_OWNER_PASSWORD)"
[[ -n "$OWNER_USERNAME" && -n "$OWNER_PASSWORD" ]] || fail "owner credentials missing, cannot probe agent endpoints"

LOGIN_STATUS="$(curl -sS -m 10 -o /dev/null -w '%{http_code}' -c "$COOKIE_JAR" \
  -H 'Content-Type: application/json' \
  --data-binary "$(printf '{"username":"%s","password":"%s"}' "$OWNER_USERNAME" "$OWNER_PASSWORD")" \
  "$API_BASE/api/v1/auth/login")"
[[ "$LOGIN_STATUS" == "200" ]] || fail "owner login returned $LOGIN_STATUS"

MODELS_STATUS="$(curl -sS -m 10 -o /dev/null -w '%{http_code}' -b "$COOKIE_JAR" "$API_BASE/api/v1/agent/models")"
[[ "$MODELS_STATUS" == "200" ]] || fail "agent/models returned $MODELS_STATUS"

SELECTION="$(psql "$DATABASE_URL_VALUE" -At -F $'\t' -c "select m.config_id, m.model from agent_llm_models m join agent_llm_provider_configs c on c.id = m.config_id where m.enabled and c.enabled order by m.config_id, m.model limit 1")" \
  || fail "cannot read agent_llm_models"
CONFIG_ID="${SELECTION%%$'\t'*}"
MODEL="${SELECTION#*$'\t'}"
[[ -n "$CONFIG_ID" && -n "$MODEL" && "$MODEL" != "$SELECTION" ]] || fail "no enabled agent model to probe"

LEVELS_BODY="$(mktemp)"
LEVELS_STATUS="$(curl -sS -m 10 -o "$LEVELS_BODY" -w '%{http_code}' -b "$COOKIE_JAR" \
  --get --data-urlencode "config_id=$CONFIG_ID" --data-urlencode "model=$MODEL" \
  "$API_BASE/api/v1/agent/models/reasoning-levels")"
if [[ "$LEVELS_STATUS" != "200" ]]; then
  echo "reasoning-levels body: $(head -c 300 "$LEVELS_BODY")" >&2
  rm -f "$LEVELS_BODY"
  fail "reasoning-levels returned $LEVELS_STATUS"
fi
grep -q '"code":0' "$LEVELS_BODY" || fail "reasoning-levels envelope not success"
if grep -q 'ciphertext is invalid' "$LEVELS_BODY"; then
  rm -f "$LEVELS_BODY"
  fail "reasoning-levels reported invalid ciphertext"
fi
rm -f "$LEVELS_BODY"
echo "agent/models=$MODELS_STATUS reasoning-levels=$LEVELS_STATUS (config_id=$CONFIG_ID)"

RECENT_CIPHER_ERRORS="$(sudo journalctl -u "$SERVICE_NAME" --since "-10min" --no-pager 2>/dev/null | grep -c 'ciphertext is invalid' || true)"
[[ "$RECENT_CIPHER_ERRORS" == "0" ]] || fail "agent llm ciphertext errors in the last 10 minutes: $RECENT_CIPHER_ERRORS"

echo "[probe 6/6] optional WECHAT_CONFIG_SECRET & bot_token_ciphertext check"
WECHAT_DUPES="$(sudo grep -c '^WECHAT_CONFIG_SECRET=' "$ENV_FILE" || true)"
if [[ "$WECHAT_DUPES" == "0" ]]; then
  echo "WECHAT_CONFIG_SECRET unset (wechat_ilink disabled/fail-closed)"
elif [[ "$WECHAT_DUPES" == "1" ]]; then
  WECHAT_CIPHER="$(psql "$DATABASE_URL_VALUE" -At -c "select coalesce(bot_token_ciphertext, '') from wechat_settings where id = 1" 2>/dev/null || true)"
  if [[ -z "$WECHAT_CIPHER" ]]; then
    echo "WECHAT_CONFIG_SECRET defined once; wechat_settings bot_token not yet configured"
  else
    WECHAT_REPORT="$(printf '%s' "$WECHAT_CIPHER" | PROBE_ENV_FILE="$ENV_FILE" "$(bun_bin)" -e '
const fs = require("node:fs");
const crypto = require("node:crypto");
let secret = "";
for (const raw of fs.readFileSync(process.env.PROBE_ENV_FILE, "utf8").split("\n")) {
  const m = /^WECHAT_CONFIG_SECRET=(.*)$/.exec(raw.replace(/\r$/, ""));
  if (m && m[1].trim()) secret = m[1].trim();
}
const ciphertext = fs.readFileSync(0, "utf8").trim();
if (!secret || !ciphertext.startsWith("v1.")) process.exit(1);
const key = crypto.createHash("sha256").update("agent_llm_config:v1:wechat_ilink:" + secret).digest();
const raw = Buffer.from(ciphertext.slice(3), "base64url");
const decipher = crypto.createDecipheriv("aes-256-gcm", key, raw.subarray(0, 12));
decipher.setAuthTag(raw.subarray(raw.length - 16));
Buffer.concat([decipher.update(raw.subarray(12, raw.length - 16)), decipher.final()]);
console.log("wechat bot_token ciphertext decrypt OK");
')" || fail "wechat bot_token ciphertext not decryptable with active WECHAT_CONFIG_SECRET"
    echo "$WECHAT_REPORT"
  fi
else
  fail "WECHAT_CONFIG_SECRET defined ${WECHAT_DUPES} times in $ENV_FILE"
fi

echo "agent availability probe passed"
