-- 扩展 Keenable 按用户配置、每日用量与条目正文补全标记。
-- 本迁移只新增表、列、索引、行级安全策略和角色授权。

CREATE TABLE IF NOT EXISTS keenable_user_settings (
    user_id BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    enabled BOOLEAN NOT NULL DEFAULT FALSE,
    api_key_ciphertext TEXT NOT NULL DEFAULT '',
    api_key_hint TEXT NOT NULL DEFAULT '',
    daily_call_limit INTEGER NOT NULL DEFAULT 100,
    rps_limit INTEGER NOT NULL DEFAULT 2,
    enrichment_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    enrichment_daily_limit INTEGER NOT NULL DEFAULT 30,
    discovery_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    discovery_keywords_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    discovery_interval_minutes INTEGER NOT NULL DEFAULT 120,
    discovery_max_results INTEGER NOT NULL DEFAULT 5,
    last_discovery_at TIMESTAMPTZ,
    credits_remaining DOUBLE PRECISION,
    credits_updated_at TIMESTAMPTZ,
    backoff_until TIMESTAMPTZ,
    consecutive_failures INTEGER NOT NULL DEFAULT 0,
    last_error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS keenable_daily_usage (
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    usage_date DATE NOT NULL,
    total_calls INTEGER NOT NULL DEFAULT 0,
    search_calls INTEGER NOT NULL DEFAULT 0,
    fetch_calls INTEGER NOT NULL DEFAULT 0,
    enrichment_calls INTEGER NOT NULL DEFAULT 0,
    discovery_calls INTEGER NOT NULL DEFAULT 0,
    agent_calls INTEGER NOT NULL DEFAULT 0,
    credits_spent DOUBLE PRECISION NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, usage_date)
);

CREATE INDEX IF NOT EXISTS idx_keenable_daily_usage_usage_date
    ON keenable_daily_usage (usage_date);

ALTER TABLE items ADD COLUMN IF NOT EXISTS keenable_enriched_at TIMESTAMPTZ;

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'messagefeed_app') THEN
        EXECUTE 'GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE public.keenable_user_settings, public.keenable_daily_usage TO messagefeed_app';
        EXECUTE 'GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO messagefeed_app';
    END IF;
END $$;

DO $$
DECLARE
    tenant_tables TEXT[] := ARRAY['keenable_user_settings', 'keenable_daily_usage'];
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
                $fmt$CREATE POLICY tenant_isolation ON public.%I USING (user_id = NULLIF(current_setting('app.current_user_id', true), '')::BIGINT) WITH CHECK (user_id = NULLIF(current_setting('app.current_user_id', true), '')::BIGINT)$fmt$,
                table_name
            );
        END IF;
    END LOOP;
END $$;
