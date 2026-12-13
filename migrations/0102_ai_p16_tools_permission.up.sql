-- 0102: 证据完备性 P1-6 新增只读工具权限（design §7.2）。
-- app.metrics.query：工作负载锚定的应用指标查询（连接池/线程/JVM），指标名白名单；
-- rds.parameters.query：实例参数真实值查询（log_disconnections/超时参数），参数名白名单。
-- 全部 read_only 且无需确认；仅绑定内置 admin；无表结构变更。
INSERT INTO iam_ai_tool_permission (tool_permission_id, tool_code, tool_name, permission_mode, allow_confirm, description, created_at, updated_at)
VALUES
    ('00000000-0000-0000-0003-000000000023', 'app.metrics.query', 'application metrics targeted query', 'read_only', FALSE,
     'Query workload-anchored application metrics (connection pool/thread/JVM); metric names restricted to whitelist', NOW(), NOW()),
    ('00000000-0000-0000-0003-000000000024', 'rds.parameters.query', 'RDS instance parameters query', 'read_only', FALSE,
     'Query current RDS instance parameter values; parameter names restricted to whitelist', NOW(), NOW())
ON CONFLICT (tool_code) DO UPDATE SET
    tool_name = EXCLUDED.tool_name,
    permission_mode = EXCLUDED.permission_mode,
    allow_confirm = EXCLUDED.allow_confirm,
    description = EXCLUDED.description,
    updated_at = NOW();

INSERT INTO iam_role_ai_tool_permission (role_id, tool_permission_id, created_at, updated_at)
SELECT r.role_id, tp.tool_permission_id, NOW(), NOW()
FROM iam_role r
JOIN iam_ai_tool_permission tp ON tp.tool_code IN (
    'app.metrics.query', 'rds.parameters.query'
)
WHERE r.code = 'admin'
ON CONFLICT (role_id, tool_permission_id) DO UPDATE SET updated_at = NOW();
