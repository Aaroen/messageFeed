DROP INDEX IF EXISTS idx_agent_proactive_runs_rule;
DROP INDEX IF EXISTS idx_agent_proactive_runs_user;
DROP TABLE IF EXISTS agent_proactive_runs;

DROP INDEX IF EXISTS idx_agent_proactive_rules_user;
DROP INDEX IF EXISTS idx_agent_proactive_rules_due;
DROP TABLE IF EXISTS agent_proactive_rules;

ALTER TABLE agent_notification_preferences
    DROP COLUMN IF EXISTS quiet_hours_timezone,
    DROP COLUMN IF EXISTS quiet_hours_end,
    DROP COLUMN IF EXISTS quiet_hours_start,
    DROP COLUMN IF EXISTS quiet_hours_enabled;
