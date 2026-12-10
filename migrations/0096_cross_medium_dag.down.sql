-- 0096 down：人工回滚参考（runner 不自动执行）。
-- 注意：回填合成值不可逆——drop 列即丢失全部依赖/介质事实，回滚前确认无在途任务。
DROP INDEX IF EXISTS idx_exec_step_medium_status;
ALTER TABLE exec_step
    DROP COLUMN IF EXISTS depends_on,
    DROP COLUMN IF EXISTS medium_id;
