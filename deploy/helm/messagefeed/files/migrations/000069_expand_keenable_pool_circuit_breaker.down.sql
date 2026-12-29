DROP TABLE IF EXISTS keenable_circuit_states;

ALTER TABLE keenable_daily_usage
    DROP COLUMN IF EXISTS background_calls,
    DROP COLUMN IF EXISTS interactive_calls;
