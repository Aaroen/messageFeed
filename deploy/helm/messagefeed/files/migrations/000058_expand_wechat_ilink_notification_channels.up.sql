ALTER TABLE notification_jobs DROP CONSTRAINT IF EXISTS chk_notification_jobs_channel;
ALTER TABLE notification_jobs
    ADD CONSTRAINT chk_notification_jobs_channel
    CHECK (channel IN ('wechat_work', 'ntfy', 'in_app', 'slack', 'wechat_ilink'));

ALTER TABLE notification_deliveries DROP CONSTRAINT IF EXISTS chk_notification_deliveries_channel;
ALTER TABLE notification_deliveries
    ADD CONSTRAINT chk_notification_deliveries_channel
    CHECK (channel IN ('wechat_work', 'ntfy', 'in_app', 'slack', 'wechat_ilink'));
