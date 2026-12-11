CREATE TABLE IF NOT EXISTS agent_turn_usage_steps (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL,
    session_id BIGINT NOT NULL,
    turn_id BIGINT NOT NULL,
    run_id BIGINT NOT NULL DEFAULT 0,
    step_index INTEGER NOT NULL,
    label TEXT NOT NULL DEFAULT '',
    model_provider TEXT NOT NULL DEFAULT '',
    model TEXT NOT NULL DEFAULT '',
    input_tokens INTEGER NOT NULL DEFAULT 0,
    output_tokens INTEGER NOT NULL DEFAULT 0,
    cache_read_tokens INTEGER NOT NULL DEFAULT 0,
    cache_write_tokens INTEGER NOT NULL DEFAULT 0,
    reasoning_tokens INTEGER NOT NULL DEFAULT 0,
    total_tokens INTEGER NOT NULL DEFAULT 0,
    cost_total DOUBLE PRECISION NOT NULL DEFAULT 0,
    cost_total_from_provider BOOLEAN NOT NULL DEFAULT FALSE,
    context_tokens INTEGER NOT NULL DEFAULT 0,
    context_window INTEGER NOT NULL DEFAULT 0,
    context_percent DOUBLE PRECISION NOT NULL DEFAULT 0,
    cache_hit_ratio DOUBLE PRECISION NOT NULL DEFAULT 0,
    ttft_ms INTEGER NOT NULL DEFAULT 0,
    ttct_ms INTEGER NOT NULL DEFAULT 0,
    thinking_ms INTEGER NOT NULL DEFAULT 0,
    tool_ms INTEGER NOT NULL DEFAULT 0,
    total_ms INTEGER NOT NULL DEFAULT 0,
    tokens_per_sec DOUBLE PRECISION NOT NULL DEFAULT 0,
    context_breakdown_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    cache_miss_reason TEXT NOT NULL DEFAULT '',
    message_entry_id TEXT NOT NULL DEFAULT '',
    response_id TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_agent_turn_usage_steps_turn_step
    ON agent_turn_usage_steps (turn_id, step_index);

CREATE INDEX IF NOT EXISTS idx_agent_turn_usage_steps_user_created
    ON agent_turn_usage_steps (user_id, created_at DESC);

ALTER TABLE agent_turns
    ADD COLUMN IF NOT EXISTS usage_summary_json JSONB;
