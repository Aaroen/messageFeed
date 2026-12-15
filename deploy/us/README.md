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
- `/opt/messagefeed-agent-pi/`: resident Bun + Pi SDK sidecar (`AGENT_ENGINE=pi`, `Restart=always`, `AGENT_PI_IDLE_EXIT_MS=0` so it never idle-exits, capped at `MemoryHigh=384M` / `MemoryMax=512M`)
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

默认只发布 Go 静态二进制并重启 `messagefeed.service`，不触碰 `agent-engine`。

## Agent Engine Release
侧车源码与依赖由同一个脚本的可选开关发布：
```bash
DEPLOY_AGENT_ENGINE=1 ./deploy/us/deploy.sh
```
开关为 `1` 时，在 Go 二进制发布与 `/readyz` 校验通过后，脚本会：
- 用 `rsync --delete --exclude node_modules` 把 `agent-engine/` 同步到 `/opt/messagefeed-agent-pi`（`AGENT_ENGINE_DIR` 可覆盖）；
- 在远端执行 `bun install`（仓库存在 `agent-engine/bun.lock` 时自动加 `--frozen-lockfile`）；
- 重启 `messagefeed-agent-pi.service`（`AGENT_ENGINE_SERVICE` 可覆盖）。

远端 `bun` 不在 `PATH` 时，用 `BUN_BIN=/path/to/bun` 指定解释器。该步骤在 `/readyz` 校验之后执行，`agent-engine` 发布失败不会触发 Go 二进制回滚。

侧车为常驻服务：`/etc/messagefeed/agent-pi.env` 中的 `AGENT_PI_IDLE_EXIT_MS=0` 关闭空闲自退出，unit 使用 `Restart=always` 并在 `multi-user.target` 下 `enable`。

## Rollback Pi Agent Engine to Legacy DirectReAct
Set `AGENT_ENGINE=legacy` in `/etc/messagefeed/env`, then run `sudo systemctl restart messagefeed.service && sudo systemctl stop messagefeed-agent-pi.service`.
