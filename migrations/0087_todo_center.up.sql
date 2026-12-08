-- 批次 W5：审批与待办中心聚合层权限。
INSERT INTO iam_permission (permission_id, code, name, resource, action, description, created_at, updated_at)
VALUES
    ('00000000-0000-0000-0001-00000000008e', 'app:todos:read', 'Read todo center', 'todos', 'read', 'Query aggregated todo summary and items', NOW(), NOW())
ON CONFLICT (code) DO UPDATE SET
    name = EXCLUDED.name,
    resource = EXCLUDED.resource,
    action = EXCLUDED.action,
    description = EXCLUDED.description;

INSERT INTO iam_role_permission (role_id, permission_id, created_at, updated_at)
SELECT r.role_id, p.permission_id, NOW(), NOW()
FROM iam_role r
JOIN iam_permission p ON p.code IN ('app:todos:read')
WHERE r.code = 'admin'
ON CONFLICT DO NOTHING;
