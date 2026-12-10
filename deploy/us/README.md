# messageFeed on gcp-us + Supabase (B1 Architecture)

Sanitized reference units and maintenance scripts for running `messageFeed` as a single static Go binary (`APP_ROLE=all`) on a low-memory Debian VM (`gcp-us`) backed by Supabase PostgreSQL (US-West Oregon) with daily backups and weekly cold archiving onto `/data/messagefeed/`.

## Layout on `gcp-us`
- `/opt/messagefeed/messagefeed`: statically compiled `linux/amd64` binary (`APP_ROLE=all`)
- `/opt/messagefeed/migrations`: SQL migration files
- `/etc/messagefeed/env`: runtime environment variables (`chmod 600`, not tracked in Git)
- `/etc/messagefeed/backup.env`: `BACKUP_DATABASE_URL` and `POOLER_DATABASE_URL` (`chmod 600`, not tracked in Git)
- `/etc/messagefeed/certs/`: origin TLS certs + CA bundle for `cloudflared`
- `/data/messagefeed/backups/`: daily `pg_dump -Fc` snapshots (30-day daily + 365-day monthly retention)
- `/data/messagefeed/archive/`: weekly `.jsonl.zst` cold archives of `items` (>90d, excluding favorites) and `agent_audit_logs` (>30d)

## Build & Update Binary
```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o /tmp/messagefeed-linux-amd64 ./cmd/api
scp /tmp/messagefeed-linux-amd64 gcp-us:/opt/messagefeed/messagefeed.new
ssh gcp-us "mv /opt/messagefeed/messagefeed.new /opt/messagefeed/messagefeed && chmod 755 /opt/messagefeed/messagefeed && sudo systemctl restart messagefeed"
```
