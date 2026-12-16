-- 0115 执行编排任务级并发度上限（批次 L5f，ops/execution-contract.md §3.7）。
-- runbook_template.max_parallel：模板声明的并发上限（0=不限，保持既有行为）；
-- exec_task.max_parallel：创建时从模板快照，运行期不可变——同相位 running 步骤数不得超过。
ALTER TABLE runbook_template ADD COLUMN IF NOT EXISTS max_parallel INT NOT NULL DEFAULT 0;
ALTER TABLE exec_task ADD COLUMN IF NOT EXISTS max_parallel INT NOT NULL DEFAULT 0;
