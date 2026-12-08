-- 批次 W4a：平台级审批引擎（变更/执行共用，需求文档 §4.6 审批链）。
CREATE TABLE IF NOT EXISTS approval_request (
    id BIGSERIAL PRIMARY KEY,
    approval_id VARCHAR(64) NOT NULL UNIQUE,
    object_type VARCHAR(32) NOT NULL,
    object_id VARCHAR(64) NOT NULL,
    title VARCHAR(256) NOT NULL,
    reason TEXT NOT NULL DEFAULT '',
    risk_level VARCHAR(16) NOT NULL DEFAULT 'medium',
    status VARCHAR(32) NOT NULL DEFAULT 'pending',
    current_step INT NOT NULL DEFAULT 1,
    applicant_id VARCHAR(64) NOT NULL,
    applicant_name VARCHAR(128) NOT NULL DEFAULT '',
    decided_by VARCHAR(64) NOT NULL DEFAULT '',
    decided_at TIMESTAMPTZ,
    decision_comment TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_approval_request_object ON approval_request (object_type, object_id);
CREATE INDEX IF NOT EXISTS idx_approval_request_status ON approval_request (status);
CREATE INDEX IF NOT EXISTS idx_approval_request_applicant ON approval_request (applicant_id);

-- 审批链步骤快照：申请创建时按风险等级生成（v1 单级审批，链结构为 W5 多级扩展预留）。
CREATE TABLE IF NOT EXISTS approval_step (
    id BIGSERIAL PRIMARY KEY,
    approval_id VARCHAR(64) NOT NULL,
    step_no INT NOT NULL,
    approver_role VARCHAR(64) NOT NULL DEFAULT '',
    approver_id VARCHAR(64) NOT NULL DEFAULT '',
    status VARCHAR(32) NOT NULL DEFAULT 'pending',
    comment TEXT NOT NULL DEFAULT '',
    decided_by VARCHAR(64) NOT NULL DEFAULT '',
    decided_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    UNIQUE (approval_id, step_no)
);
CREATE INDEX IF NOT EXISTS idx_approval_step_approver ON approval_step (approver_id, status);

INSERT INTO iam_permission (permission_id, code, name, resource, action, description, created_at, updated_at)
VALUES
    ('00000000-0000-0000-0001-000000000089', 'app:approvals:read', 'Read approvals', 'approvals', 'read', 'Query approval lists and details', NOW(), NOW()),
    ('00000000-0000-0000-0001-00000000008a', 'app:approvals:write', 'Submit approvals', 'approvals', 'write', 'Submit and cancel approval requests', NOW(), NOW()),
    ('00000000-0000-0000-0001-00000000008b', 'app:approvals:approve', 'Decide approvals', 'approvals', 'approve', 'Approve or reject approval requests', NOW(), NOW())
ON CONFLICT (code) DO UPDATE SET
    name = EXCLUDED.name,
    resource = EXCLUDED.resource,
    action = EXCLUDED.action,
    description = EXCLUDED.description;

INSERT INTO iam_role_permission (role_id, permission_id, created_at, updated_at)
SELECT r.role_id, p.permission_id, NOW(), NOW()
FROM iam_role r
JOIN iam_permission p ON p.code IN ('app:approvals:read', 'app:approvals:write', 'app:approvals:approve')
WHERE r.code = 'admin'
ON CONFLICT DO NOTHING;
