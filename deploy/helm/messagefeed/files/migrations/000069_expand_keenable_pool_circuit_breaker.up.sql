-- 扩展 Keenable 分池五态熔断状态表与每日分池调用统计列。
-- 本迁移仅新增表、列、索引、权限与行级安全策略（expand-only）。

CREATE TABLE IF NOT EXISTS keenable_circuit_states (
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    pool TEXT NOT NULL CHECK (pool IN ('interactive', 'background')),
    state TEXT NOT NULL DEFAULT 'closed' CHECK (state IN ('closed', 'open', 'half_open', 'open_extended', 'half_open_extended')),
    consecutive_failures INTEGER NOT NULL DEFAULT 0,
    window_started_at TIMESTAMPTZ,
    backoff_until TIMESTAMPTZ,
    probe_leased_until TIMESTAMPTZ,
    last_error_class TEXT NOT NULL DEFAULT '' CHECK (last_error_class IN ('', 'rate_limit', 'server_error', 'insufficient_credits', 'auth_error')),
    last_error TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, pool)
);

CREATE INDEX IF NOT EXISTS idx_keenable_circuit_states_backoff
    ON keenable_circuit_states (pool, state, backoff_until);

ALTER TABLE keenable_daily_usage
    ADD COLUMN IF NOT EXISTS interactive_calls INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS background_calls INTEGER NOT NULL DEFAULT 0;

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'messagefeed_app') THEN
        EXECUTE 'GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE public.keenable_circuit_states TO messagefeed_app';
    END IF;
END $$;

DO $$
BEGIN
    ALTER TABLE public.keenable_circuit_states ENABLE ROW LEVEL SECURITY;

    IF NOT EXISTS (
        SELECT 1
        FROM pg_policies
        WHERE schemaname = 'public'
          AND tablename = 'keenable_circuit_states'
          AND policyname = 'tenant_isolation'
    ) THEN
        EXECUTE $fmt$CREATE POLICY tenant_isolation ON public.keenable_circuit_states USING (user_id = NULLIF(current_setting('app.current_user_id', true), '')::BIGINT) WITH CHECK (user_id = NULLIF(current_setting('app.current_user_id', true), '')::BIGINT)$fmt$;
    END IF;
END $$;
