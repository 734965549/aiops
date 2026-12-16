-- 0114 down：人工回滚参考，不由 runner 自动执行。
-- 注意：drop 列即丢失条件声明；回滚前需确认无带条件的在途任务，且无 skipped 步骤依赖该语义。
ALTER TABLE exec_step DROP COLUMN IF EXISTS condition_expr;
ALTER TABLE runbook_step DROP COLUMN IF EXISTS condition_expr;
