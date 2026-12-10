#!/usr/bin/env bash
set -euo pipefail

BACKUP_ENV="/etc/messagefeed/backup.env"
BACKUP_DIR="/data/messagefeed/backups"
RETENTION_DAYS="${BACKUP_RETENTION_DAYS:-30}"
MONTHLY_RETENTION_DAYS="${BACKUP_MONTHLY_RETENTION_DAYS:-365}"

if [[ ! -f "$BACKUP_ENV" ]]; then
  echo "missing $BACKUP_ENV" >&2
  exit 1
fi

set -a
# shellcheck disable=SC1090
source "$BACKUP_ENV"
set +a

mkdir -p "$BACKUP_DIR"

STAMP="$(date -u +%Y%m%d-%H%M%S)"
DAY_OF_MONTH="$(date -u +%d)"
if [[ "$DAY_OF_MONTH" == "01" ]]; then
  FINAL_FILE="${BACKUP_DIR}/messagefeed-monthly-${STAMP}.dump"
else
  FINAL_FILE="${BACKUP_DIR}/messagefeed-${STAMP}.dump"
fi
TMP_FILE="${FINAL_FILE}.tmp"

cleanup() {
  rm -f "$TMP_FILE"
}
trap cleanup EXIT

ACTIVE_DSN="${BACKUP_DATABASE_URL:-}"
if [[ -z "$ACTIVE_DSN" ]]; then
  ACTIVE_DSN="${POOLER_DATABASE_URL:-}"
fi
if [[ -z "$ACTIVE_DSN" ]]; then
  echo "BACKUP_DATABASE_URL and POOLER_DATABASE_URL are both empty" >&2
  exit 1
fi

if ! pg_dump "$ACTIVE_DSN" -Fc -n public --no-owner --no-privileges -f "$TMP_FILE"; then
  if [[ -n "${POOLER_DATABASE_URL:-}" && "$ACTIVE_DSN" != "$POOLER_DATABASE_URL" ]]; then
    echo "direct pg_dump failed, falling back to pooler DSN" >&2
    ACTIVE_DSN="$POOLER_DATABASE_URL"
    pg_dump "$ACTIVE_DSN" -Fc -n public --no-owner --no-privileges -f "$TMP_FILE"
  else
    exit 1
  fi
fi

pg_restore --list "$TMP_FILE" >/dev/null
mv -f "$TMP_FILE" "$FINAL_FILE"
chmod 600 "$FINAL_FILE"

DB_SIZE="$(psql "$ACTIVE_DSN" -At -c "SELECT pg_size_pretty(pg_database_size(current_database()));")"
BACKUP_SIZE="$(du -h "$FINAL_FILE" | awk '{print $1}')"
echo "backup completed: file=${FINAL_FILE} backup_size=${BACKUP_SIZE} db_size=${DB_SIZE}"

# Prune daily backups older than RETENTION_DAYS; keep monthly snapshots for MONTHLY_RETENTION_DAYS.
find "$BACKUP_DIR" -maxdepth 1 -type f -name 'messagefeed-2*.dump' -mtime +"$RETENTION_DAYS" -delete
find "$BACKUP_DIR" -maxdepth 1 -type f -name 'messagefeed-monthly-*.dump' -mtime +"$MONTHLY_RETENTION_DAYS" -delete
