-- 0093 down: drop rollback orchestration artifacts.
-- 注意：已物化的 rollback phase 步骤行不由此脚本删除（历史任务如实保留）；
-- 回滚相关任务状态值（rollback_* / rolled_back）为 VARCHAR 无约束，无需回收。
ALTER TABLE exec_step DROP COLUMN IF EXISTS phase;

DELETE FROM iam_role_permission rp
USING iam_permission p
WHERE rp.permission_id = p.permission_id AND p.code = 'app:executions:rollback';

DELETE FROM iam_permission WHERE code = 'app:executions:rollback';
