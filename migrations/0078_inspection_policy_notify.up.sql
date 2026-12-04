-- 0078: 巡检策略通知绑定（批次 3.5d 建议生成通知，默认关闭）。
ALTER TABLE inspection_policy ADD COLUMN IF NOT EXISTS notify_enabled BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE inspection_policy ADD COLUMN IF NOT EXISTS notify_channel_id VARCHAR(64) NOT NULL DEFAULT '';
ALTER TABLE inspection_policy ADD COLUMN IF NOT EXISTS notify_template_id VARCHAR(64) NOT NULL DEFAULT '';
COMMENT ON COLUMN inspection_policy.notify_enabled IS 'Send notification when recommendations are generated; default off';
COMMENT ON COLUMN inspection_policy.notify_channel_id IS 'notification_channel business id; empty = no binding';
COMMENT ON COLUMN inspection_policy.notify_template_id IS 'notification_template business id; empty = default content shape';
