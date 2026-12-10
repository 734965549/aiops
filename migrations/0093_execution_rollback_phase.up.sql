-- 0093 Execution rollback orchestration (batch 8).
-- exec_step.phase 区分正向（forward）与回滚（rollback）步骤；回滚步骤在发起回滚时
-- 逆序物化追加进同一任务，租赁按任务状态感知相位——fail-fast 遗留的 forward
-- pending 步骤在回滚相位天然不可调度，无需 skipped 状态（契约如实登记）。
-- 任务状态机扩展 rollback_pending/rollback_running/rolled_back/rollback_failed
-- （status 列为 VARCHAR 无 CHECK 约束，无需约束迁移）。

ALTER TABLE exec_step
    ADD COLUMN IF NOT EXISTS phase VARCHAR(16) NOT NULL DEFAULT 'forward';

CREATE INDEX IF NOT EXISTS idx_exec_step_task_phase_status
    ON exec_step(task_id, phase, status);

COMMENT ON COLUMN exec_step.phase IS 'Step phase: forward (normal) / rollback (batch 8 rollback orchestration)';

-- 回滚发起/确认/放弃共用权限码；回滚是真实生产操作，权限独立于 confirm。
INSERT INTO iam_permission (permission_id, code, name, resource, action, description, created_at, updated_at)
VALUES
    ('00000000-0000-0000-0001-000000000090', 'app:executions:rollback', 'Rollback failed execution tasks', 'executions', 'rollback', 'Initiate, confirm or cancel rollback orchestration on failed execution tasks', NOW(), NOW())
ON CONFLICT (code) DO UPDATE SET
    name = EXCLUDED.name,
    resource = EXCLUDED.resource,
    action = EXCLUDED.action,
    description = EXCLUDED.description,
    updated_at = NOW();

INSERT INTO iam_role_permission (role_id, permission_id, created_at, updated_at)
SELECT r.role_id, p.permission_id, NOW(), NOW()
FROM iam_role r
JOIN iam_permission p ON p.code IN ('app:executions:rollback')
WHERE r.code = 'admin'
ON CONFLICT (role_id, permission_id) DO UPDATE SET updated_at = NOW();
