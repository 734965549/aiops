-- 0130: AI 只读工具 alert.cluster.analyze 权限（ops/ai-contract.md §9.5/§10.12.1）。
-- 多告警聚合与 CMDB T1+ 拓扑爆炸半径（确定性只读，不调用模型）；
-- 锚定告警经 AlertReader 对象数据范围校验，相关告警逐条按同范围过滤；无表结构变更。
INSERT INTO iam_ai_tool_permission (tool_permission_id, tool_code, tool_name, permission_mode, allow_confirm, description, created_at, updated_at)
VALUES
    ('00000000-0000-0000-0003-000000000032', 'alert.cluster.analyze', 'alert cluster analysis', 'read_only', FALSE,
     'Aggregate related alerts in a time window and compute CMDB T1+ topology blast radius for an anchor alert (ops/ai-contract.md 9.5)', NOW(), NOW())
ON CONFLICT (tool_code) DO UPDATE SET
    tool_name = EXCLUDED.tool_name,
    permission_mode = EXCLUDED.permission_mode,
    allow_confirm = EXCLUDED.allow_confirm,
    description = EXCLUDED.description,
    updated_at = NOW();

INSERT INTO iam_role_ai_tool_permission (role_id, tool_permission_id, created_at, updated_at)
SELECT r.role_id, tp.tool_permission_id, NOW(), NOW()
FROM iam_role r
JOIN iam_ai_tool_permission tp ON tp.tool_code IN ('alert.cluster.analyze')
WHERE r.code = 'admin'
ON CONFLICT (role_id, tool_permission_id) DO UPDATE SET updated_at = NOW();
