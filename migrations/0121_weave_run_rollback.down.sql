-- 回滚 0121：删除编织批次回滚标记列。
ALTER TABLE asset_topology_weave_run DROP COLUMN IF EXISTS rolled_back_at;
ALTER TABLE asset_topology_weave_run DROP COLUMN IF EXISTS rolled_back_by;
