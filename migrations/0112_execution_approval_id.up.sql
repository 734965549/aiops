-- 0112 执行任务审批门禁（批次 L5c，ops/execution-contract.md §3.1.2）。
-- exec_task 增加 approval_id——high/critical 风险任务创建时自动提交的审批单业务 ID
-- （object_type=execution 的 approval_request.approval_id）；无审批任务为空串。
-- 不回填存量行：存量 high/critical 任务在旧规则下创建，不追溯审批。
ALTER TABLE exec_task ADD COLUMN IF NOT EXISTS approval_id VARCHAR(36) NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_exec_task_approval_id ON exec_task (approval_id);
