-- 编织批次回滚标记列（adr-huawei-native-first-sync W5）。
-- 对齐服务身份自动判定批次的回滚审计先例（0072 族）：回滚动作在批次行上
-- 留痕（谁、何时），批次列表即可见回滚状态，不必翻审计明细。
ALTER TABLE asset_topology_weave_run ADD COLUMN IF NOT EXISTS rolled_back_at TIMESTAMPTZ NULL;
ALTER TABLE asset_topology_weave_run ADD COLUMN IF NOT EXISTS rolled_back_by VARCHAR(64) NOT NULL DEFAULT '';

COMMENT ON COLUMN asset_topology_weave_run.rolled_back_at IS 'when the run output was rolled back (all ai_weave edges of this run deleted); NULL = not rolled back';
COMMENT ON COLUMN asset_topology_weave_run.rolled_back_by IS 'operator user id who triggered the rollback';
