CREATE TABLE IF NOT EXISTS llm_usage_ledger (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    config_user_id BIGINT NOT NULL DEFAULT 0,
    is_shared_owner_key BOOLEAN NOT NULL DEFAULT FALSE,
    source TEXT NOT NULL DEFAULT '',
    model_provider TEXT NOT NULL DEFAULT '',
    model TEXT NOT NULL DEFAULT '',
    input_tokens INTEGER NOT NULL DEFAULT 0,
    output_tokens INTEGER NOT NULL DEFAULT 0,
    total_tokens INTEGER NOT NULL DEFAULT 0,
    cost_total DOUBLE PRECISION NOT NULL DEFAULT 0,
    session_id BIGINT NOT NULL DEFAULT 0,
    turn_id BIGINT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_llm_usage_ledger_user_created_at
    ON llm_usage_ledger (user_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_llm_usage_ledger_user_shared_created_at
    ON llm_usage_ledger (user_id, is_shared_owner_key, created_at DESC);
