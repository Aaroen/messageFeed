-- 撤销 Keenable 按用户配置、每日用量与条目正文补全标记。

ALTER TABLE items DROP COLUMN IF EXISTS keenable_enriched_at;
DROP TABLE IF EXISTS keenable_daily_usage;
DROP TABLE IF EXISTS keenable_user_settings;
