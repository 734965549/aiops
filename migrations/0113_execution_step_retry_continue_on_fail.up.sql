-- 0113 执行编排失败策略与手动重试（批次 L5d，ops/execution-contract.md §3.5）。
-- runbook_step.continue_on_fail：模板声明的失败容忍标志，展开时物化进 exec_step。
-- exec_step.attempt：步骤执行轮次（从 1 起；手动重试每次 +1，attempt>1 的 pending 步骤豁免 fail-fast 门）。
-- exec_log_stream.attempt：日志所属轮次——重试新增轮次日志，原轮次日志保留。
-- 存量行默认 continue_on_fail=false（保持既有 fail-fast 语义）、attempt=1。
ALTER TABLE runbook_step ADD COLUMN IF NOT EXISTS continue_on_fail BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE exec_step ADD COLUMN IF NOT EXISTS continue_on_fail BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE exec_step ADD COLUMN IF NOT EXISTS attempt INT NOT NULL DEFAULT 1;
ALTER TABLE exec_log_stream ADD COLUMN IF NOT EXISTS attempt INT NOT NULL DEFAULT 1;
