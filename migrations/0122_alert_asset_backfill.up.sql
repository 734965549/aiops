-- 历史告警 CMDB 归属持久化回填标记（alert_asset_backfill）。
-- asset_backfill_at 记录平台已完成一次资产匹配尝试的时刻（无论是否命中），
-- 避免无法归属的历史告警（如无业务 depends_on 的云容器资源）被后台 worker 无限重扫。
ALTER TABLE alert_alert ADD COLUMN IF NOT EXISTS asset_backfill_at TIMESTAMPTZ NULL;

COMMENT ON COLUMN alert_alert.asset_backfill_at IS 'when alert asset linkage backfill last attempted; NULL = not yet attempted';
