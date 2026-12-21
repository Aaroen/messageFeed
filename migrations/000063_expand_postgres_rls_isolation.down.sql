-- 撤销核心多租户表的行级安全策略并关闭行级安全。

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

        EXECUTE format('DROP POLICY IF EXISTS tenant_isolation ON public.%I', table_name);
        EXECUTE format('ALTER TABLE public.%I DISABLE ROW LEVEL SECURITY', table_name);
    END LOOP;
END $$;
