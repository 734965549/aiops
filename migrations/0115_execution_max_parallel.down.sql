-- 0115 down：人工回滚参考，不由 runner 自动执行。
ALTER TABLE exec_task DROP COLUMN IF EXISTS max_parallel;
ALTER TABLE runbook_template DROP COLUMN IF EXISTS max_parallel;
