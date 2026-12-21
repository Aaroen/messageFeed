-- 建立非 BYPASSRLS 的应用角色，并在核心多租户表上开启行级安全策略。
-- 后台 worker 与迁移进程继续使用具备 BYPASSRLS 的 owner 角色，行为保持不变。

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'messagefeed_app') THEN
        CREATE ROLE messagefeed_app NOLOGIN NOBYPASSRLS;
    END IF;
END $$;

GRANT USAGE ON SCHEMA public TO messagefeed_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO messagefeed_app;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO messagefeed_app;

ALTER DEFAULT PRIVILEGES IN SCHEMA public
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO messagefeed_app;
ALTER DEFAULT PRIVILEGES IN SCHEMA public
    GRANT USAGE, SELECT ON SEQUENCES TO messagefeed_app;

DO $$
BEGIN
    EXECUTE format('GRANT messagefeed_app TO %I', current_user);
EXCEPTION
    WHEN insufficient_privilege THEN
        NULL;
END $$;

DO $$
DECLARE
    tenant_tables TEXT[] := ARRAY[
        'sources',
        'user_item_states',
        'alert_rules',
        'alert_candidates',
        'agent_sessions',
        'agent_turns',
        'agent_plans',
        'agent_approvals',
        'agent_inbound_messages',
        'agent_memory_blocks',
        'agent_memory_candidates',
        'agent_memory_chunks',
        'agent_memory_events',
        'agent_memory_topics',
        'agent_fact_archive_index',
        'agent_fact_embeddings',
        'agent_transcript_entries',
        'agent_turn_usage_steps',
        'agent_llm_provider_configs',
        'agent_notification_preferences',
        'agent_scheduled_tasks',
        'agent_proactive_rules',
        'agent_proactive_runs',
        'agent_event_watch_settings',
        'agent_event_clusters',
        'agent_event_research_runs',
        'agent_workflows',
        'external_accounts',
        'wechat_user_settings',
        'user_profiles',
        'user_sessions',
        'feed_view_preferences',
        'notification_deliveries',
        'notification_jobs',
        'llm_usage_ledger'
    ];
    table_name TEXT;
BEGIN
    FOREACH table_name IN ARRAY tenant_tables LOOP
        IF to_regclass('public.' || table_name) IS NULL THEN
            CONTINUE;
        END IF;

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
