-- 0110: AI 链路检索与拓扑只读工具权限（批次 J5d，ops/ai-contract.md 10.12.1/10.12.2）。
-- traces.search：自由链路检索（区别于 trace.query 锚点补查）；
-- topology.get：服务依赖拓扑快照。
-- 两者数据范围与 metrics.query 同一姿势（账号对象级授权）。
-- read_only 且无需确认；仅绑定内置 admin；无表结构变更。
INSERT INTO iam_ai_tool_permission (tool_permission_id, tool_code, tool_name, permission_mode, allow_confirm, description, created_at, updated_at)
VALUES
    ('00000000-0000-0000-0003-000000000028', 'traces.search', 'free trace search', 'read_only', FALSE,
     'Search traces by service/operation/trace_id/latency/time window via observability provider (ops/ai-contract.md 10.12.1)', NOW(), NOW()),
    ('00000000-0000-0000-0003-000000000029', 'topology.get', 'service topology snapshot', 'read_only', FALSE,
     'Read service dependency topology snapshot with node/edge whitelist and volume caps (ops/ai-contract.md 10.12.1)', NOW(), NOW())
ON CONFLICT (tool_code) DO UPDATE SET
    tool_name = EXCLUDED.tool_name,
    permission_mode = EXCLUDED.permission_mode,
    allow_confirm = EXCLUDED.allow_confirm,
    description = EXCLUDED.description,
    updated_at = NOW();

INSERT INTO iam_role_ai_tool_permission (role_id, tool_permission_id, created_at, updated_at)
SELECT r.role_id, tp.tool_permission_id, NOW(), NOW()
FROM iam_role r
JOIN iam_ai_tool_permission tp ON tp.tool_code IN ('traces.search', 'topology.get')
WHERE r.code = 'admin'
ON CONFLICT (role_id, tool_permission_id) DO UPDATE SET updated_at = NOW();
