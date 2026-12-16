-- 0113 down：人工回滚参考，不由 runner 自动执行。
-- 注意：drop 列即丢失失败容忍声明与重试轮次事实，回滚前确认无在途重试任务。
ALTER TABLE exec_log_stream DROP COLUMN IF EXISTS attempt;
ALTER TABLE exec_step DROP COLUMN IF EXISTS attempt;
ALTER TABLE exec_step DROP COLUMN IF EXISTS continue_on_fail;
ALTER TABLE runbook_step DROP COLUMN IF EXISTS continue_on_fail;
