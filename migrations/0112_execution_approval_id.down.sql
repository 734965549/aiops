-- 0112 down：人工回滚参考，不由 runner 自动执行。
DROP INDEX IF EXISTS idx_exec_task_approval_id;

ALTER TABLE exec_task DROP COLUMN IF EXISTS approval_id;
