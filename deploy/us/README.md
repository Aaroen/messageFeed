# messageFeed on gcp-us + Supabase (B1 Architecture)

Sanitized reference units and maintenance scripts for running `messageFeed` as a single static Go binary (`APP_ROLE=all`) on a low-memory Debian VM (`gcp-us`) backed by Supabase PostgreSQL (US-West Oregon) with daily backups, weekly cold archiving onto `/data/messagefeed/`, and ultra-light `vmagent` metrics push to Grafana Cloud.

## Layout on `gcp-us`
- `/opt/messagefeed/messagefeed`: statically compiled `linux/amd64` binary (`APP_ROLE=all`)
- `/opt/messagefeed/migrations`: SQL migration files
- `/etc/messagefeed/env`: runtime environment variables (`chmod 600`, not tracked in Git)
- `/etc/messagefeed/backup.env`: `BACKUP_DATABASE_URL` and `POOLER_DATABASE_URL` (`chmod 600`, not tracked in Git)
- `/etc/messagefeed/certs/`: origin TLS certs + CA bundle for `cloudflared`
- `/data/messagefeed/backups/`: daily `pg_dump -Fc` snapshots (30-day daily + 365-day monthly retention)
- `/data/messagefeed/archive/`: weekly `.jsonl.zst` cold archives of `items` (>90d, excluding favorites) and `agent_audit_logs` (>30d)
- `/opt/messagefeed-agent-pi/`: on-demand Bun + Pi SDK sidecar (`AGENT_ENGINE=pi`, `Restart=on-failure`, idle auto-exit after 10m -> `0 MiB` RAM when idle, capped at `MemoryHigh=150M` / `MemoryMax=200M`)
- `/data/messagefeed/pi-sessions/`: persistent per-session Pi JSONL files (`chmod 700`)
- `/data/messagefeed/pi-extensions/` & `/data/messagefeed/pi-skills/`: runtime drop-in directories for Pi extensions/plugins and custom skills (`chmod 700`)
- `/data/messagefeed/pi-mcp/mcp.json`: optional read-only Pi native MCP server config (`AGENT_PI_MCP_CONFIG_PATH`, `AGENT_PI_MCP_ENABLED=true`); zero overhead when absent or has no enabled servers
- Approval-protected write tools & note export: `source_manage` and `item_favorite` require user approval at `/agent/approvals/<token>` before mutating database state; `note_export_markdown` generates Obsidian-ready YAML-frontmatter Markdown (`obsidian_markdown` artifact; `WebDAVNoteAdapter` reserved for future config)
- `/etc/messagefeed/agent-pi.env`: internal token & sidecar env (`chmod 600`, not tracked in Git)
- `/etc/vmagent/scrape.yml` & `/etc/vmagent/remote-write-password`: `vmagent` config & Grafana Cloud password (`chmod 600`, not tracked in Git)

## One-Command Build, Deploy & Auto-Rollback
```bash
./deploy/us/deploy.sh
```

## Rollback Pi Agent Engine to Legacy DirectReAct
Set `AGENT_ENGINE=legacy` in `/etc/messagefeed/env`, then run `sudo systemctl restart messagefeed.service && sudo systemctl stop messagefeed-agent-pi.service`.
