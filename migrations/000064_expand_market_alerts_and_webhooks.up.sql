-- 扩展金融市场告警规则与入站 Webhook 触发器。
-- 本迁移只新增表、索引、行级安全策略和角色授权。

CREATE TABLE IF NOT EXISTS market_alert_rules (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name VARCHAR(120) NOT NULL DEFAULT '',
    symbol VARCHAR(64) NOT NULL,
    condition_type VARCHAR(32) NOT NULL CHECK (condition_type IN ('change_pct_abs_gte', 'change_pct_gte', 'change_pct_lte', 'price_gte', 'price_lte')),
    threshold DOUBLE PRECISION NOT NULL,
    step_pct DOUBLE PRECISION NOT NULL DEFAULT 0,
    hysteresis DOUBLE PRECISION NOT NULL DEFAULT 0.1,
    cooldown_minutes INTEGER NOT NULL DEFAULT 30,
    action_mode VARCHAR(24) NOT NULL DEFAULT 'direct_push' CHECK (action_mode IN ('direct_push', 'wake_agent')),
    prompt_template TEXT NOT NULL DEFAULT '',
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    last_state_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    last_triggered_at TIMESTAMPTZ,
    trigger_count INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_market_alert_rules_user_enabled
    ON market_alert_rules (user_id, enabled);

CREATE INDEX IF NOT EXISTS idx_market_alert_rules_enabled_symbol
    ON market_alert_rules (enabled, symbol);

CREATE TABLE IF NOT EXISTS inbound_webhook_triggers (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name VARCHAR(120) NOT NULL,
    token_hash VARCHAR(64) NOT NULL UNIQUE,
    source_kind VARCHAR(32) NOT NULL DEFAULT 'generic' CHECK (source_kind IN ('tradingview', 'grafana', 'generic')),
    action_mode VARCHAR(24) NOT NULL DEFAULT 'direct_push' CHECK (action_mode IN ('direct_push', 'wake_agent')),
    prompt_template TEXT NOT NULL DEFAULT '',
    cooldown_seconds INTEGER NOT NULL DEFAULT 60,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    last_triggered_at TIMESTAMPTZ,
    trigger_count INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_inbound_webhook_triggers_user
    ON inbound_webhook_triggers (user_id, id DESC);

DO 112188
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'messagefeed_app') THEN
        EXECUTE 'GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE public.market_alert_rules, public.inbound_webhook_triggers TO messagefeed_app';
        EXECUTE 'GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO messagefeed_app';
    END IF;
END 112188;

DO 112188
DECLARE
    tenant_tables TEXT[] := ARRAY['market_alert_rules', 'inbound_webhook_triggers'];
    table_name TEXT;
BEGIN
    FOREACH table_name IN ARRAY tenant_tables LOOP
        EXECUTE format('ALTER TABLE public.%I ENABLE ROW LEVEL SECURITY', table_name);

        IF NOT EXISTS (
            SELECT 1
            FROM pg_policies
            WHERE schemaname = 'public'
              AND tablename = table_name
              AND policyname = 'tenant_isolation'
        ) THEN
            EXECUTE format(
                 POLICY tenant_isolation ON public.%I USING (user_id = NULLIF(current_setting('app.current_user_id', true), '')::BIGINT) WITH CHECK (user_id = NULLIF(current_setting('app.current_user_id', true), '')::BIGINT)$,
                table_name
            );
        END IF;
    END LOOP;
END 112188;
