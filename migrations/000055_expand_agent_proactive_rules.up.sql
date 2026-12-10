ALTER TABLE agent_notification_preferences
    ADD COLUMN IF NOT EXISTS quiet_hours_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS quiet_hours_start TEXT NOT NULL DEFAULT '23:00',
    ADD COLUMN IF NOT EXISTS quiet_hours_end TEXT NOT NULL DEFAULT '08:00',
    ADD COLUMN IF NOT EXISTS quiet_hours_timezone TEXT NOT NULL DEFAULT 'Asia/Shanghai';

CREATE TABLE IF NOT EXISTS agent_proactive_rules (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    rule_type TEXT NOT NULL DEFAULT 'topic_watch',
    trigger_kind TEXT NOT NULL DEFAULT 'schedule',
    skill_name TEXT NOT NULL DEFAULT 'proactive-watch',
    schedule_cron TEXT NOT NULL DEFAULT '',
    timezone TEXT NOT NULL DEFAULT 'Asia/Shanghai',
    prompt_template TEXT NOT NULL DEFAULT '',
    keywords_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    target_channel TEXT NOT NULL DEFAULT '',
    cooldown_minutes INTEGER NOT NULL DEFAULT 60,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    next_run_at TIMESTAMPTZ,
    last_run_at TIMESTAMPTZ,
    last_pushed_at TIMESTAMPTZ,
    last_status TEXT NOT NULL DEFAULT '',
    last_summary TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_agent_proactive_rules_due
    ON agent_proactive_rules (enabled, trigger_kind, next_run_at);

CREATE INDEX IF NOT EXISTS idx_agent_proactive_rules_user
    ON agent_proactive_rules (user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS agent_proactive_runs (
    id BIGSERIAL PRIMARY KEY,
    rule_id BIGINT NOT NULL REFERENCES agent_proactive_rules(id) ON DELETE CASCADE,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    trigger_kind TEXT NOT NULL DEFAULT 'schedule',
    status TEXT NOT NULL DEFAULT 'running',
    turn_id BIGINT,
    slack_channel TEXT NOT NULL DEFAULT '',
    slack_ts TEXT NOT NULL DEFAULT '',
    summary TEXT NOT NULL DEFAULT '',
    error_message TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    completed_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_agent_proactive_runs_user
    ON agent_proactive_runs (user_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_agent_proactive_runs_rule
    ON agent_proactive_runs (rule_id, created_at DESC);
