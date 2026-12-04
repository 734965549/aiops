-- 回滚参考（runner 不自动执行 down）
DROP INDEX IF EXISTS idx_inspection_recommendation_task;
ALTER TABLE inspection_recommendation DROP COLUMN IF EXISTS execution_finished_at;
ALTER TABLE inspection_recommendation DROP COLUMN IF EXISTS execution_status;
ALTER TABLE inspection_recommendation DROP COLUMN IF EXISTS task_id;
