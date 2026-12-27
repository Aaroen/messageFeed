ALTER TABLE agent_notification_preferences
    ADD COLUMN IF NOT EXISTS default_push_channel VARCHAR(32) NOT NULL DEFAULT 'auto',
    ADD COLUMN IF NOT EXISTS fallback_push_channel VARCHAR(32) NOT NULL DEFAULT 'none';

ALTER TABLE agent_event_watch_settings
    ADD COLUMN IF NOT EXISTS target_channel VARCHAR(32) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS fallback_channel VARCHAR(32) NOT NULL DEFAULT '';

ALTER TABLE agent_event_clusters
    ADD COLUMN IF NOT EXISTS deferred_since TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS delivery_channel VARCHAR(32) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS last_delivery_error TEXT NOT NULL DEFAULT '';

UPDATE agent_event_clusters
SET deferred_since = COALESCE(deferred_since, created_at)
WHERE status = 'deferred_channel' AND deferred_since IS NULL;

ALTER TABLE agent_event_clusters
    DROP CONSTRAINT IF EXISTS agent_event_clusters_status_check;

ALTER TABLE agent_event_clusters
    ADD CONSTRAINT agent_event_clusters_status_check
    CHECK (status IN (
        'collecting',
        'triaged',
        'ready',
        'researching',
        'pushed',
        'watch',
        'deferred_quiet',
        'deferred_channel',
        'shadow_logged',
        'dropped',
        'expired',
        'failed'
    ));

CREATE INDEX IF NOT EXISTS idx_agent_event_clusters_deferred_channel
    ON agent_event_clusters (status, deferred_until, deferred_since)
    WHERE status = 'deferred_channel';

CREATE INDEX IF NOT EXISTS idx_agent_event_clusters_triage_claim
    ON agent_event_clusters (status, debounce_until, hard_score DESC, id ASC)
    WHERE status = 'collecting';

CREATE INDEX IF NOT EXISTS idx_agent_event_clusters_research_claim
    ON agent_event_clusters (status, triage_score DESC, hard_score DESC, id ASC)
    WHERE status IN ('triaged', 'ready');

ALTER TABLE wechat_user_settings
    ADD COLUMN IF NOT EXISTS last_send_error TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS last_send_error_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS consecutive_send_failures INTEGER NOT NULL DEFAULT 0;

WITH ranked_active_jobs AS (
    SELECT
        id,
        ROW_NUMBER() OVER (
            PARTITION BY user_id, source_id
            ORDER BY
                CASE WHEN status = 'running' THEN 0 ELSE 1 END ASC,
                created_at DESC,
                id DESC
        ) AS rn
    FROM source_fetch_jobs
    WHERE status IN ('queued', 'running')
)
UPDATE source_fetch_jobs AS j
SET
    status = 'failed',
    finished_at = COALESCE(j.finished_at, NOW()),
    locked_by = '',
    locked_at = NULL,
    lease_until = NULL,
    last_error = CASE
        WHEN COALESCE(j.last_error, '') = '' THEN 'deduplicated active fetch job during migration 000068'
        ELSE j.last_error
    END,
    updated_at = NOW()
FROM ranked_active_jobs AS r
WHERE j.id = r.id AND r.rn > 1;

CREATE UNIQUE INDEX IF NOT EXISTS uq_source_fetch_jobs_active_source
    ON source_fetch_jobs (user_id, source_id)
    WHERE status IN ('queued', 'running');
