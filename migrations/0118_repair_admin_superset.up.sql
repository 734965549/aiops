-- 0118 repair the built-in admin role as a true superset of currently seeded grants.
--
-- 背景：后续模块迁移通常只把新增权限显式绑到 admin；一旦环境经历过手工授权调整、
-- 部分迁移补跑或种子漂移，admin 虽名为超级管理员却可能出现菜单/API/AI 工具缺口。
-- 本迁移只补齐 iam_* 授权绑定，不解锁/重置任何用户、不创建用户、不改变非 admin 角色。
-- 需要受限管理员时应新建自定义角色，不应依赖移除内置 admin 的默认超集授权。

INSERT INTO iam_role_permission (role_id, permission_id, created_at, updated_at)
SELECT r.role_id, p.permission_id, NOW(), NOW()
FROM iam_role r
CROSS JOIN iam_permission p
WHERE r.code = 'admin'
ON CONFLICT (role_id, permission_id) DO UPDATE SET updated_at = NOW();

INSERT INTO iam_role_data_scope (role_id, data_scope_id, created_at, updated_at)
SELECT r.role_id, ds.data_scope_id, NOW(), NOW()
FROM iam_role r
CROSS JOIN iam_data_scope ds
WHERE r.code = 'admin'
ON CONFLICT (role_id, data_scope_id) DO UPDATE SET updated_at = NOW();

INSERT INTO iam_role_ai_tool_permission (role_id, tool_permission_id, created_at, updated_at)
SELECT r.role_id, tp.tool_permission_id, NOW(), NOW()
FROM iam_role r
CROSS JOIN iam_ai_tool_permission tp
WHERE r.code = 'admin'
ON CONFLICT (role_id, tool_permission_id) DO UPDATE SET updated_at = NOW();
