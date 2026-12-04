-- 巡检建议-执行闭环（documentation-review 登记的 Inspection 差距）：
-- Recommendation 持久化转执行生成的 task_id 与执行终态回写，
-- 使建议-任务-执行结果链路在详情/列表可读，不再只存在于响应与审计。

ALTER TABLE inspection_recommendation ADD COLUMN IF NOT EXISTS task_id VARCHAR(64) NOT NULL DEFAULT '';
ALTER TABLE inspection_recommendation ADD COLUMN IF NOT EXISTS execution_status VARCHAR(16) NOT NULL DEFAULT '';
ALTER TABLE inspection_recommendation ADD COLUMN IF NOT EXISTS execution_finished_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_inspection_recommendation_task ON inspection_recommendation (task_id) WHERE task_id <> '';

COMMENT ON COLUMN inspection_recommendation.task_id IS '转执行创建的 Execution Task 业务 ID；空表示未转执行';
COMMENT ON COLUMN inspection_recommendation.execution_status IS '执行终态回写 success/failed；空表示未完成或未转执行';
COMMENT ON COLUMN inspection_recommendation.execution_finished_at IS '执行完成回写时间（UTC）';
