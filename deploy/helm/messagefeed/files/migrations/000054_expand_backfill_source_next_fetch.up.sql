CREATE INDEX IF NOT EXISTS idx_sources_active_schedulable_next_fetch
    ON sources(status, next_fetch_at, fetch_priority DESC, id)
    WHERE status = 'active' AND fetch_interval_seconds > 0;

UPDATE sources
SET next_fetch_at = NOW() + ((id % 30) * interval '1 second')
WHERE status = 'active'
  AND fetch_interval_seconds > 0
  AND next_fetch_at IS NULL;

UPDATE sources
SET next_fetch_at = NULL
WHERE (status <> 'active' OR fetch_interval_seconds <= 0)
  AND next_fetch_at IS NOT NULL;
