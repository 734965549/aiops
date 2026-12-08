-- 批次 W4b：变更与发布管理模块（需求文档 §4.6）。
CREATE TABLE IF NOT EXISTS change_request (
    id BIGSERIAL PRIMARY KEY,
    change_id VARCHAR(64) NOT NULL UNIQUE,
    title VARCHAR(256) NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    change_type VARCHAR(32) NOT NULL DEFAULT 'normal',
    risk_level VARCHAR(16) NOT NULL DEFAULT 'medium',
    status VARCHAR(32) NOT NULL DEFAULT 'draft',
    application_id VARCHAR(64) NOT NULL DEFAULT '',
    application_name VARCHAR(128) NOT NULL DEFAULT '',
    resource_ids TEXT NOT NULL DEFAULT '',
    version VARCHAR(128) NOT NULL DEFAULT '',
    owner_id VARCHAR(64) NOT NULL,
    owner_name VARCHAR(128) NOT NULL DEFAULT '',
    approval_id VARCHAR(64) NOT NULL DEFAULT '',
    scheduled_at TIMESTAMPTZ,
    release_plan TEXT NOT NULL DEFAULT '',
    rollback_plan TEXT NOT NULL DEFAULT '',
    verify_checklist TEXT NOT NULL DEFAULT '',
    change_report TEXT NOT NULL DEFAULT '',
    finished_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_change_request_status ON change_request (status);
CREATE INDEX IF NOT EXISTS idx_change_request_application ON change_request (application_id);
CREATE INDEX IF NOT EXISTS idx_change_request_owner ON change_request (owner_id);

CREATE TABLE IF NOT EXISTS change_event (
    id BIGSERIAL PRIMARY KEY,
    change_id VARCHAR(64) NOT NULL,
    event_type VARCHAR(48) NOT NULL,
    actor_id VARCHAR(64) NOT NULL DEFAULT '',
    actor_name VARCHAR(128) NOT NULL DEFAULT '',
    message TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_change_event_change ON change_event (change_id, id);

INSERT INTO iam_permission (permission_id, code, name, resource, action, description, created_at, updated_at)
VALUES
    ('00000000-0000-0000-0001-00000000008c', 'app:changes:read', 'Read changes', 'changes', 'read', 'Query change lists and details', NOW(), NOW()),
    ('00000000-0000-0000-0001-00000000008d', 'app:changes:write', 'Write changes', 'changes', 'write', 'Create/update changes, submit approval, drive release lifecycle', NOW(), NOW())
ON CONFLICT (code) DO UPDATE SET
    name = EXCLUDED.name,
    resource = EXCLUDED.resource,
    action = EXCLUDED.action,
    description = EXCLUDED.description;

INSERT INTO iam_role_permission (role_id, permission_id, created_at, updated_at)
SELECT r.role_id, p.permission_id, NOW(), NOW()
FROM iam_role r
JOIN iam_permission p ON p.code IN ('app:changes:read', 'app:changes:write')
WHERE r.code = 'admin'
ON CONFLICT DO NOTHING;
