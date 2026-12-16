-- 0116 down: 移除 runbooks.list 工具权限与角色绑定（人工回滚参考，不由 runner 执行）。
DELETE FROM iam_role_ai_tool_permission
WHERE tool_permission_id IN (
    SELECT tool_permission_id FROM iam_ai_tool_permission WHERE tool_code IN ('runbooks.list')
);
DELETE FROM iam_ai_tool_permission WHERE tool_code IN ('runbooks.list');
