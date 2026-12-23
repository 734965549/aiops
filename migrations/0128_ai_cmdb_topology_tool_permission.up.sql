-- 0128: AI 只读工具 cmdb.topology.get 权限（ops/ai-contract.md）。
-- CMDB 资源关系证据的自由查询入口（区别于 topology.get 的服务调用拓扑）：
-- 按资源/应用锚点读取一跳 T1+ CMDB 依赖关系，供自由提问与告警诊断共用。
-- 数据范围由 asset 用例层按用户对象级校验；无表结构变更。
INSERT INTO iam_ai_tool_permission (tool_permission_id, tool_code, tool_name, permission_mode, allow_confirm, description, created_at, updated_at)
VALUES
    ('00000000-0000-0000-0003-000000000031', 'cmdb.topology.get', 'cmdb topology query', 'read_only', FALSE,
     'Read one-hop T1+ CMDB resource relationship topology anchored by resource/application (ops/ai-contract.md)', NOW(), NOW())
ON CONFLICT (tool_code) DO UPDATE SET
    tool_name = EXCLUDED.tool_name,
    permission_mode = EXCLUDED.permission_mode,
    allow_confirm = EXCLUDED.allow_confirm,
    description = EXCLUDED.description,
    updated_at = NOW();

INSERT INTO iam_role_ai_tool_permission (role_id, tool_permission_id, created_at, updated_at)
SELECT r.role_id, tp.tool_permission_id, NOW(), NOW()
FROM iam_role r
JOIN iam_ai_tool_permission tp ON tp.tool_code IN ('cmdb.topology.get')
WHERE r.code = 'admin'
ON CONFLICT (role_id, tool_permission_id) DO UPDATE SET updated_at = NOW();
