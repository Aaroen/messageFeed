ALTER TABLE agent_turns
    DROP COLUMN IF EXISTS usage_summary_json;

DROP INDEX IF EXISTS idx_agent_turn_usage_steps_user_created;
DROP INDEX IF EXISTS idx_agent_turn_usage_steps_turn_step;
DROP TABLE IF EXISTS agent_turn_usage_steps;
