-- 0078 down.
ALTER TABLE inspection_policy DROP COLUMN IF EXISTS notify_enabled;
ALTER TABLE inspection_policy DROP COLUMN IF EXISTS notify_channel_id;
ALTER TABLE inspection_policy DROP COLUMN IF EXISTS notify_template_id;
