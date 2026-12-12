-- 0101: 证据完备性 P1-5 定点补查只读工具权限（design §7.2）。
-- 全部为 read_only 且无需确认；参数溯源校验在 Agent 循环内强制执行
--（pid/时间锚点/工作负载/关键字必须可溯源到本会话证据）。
-- 仅绑定内置 admin；无表结构变更。
INSERT INTO iam_ai_tool_permission (tool_permission_id, tool_code, tool_name, permission_mode, allow_confirm, description, created_at, updated_at)
VALUES
    ('00000000-0000-0000-0003-000000000017', 'postgres.session.lifecycle', 'PostgreSQL session lifecycle requery', 'read_only', FALSE,
     'Re-query session lifecycles for pids present in collected postgres activity evidence (ops/ai-contract.md)', NOW(), NOW()),
    ('00000000-0000-0000-0003-000000000018', 'postgres.db_log.query', 'PostgreSQL db log targeted query', 'read_only', FALSE,
     'Re-query RDS slow/error logs within a narrow window (max +/-10min) around an evidence-derived time anchor', NOW(), NOW()),
    ('00000000-0000-0000-0003-000000000019', 'workload.resolve', 'workload resolution requery', 'read_only', FALSE,
     'Re-resolve client source workloads for evidence-derived pids; full IPs are matched in memory only and never persisted', NOW(), NOW()),
    ('00000000-0000-0000-0003-000000000020', 'trace.query', 'trace db span targeted query', 'read_only', FALSE,
     'Query db spans filtered by a workload_resolution-derived workload and evidence-derived time anchor', NOW(), NOW()),
    ('00000000-0000-0000-0003-000000000021', 'logs.query', 'application log targeted query', 'read_only', FALSE,
     'Query application logs anchored to a workload_resolution-derived workload; keywords restricted to scenario whitelist', NOW(), NOW()),
    ('00000000-0000-0000-0003-000000000022', 'changes.query', 'recent changes targeted query', 'read_only', FALSE,
     'Query application changes in the 24h window before an evidence-derived time anchor', NOW(), NOW())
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
    'postgres.session.lifecycle', 'postgres.db_log.query', 'workload.resolve',
    'trace.query', 'logs.query', 'changes.query'
)
WHERE r.code = 'admin'
ON CONFLICT (role_id, tool_permission_id) DO UPDATE SET updated_at = NOW();
