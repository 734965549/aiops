-- 回滚：移除历史告警归属回填标记列。
ALTER TABLE alert_alert DROP COLUMN IF EXISTS asset_backfill_at;
