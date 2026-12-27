DROP INDEX IF EXISTS uq_source_fetch_jobs_active_source;

ALTER TABLE wechat_user_settings
    DROP COLUMN IF EXISTS consecutive_send_failures,
    DROP COLUMN IF EXISTS last_send_error_at,
    DROP COLUMN IF EXISTS last_send_error;

DROP INDEX IF EXISTS idx_agent_event_clusters_research_claim;
DROP INDEX IF EXISTS idx_agent_event_clusters_triage_claim;
DROP INDEX IF EXISTS idx_agent_event_clusters_deferred_channel;

UPDATE agent_event_clusters
SET status = 'collecting'
WHERE status = 'triaged';

UPDATE agent_event_clusters
SET status = 'watch'
WHERE status = 'expired';

ALTER TABLE agent_event_clusters
    DROP CONSTRAINT IF EXISTS agent_event_clusters_status_check;

ALTER TABLE agent_event_clusters
    ADD CONSTRAINT agent_event_clusters_status_check
    CHECK (status IN (
        'collecting',
        'ready',
        'researching',
        'pushed',
        'watch',
        'deferred_quiet',
        'deferred_channel',
        'shadow_logged',
        'dropped',
        'failed'
    ));

ALTER TABLE agent_event_clusters
    DROP COLUMN IF EXISTS last_delivery_error,
    DROP COLUMN IF EXISTS delivery_channel,
    DROP COLUMN IF EXISTS deferred_since;

ALTER TABLE agent_event_watch_settings
    DROP COLUMN IF EXISTS fallback_channel,
    DROP COLUMN IF EXISTS target_channel;

ALTER TABLE agent_notification_preferences
    DROP COLUMN IF EXISTS fallback_push_channel,
    DROP COLUMN IF EXISTS default_push_channel;
