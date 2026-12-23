DELETE FROM iam_role_ai_tool_permission
WHERE tool_permission_id IN (
    SELECT tool_permission_id FROM iam_ai_tool_permission WHERE tool_code = 'alert.cluster.analyze'
);

DELETE FROM iam_ai_tool_permission WHERE tool_code = 'alert.cluster.analyze';
