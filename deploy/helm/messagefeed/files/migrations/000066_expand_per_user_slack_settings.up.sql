-- 扩展 Slack 按用户独立配置：每个用户保存自己的 Slack App 凭据与默认频道。
-- 本迁移只新增表、索引、行级安全策略、角色授权，并把旧全局配置迁移给首个 owner。

CREATE TABLE IF NOT EXISTS slack_user_settings (
    user_id BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    enabled BOOLEAN NOT NULL DEFAULT FALSE,
    bot_token_ciphertext TEXT NOT NULL DEFAULT '',
    app_token_ciphertext TEXT NOT NULL DEFAULT '',
    team_id TEXT NOT NULL DEFAULT '',
    bot_user_id TEXT NOT NULL DEFAULT '',
    default_channel_id TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 平滑迁移旧全局 Slack 配置到首个 owner 用户，保证线上现有配置不丢失。
INSERT INTO slack_user_settings (
    user_id, enabled, bot_token_ciphertext, app_token_ciphertext, team_id, bot_user_id, created_at, updated_at
)
SELECT
    target.user_id,
    TRUE,
    s.bot_token_ciphertext,
    s.app_token_ciphertext,
    s.team_id,
    s.bot_user_id,
    NOW(),
    NOW()
FROM slack_settings s
CROSS JOIN LATERAL (
    SELECT id AS user_id FROM users WHERE role = 'owner' ORDER BY id ASC LIMIT 1
) target
WHERE s.id = 1
  AND s.bot_token_ciphertext <> ''
  AND s.app_token_ciphertext <> ''
  AND target.user_id IS NOT NULL
ON CONFLICT (user_id) DO NOTHING;

CREATE INDEX IF NOT EXISTS idx_slack_user_settings_active
    ON slack_user_settings (user_id)
    WHERE enabled = TRUE AND bot_token_ciphertext <> '' AND app_token_ciphertext <> '';

DO 102090
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'messagefeed_app') THEN
        EXECUTE 'GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE public.slack_user_settings TO messagefeed_app';
        EXECUTE 'GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO messagefeed_app';
    END IF;
END 102090;

DO 102090
DECLARE
    tenant_tables TEXT[] := ARRAY['slack_user_settings'];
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
END 102090;
