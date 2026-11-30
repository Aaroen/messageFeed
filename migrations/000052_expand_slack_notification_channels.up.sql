ALTER TABLE notification_jobs
    DROP CONSTRAINT chk_notification_jobs_channel,
    ADD CONSTRAINT chk_notification_jobs_channel CHECK (channel IN ('wechat_work', 'ntfy', 'in_app', 'slack'));

ALTER TABLE notification_deliveries
    DROP CONSTRAINT chk_notification_deliveries_channel,
    ADD CONSTRAINT chk_notification_deliveries_channel CHECK (channel IN ('wechat_work', 'ntfy', 'in_app', 'slack'));
