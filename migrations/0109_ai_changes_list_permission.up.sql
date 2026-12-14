-- 0109: AI 变更浏览只读工具权限（批次 J5b，ops/ai-contract.md 10.12.1）。
-- changes.list：自由浏览变更单（区别于 changes.query 的证据锚点定点补查）。
-- 数据范围口径与变更管理 UI 一致：静态 RBAC、无对象级数据范围
-- （Change 实体不携带范围元数据，如实登记；未来模块收口经同一 Service 层继承）。
-- read_only 且无需确认；仅绑定内置 admin；无表结构变更。
INSERT INTO iam_ai_tool_permission (tool_permission_id, tool_code, tool_name, permission_mode, allow_confirm, description, created_at, updated_at)
VALUES
    ('00000000-0000-0000-0003-000000000026', 'changes.list', 'change ticket browse', 'read_only', FALSE,
     'Browse change tickets by application/keyword/status/risk/time window (ops/ai-contract.md 10.12.1)', NOW(), NOW())
ON CONFLICT (tool_code) DO UPDATE SET
    tool_name = EXCLUDED.tool_name,
    permission_mode = EXCLUDED.permission_mode,
    allow_confirm = EXCLUDED.allow_confirm,
    description = EXCLUDED.description,
    updated_at = NOW();

INSERT INTO iam_role_ai_tool_permission (role_id, tool_permission_id, created_at, updated_at)
SELECT r.role_id, tp.tool_permission_id, NOW(), NOW()
FROM iam_role r
JOIN iam_ai_tool_permission tp ON tp.tool_code IN ('changes.list')
WHERE r.code = 'admin'
ON CONFLICT (role_id, tool_permission_id) DO UPDATE SET updated_at = NOW();
