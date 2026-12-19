CREATE TABLE IF NOT EXISTS agent_event_watch_settings (
    user_id BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    mode TEXT NOT NULL DEFAULT 'live' CHECK (mode IN ('live', 'shadow')),
    triage_threshold INT NOT NULL DEFAULT 85 CHECK (triage_threshold >= 0 AND triage_threshold <= 100),
    critical_threshold INT NOT NULL DEFAULT 92 CHECK (critical_threshold >= 0 AND critical_threshold <= 100),
    debounce_seconds INT NOT NULL DEFAULT 240 CHECK (debounce_seconds >= 0 AND debounce_seconds <= 3600),
    freshness_hours INT NOT NULL DEFAULT 24 CHECK (freshness_hours >= 1 AND freshness_hours <= 168),
    daily_research_limit INT NOT NULL DEFAULT 25 CHECK (daily_research_limit >= 0 AND daily_research_limit <= 200),
    daily_push_limit INT NOT NULL DEFAULT 10 CHECK (daily_push_limit >= 0 AND daily_push_limit <= 100),
    cluster_cooldown_minutes INT NOT NULL DEFAULT 210 CHECK (cluster_cooldown_minutes >= 0 AND cluster_cooldown_minutes <= 10080),
    allow_critical_break_quiet BOOLEAN NOT NULL DEFAULT TRUE,
    allow_unverified_rumor_push BOOLEAN NOT NULL DEFAULT TRUE,
    soft_tool_calls INT NOT NULL DEFAULT 14 CHECK (soft_tool_calls >= 1 AND soft_tool_calls <= 60),
    hard_tool_calls INT NOT NULL DEFAULT 20 CHECK (hard_tool_calls >= 1 AND hard_tool_calls <= 80),
    soft_duration_seconds INT NOT NULL DEFAULT 210 CHECK (soft_duration_seconds >= 30 AND soft_duration_seconds <= 600),
    hard_duration_seconds INT NOT NULL DEFAULT 300 CHECK (hard_duration_seconds >= 60 AND hard_duration_seconds <= 900),
    triage_model TEXT NOT NULL DEFAULT '',
    research_model TEXT NOT NULL DEFAULT '',
    verifier_model TEXT NOT NULL DEFAULT '',
    watchlist_keywords JSONB NOT NULL DEFAULT '[]'::jsonb,
    watchlist_source_ids JSONB NOT NULL DEFAULT '[]'::jsonb,
    blocklist_keywords JSONB NOT NULL DEFAULT '[]'::jsonb,
    blocklist_source_ids JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS agent_event_clusters (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    fingerprint TEXT NOT NULL,
    canonical_title TEXT NOT NULL,
    primary_item_id BIGINT NOT NULL,
    primary_source_id BIGINT NOT NULL,
    primary_source_name TEXT NOT NULL DEFAULT '',
    primary_url TEXT NOT NULL DEFAULT '',
    source_tier TEXT NOT NULL DEFAULT 'unknown' CHECK (source_tier IN ('firsthand', 'mainstream', 'secondary', 'unknown')),
    item_ids JSONB NOT NULL DEFAULT '[]'::jsonb,
    source_ids JSONB NOT NULL DEFAULT '[]'::jsonb,
    item_count INT NOT NULL DEFAULT 1,
    source_count INT NOT NULL DEFAULT 1,
    hard_score INT NOT NULL DEFAULT 0,
    triage_score INT NOT NULL DEFAULT 0,
    triage_reason TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'collecting' CHECK (status IN ('collecting', 'ready', 'researching', 'pushed', 'watch', 'deferred_quiet', 'deferred_channel', 'shadow_logged', 'dropped', 'failed')),
    verdict TEXT NOT NULL DEFAULT '',
    urgency TEXT NOT NULL DEFAULT 'normal' CHECK (urgency IN ('normal', 'critical')),
    verification_status TEXT NOT NULL DEFAULT 'unverified' CHECK (verification_status IN ('firsthand_confirmed', 'corroborated', 'unverified', 'debunked')),
    confidence DOUBLE PRECISION NOT NULL DEFAULT 0,
    pushed_count INT NOT NULL DEFAULT 0,
    push_title TEXT NOT NULL DEFAULT '',
    push_markdown TEXT NOT NULL DEFAULT '',
    primary_brief TEXT NOT NULL DEFAULT '',
    evidence_urls JSONB NOT NULL DEFAULT '[]'::jsonb,
    critic_decision TEXT NOT NULL DEFAULT '',
    critic_reason TEXT NOT NULL DEFAULT '',
    drop_reason TEXT NOT NULL DEFAULT '',
    watch_reason TEXT NOT NULL DEFAULT '',
    recheck_count INT NOT NULL DEFAULT 0,
    max_rechecks INT NOT NULL DEFAULT 2,
    debounce_until TIMESTAMPTZ NOT NULL,
    next_recheck_at TIMESTAMPTZ,
    deferred_until TIMESTAMPTZ,
    last_pushed_at TIMESTAMPTZ,
    published_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_agent_event_clusters_user_status_debounce
    ON agent_event_clusters (user_id, status, debounce_until);

CREATE INDEX IF NOT EXISTS idx_agent_event_clusters_user_next_recheck
    ON agent_event_clusters (user_id, next_recheck_at)
    WHERE next_recheck_at IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_agent_event_clusters_user_last_pushed
    ON agent_event_clusters (user_id, last_pushed_at DESC);

CREATE INDEX IF NOT EXISTS idx_agent_event_clusters_user_fingerprint_created
    ON agent_event_clusters (user_id, fingerprint, created_at DESC);

CREATE TABLE IF NOT EXISTS agent_event_research_runs (
    id BIGSERIAL PRIMARY KEY,
    cluster_id BIGINT NOT NULL REFERENCES agent_event_clusters(id) ON DELETE CASCADE,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    run_kind TEXT NOT NULL DEFAULT 'initial_research',
    triage_model TEXT NOT NULL DEFAULT '',
    research_model TEXT NOT NULL DEFAULT '',
    verifier_model TEXT NOT NULL DEFAULT '',
    triage_score INT NOT NULL DEFAULT 0,
    tool_calls_count INT NOT NULL DEFAULT 0,
    wrap_up_triggered BOOLEAN NOT NULL DEFAULT FALSE,
    duration_ms INT NOT NULL DEFAULT 0,
    research_verdict TEXT NOT NULL DEFAULT '',
    critic_decision TEXT NOT NULL DEFAULT '',
    critic_reason TEXT NOT NULL DEFAULT '',
    final_action TEXT NOT NULL DEFAULT '',
    report_markdown TEXT NOT NULL DEFAULT '',
    evidence_snapshot JSONB NOT NULL DEFAULT '[]'::jsonb,
    error_message TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    completed_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_agent_event_research_runs_user_created
    ON agent_event_research_runs (user_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_agent_event_research_runs_cluster_created
    ON agent_event_research_runs (cluster_id, created_at DESC);
