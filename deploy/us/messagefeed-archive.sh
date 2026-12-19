#!/usr/bin/env bash
set -euo pipefail

BACKUP_ENV="/etc/messagefeed/backup.env"
ARCHIVE_DIR="/data/messagefeed/archive"
ITEMS_RETENTION_DAYS="${ARCHIVE_ITEMS_DAYS:-90}"
AUDIT_RETENTION_DAYS="${ARCHIVE_AUDIT_DAYS:-30}"

if [[ ! -f "$BACKUP_ENV" ]]; then
  echo "missing $BACKUP_ENV" >&2
  exit 1
fi

set -a
# shellcheck disable=SC1090
source "$BACKUP_ENV"
set +a

DSN="${BACKUP_DATABASE_URL:-${POOLER_DATABASE_URL:-}}"
if [[ -z "$DSN" ]]; then
  echo "BACKUP_DATABASE_URL and POOLER_DATABASE_URL are both empty" >&2
  exit 1
fi

mkdir -p "$ARCHIVE_DIR"
STAMP="$(date -u +%Y%m%d-%H%M%S)"
ITEMS_CUTOFF="$(psql "$DSN" -At -c "SELECT to_char((NOW() AT TIME ZONE 'UTC') - INTERVAL '${ITEMS_RETENTION_DAYS} days', 'YYYY-MM-DD\"T\"HH24:MI:SS\"Z\"');")"
AUDIT_CUTOFF="$(psql "$DSN" -At -c "SELECT to_char((NOW() AT TIME ZONE 'UTC') - INTERVAL '${AUDIT_RETENTION_DAYS} days', 'YYYY-MM-DD\"T\"HH24:MI:SS\"Z\"');")"

ITEMS_COUNT="$(psql "$DSN" -At -c "SELECT count(*) FROM items WHERE fetched_at < '${ITEMS_CUTOFF}'::timestamptz AND NOT EXISTS (SELECT 1 FROM user_item_states u WHERE u.item_id = items.id AND u.is_favorite = true);")"
if [[ "${ITEMS_COUNT:-0}" -gt 0 ]]; then
  ITEMS_OUT="${ARCHIVE_DIR}/items-${STAMP}.jsonl.zst"
  ITEMS_TMP="${ITEMS_OUT}.tmp"
  psql "$DSN" -At -c "SELECT row_to_json(t) FROM (SELECT * FROM items WHERE fetched_at < '${ITEMS_CUTOFF}'::timestamptz AND NOT EXISTS (SELECT 1 FROM user_item_states u WHERE u.item_id = items.id AND u.is_favorite = true) ORDER BY id) t;" \
    | zstd -19 -q -T1 -o "$ITEMS_TMP"
  zstd -t -q "$ITEMS_TMP"
  mv -f "$ITEMS_TMP" "$ITEMS_OUT"
  chmod 600 "$ITEMS_OUT"
  psql "$DSN" -v ON_ERROR_STOP=1 -c "DELETE FROM items WHERE fetched_at < '${ITEMS_CUTOFF}'::timestamptz AND NOT EXISTS (SELECT 1 FROM user_item_states u WHERE u.item_id = items.id AND u.is_favorite = true);"
  echo "archived items=${ITEMS_COUNT} file=${ITEMS_OUT}"
else
  echo "no items older than ${ITEMS_RETENTION_DAYS} days to archive"
fi

AUDIT_COUNT="$(psql "$DSN" -At -c "SELECT count(*) FROM agent_audit_logs WHERE created_at < '${AUDIT_CUTOFF}'::timestamptz;")"
if [[ "${AUDIT_COUNT:-0}" -gt 0 ]]; then
  AUDIT_OUT="${ARCHIVE_DIR}/agent-audit-logs-${STAMP}.jsonl.zst"
  AUDIT_TMP="${AUDIT_OUT}.tmp"
  psql "$DSN" -At -c "SELECT row_to_json(t) FROM (SELECT * FROM agent_audit_logs WHERE created_at < '${AUDIT_CUTOFF}'::timestamptz ORDER BY id) t;" \
    | zstd -19 -q -T1 -o "$AUDIT_TMP"
  zstd -t -q "$AUDIT_TMP"
  mv -f "$AUDIT_TMP" "$AUDIT_OUT"
  chmod 600 "$AUDIT_OUT"
  psql "$DSN" -v ON_ERROR_STOP=1 -c "DELETE FROM agent_audit_logs WHERE created_at < '${AUDIT_CUTOFF}'::timestamptz;"
  echo "archived agent_audit_logs=${AUDIT_COUNT} file=${AUDIT_OUT}"
else
  echo "no agent_audit_logs older than ${AUDIT_RETENTION_DAYS} days to archive"
fi

ATTEMPTS_DELETED="$(psql "$DSN" -At -c "WITH d AS (DELETE FROM source_fetch_attempts WHERE created_at < '${AUDIT_CUTOFF}'::timestamptz RETURNING 1) SELECT count(*) FROM d;")"
echo "pruned source_fetch_attempts=${ATTEMPTS_DELETED:-0}"

JOBS_DELETED="$(psql "$DSN" -At -c "WITH d AS (DELETE FROM source_fetch_jobs WHERE status IN ('succeeded', 'failed') AND updated_at < '${AUDIT_CUTOFF}'::timestamptz RETURNING 1) SELECT count(*) FROM d;")"
echo "pruned source_fetch_jobs=${JOBS_DELETED:-0}"

STREAM_EVENTS_DELETED="$(psql "$DSN" -At -c "WITH d AS (DELETE FROM agent_stream_events WHERE created_at < '${AUDIT_CUTOFF}'::timestamptz RETURNING 1) SELECT count(*) FROM d;")"
echo "pruned agent_stream_events=${STREAM_EVENTS_DELETED:-0}"

CONTEXT_TRACES_DELETED="$(psql "$DSN" -At -c "WITH d AS (DELETE FROM agent_run_context_traces WHERE created_at < '${AUDIT_CUTOFF}'::timestamptz RETURNING 1) SELECT count(*) FROM d;")"
echo "pruned agent_run_context_traces=${CONTEXT_TRACES_DELETED:-0}"

ITEM_EVENTS_DELETED="$(psql "$DSN" -At -c "WITH d AS (DELETE FROM item_events WHERE status IN ('processed', 'failed') AND created_at < '${AUDIT_CUTOFF}'::timestamptz RETURNING 1) SELECT count(*) FROM d;")"
echo "pruned item_events=${ITEM_EVENTS_DELETED:-0}"

FACT_JOBS_DELETED="$(psql "$DSN" -At -c "WITH d AS (DELETE FROM agent_fact_index_jobs WHERE status IN ('succeeded', 'failed', 'cancelled') AND updated_at < '${AUDIT_CUTOFF}'::timestamptz RETURNING 1) SELECT count(*) FROM d;")"
echo "pruned agent_fact_index_jobs=${FACT_JOBS_DELETED:-0}"

EVENT_RUNS_DELETED="$(psql "$DSN" -At -c "WITH d AS (DELETE FROM agent_event_research_runs WHERE created_at < '${AUDIT_CUTOFF}'::timestamptz RETURNING 1) SELECT count(*) FROM d;")"
echo "pruned agent_event_research_runs=${EVENT_RUNS_DELETED:-0}"

EVENT_CLUSTERS_DELETED="$(psql "$DSN" -At -c "WITH d AS (DELETE FROM agent_event_clusters WHERE status IN ('pushed', 'shadow_logged', 'dropped', 'failed') AND updated_at < '${AUDIT_CUTOFF}'::timestamptz RETURNING 1) SELECT count(*) FROM d;")"
echo "pruned agent_event_clusters=${EVENT_CLUSTERS_DELETED:-0}"

psql "$DSN" -v ON_ERROR_STOP=1 -c "VACUUM (ANALYZE) items;"
psql "$DSN" -v ON_ERROR_STOP=1 -c "VACUUM (ANALYZE) agent_audit_logs;"
psql "$DSN" -v ON_ERROR_STOP=1 -c "VACUUM (ANALYZE) source_fetch_attempts;"
psql "$DSN" -v ON_ERROR_STOP=1 -c "VACUUM (ANALYZE) source_fetch_jobs;"
psql "$DSN" -v ON_ERROR_STOP=1 -c "VACUUM (ANALYZE) agent_stream_events;"
psql "$DSN" -v ON_ERROR_STOP=1 -c "VACUUM (ANALYZE) agent_run_context_traces;"
psql "$DSN" -v ON_ERROR_STOP=1 -c "VACUUM (ANALYZE) item_events;"
psql "$DSN" -v ON_ERROR_STOP=1 -c "VACUUM (ANALYZE) agent_fact_index_jobs;"
psql "$DSN" -v ON_ERROR_STOP=1 -c "VACUUM (ANALYZE) agent_event_research_runs;"
psql "$DSN" -v ON_ERROR_STOP=1 -c "VACUUM (ANALYZE) agent_event_clusters;"
echo "post-archive db_size=$(psql "$DSN" -At -c "SELECT pg_size_pretty(pg_database_size(current_database()));")"
