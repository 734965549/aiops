-- 周期编织批次窗口轮转偏移（第二层自动织网常态化）。
-- batch_offset 记录本轮在计划批次有序列表中的起始下标（0 起，按计划批次数取模）：
-- 周期触发且计划批次数超过 max_batches_per_run 上限时，窗口从该偏移环形选取，
-- 使连续周期轮转覆盖全部计划批次；手动触发与未截断轮次恒为 0。
ALTER TABLE asset_topology_weave_run
    ADD COLUMN IF NOT EXISTS batch_offset INT NOT NULL DEFAULT 0;

COMMENT ON COLUMN asset_topology_weave_run.batch_offset IS 'start offset into the deterministic planned batch list for this run (periodic rotation when capped; 0 for manual/full runs)';
