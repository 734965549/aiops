-- 0116: AI Runbook 目录只读工具权限（批次 L5h，ops/ai-contract.md 10.12.3）。
-- runbooks.list：列出可被 execution.tasks.propose 提议的 Runbook 模板（仅启用且可展开为 Agent 执行的模板，
-- 含步骤摘要与参数 Schema；默认参数值不进入模型输入）。工具内另行校验 RBAC app:runbooks:read。
-- read_only 且无需确认；仅绑定内置 admin；无表结构变更。
-- execution.tasks.propose 的工具权限种子自 0022 即存在（require_confirm、仅 admin），本批只开放其 Agent Loop 可达性，
-- 提议结果恒为待人工确认任务，因此无需变更其权限模式。
INSERT INTO iam_ai_tool_permission (tool_permission_id, tool_code, tool_name, permission_mode, allow_confirm, description, created_at, updated_at)
VALUES
    ('00000000-0000-0000-0003-000000000030', 'runbooks.list', 'Runbook catalog list', 'read_only', FALSE,
     'List enabled Runbook templates that can be proposed for execution (ops/ai-contract.md 10.12.3)', NOW(), NOW())
ON CONFLICT (tool_code) DO UPDATE SET
    tool_name = EXCLUDED.tool_name,
    permission_mode = EXCLUDED.permission_mode,
    allow_confirm = EXCLUDED.allow_confirm,
    description = EXCLUDED.description,
    updated_at = NOW();

INSERT INTO iam_role_ai_tool_permission (role_id, tool_permission_id, created_at, updated_at)
SELECT r.role_id, tp.tool_permission_id, NOW(), NOW()
FROM iam_role r
JOIN iam_ai_tool_permission tp ON tp.tool_code IN ('runbooks.list')
WHERE r.code = 'admin'
ON CONFLICT (role_id, tool_permission_id) DO UPDATE SET updated_at = NOW();
