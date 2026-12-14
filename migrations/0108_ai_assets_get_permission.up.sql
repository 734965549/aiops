-- 0108: AI 资产详情只读工具权限（批次 J5a，ops/ai-contract.md 10.12.1）。
-- assets.get：按业务 ID 或关键词读取 CMDB 应用/资源详情（含非云资源），
-- 数据范围与 resource.analyze 同一姿势（账号关联资源对象级校验，手工资源/应用全员可读）。
-- read_only 且无需确认；仅绑定内置 admin；无表结构变更。
INSERT INTO iam_ai_tool_permission (tool_permission_id, tool_code, tool_name, permission_mode, allow_confirm, description, created_at, updated_at)
VALUES
    ('00000000-0000-0000-0003-000000000025', 'assets.get', 'CMDB asset detail query', 'read_only', FALSE,
     'Read CMDB application/resource details by business id or keyword, including non-cloud assets (ops/ai-contract.md 10.12.1)', NOW(), NOW())
ON CONFLICT (tool_code) DO UPDATE SET
    tool_name = EXCLUDED.tool_name,
    permission_mode = EXCLUDED.permission_mode,
    allow_confirm = EXCLUDED.allow_confirm,
    description = EXCLUDED.description,
    updated_at = NOW();

INSERT INTO iam_role_ai_tool_permission (role_id, tool_permission_id, created_at, updated_at)
SELECT r.role_id, tp.tool_permission_id, NOW(), NOW()
FROM iam_role r
JOIN iam_ai_tool_permission tp ON tp.tool_code IN ('assets.get')
WHERE r.code = 'admin'
ON CONFLICT (role_id, tool_permission_id) DO UPDATE SET updated_at = NOW();
