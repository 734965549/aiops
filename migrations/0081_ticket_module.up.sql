-- 0081 initialize Ticket context (batch W2a).
-- 工单与协同：告警处理/变更审批/问题跟进的统一协同载体（需求文档 §4.8）。

CREATE TABLE IF NOT EXISTS ticket (
    id              BIGSERIAL    PRIMARY KEY,
    ticket_id       VARCHAR(36)  NOT NULL UNIQUE,
    title           VARCHAR(255) NOT NULL,
    description     TEXT         NOT NULL DEFAULT '',
    category        VARCHAR(32)  NOT NULL DEFAULT 'general',
    priority        VARCHAR(16)  NOT NULL DEFAULT 'medium',
    status          VARCHAR(32)  NOT NULL DEFAULT 'open',
    creator_id      VARCHAR(36)  NOT NULL DEFAULT '',
    creator_name    VARCHAR(128) NOT NULL DEFAULT '',
    assignee_id     VARCHAR(36)  NOT NULL DEFAULT '',
    assignee_name   VARCHAR(128) NOT NULL DEFAULT '',
    resolved_at     TIMESTAMPTZ,
    closed_at       TIMESTAMPTZ,
    created_at      TIMESTAMPTZ  NOT NULL,
    updated_at      TIMESTAMPTZ  NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_ticket_status ON ticket(status);
CREATE INDEX IF NOT EXISTS idx_ticket_assignee ON ticket(assignee_id);
CREATE INDEX IF NOT EXISTS idx_ticket_creator ON ticket(creator_id);
CREATE INDEX IF NOT EXISTS idx_ticket_created_at ON ticket(created_at);

COMMENT ON TABLE ticket IS 'Ticket: unified collaboration carrier for alert handling/change approval/issue tracking';
COMMENT ON COLUMN ticket.category IS 'general|alert|change|incident|problem';
COMMENT ON COLUMN ticket.status IS 'open|in_progress|resolved|closed';

CREATE TABLE IF NOT EXISTS ticket_participant (
    id              BIGSERIAL    PRIMARY KEY,
    ticket_id       VARCHAR(36)  NOT NULL,
    user_id         VARCHAR(36)  NOT NULL,
    display_name    VARCHAR(128) NOT NULL DEFAULT '',
    role            VARCHAR(16)  NOT NULL DEFAULT 'participant',
    created_at      TIMESTAMPTZ  NOT NULL,
    updated_at      TIMESTAMPTZ  NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_ticket_participant_uniq ON ticket_participant(ticket_id, user_id, role);

COMMENT ON TABLE ticket_participant IS 'Ticket participants/watchers; role in participant|watcher';

CREATE TABLE IF NOT EXISTS ticket_comment (
    id              BIGSERIAL    PRIMARY KEY,
    comment_id      VARCHAR(36)  NOT NULL UNIQUE,
    ticket_id       VARCHAR(36)  NOT NULL,
    author_id       VARCHAR(36)  NOT NULL DEFAULT '',
    author_name     VARCHAR(128) NOT NULL DEFAULT '',
    content         TEXT         NOT NULL,
    created_at      TIMESTAMPTZ  NOT NULL,
    updated_at      TIMESTAMPTZ  NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_ticket_comment_ticket ON ticket_comment(ticket_id, created_at);

COMMENT ON TABLE ticket_comment IS 'Ticket comments (immutable once created; no edit in v1)';

CREATE TABLE IF NOT EXISTS ticket_link (
    id              BIGSERIAL    PRIMARY KEY,
    ticket_id       VARCHAR(36)  NOT NULL,
    object_type     VARCHAR(32)  NOT NULL,
    object_id       VARCHAR(64)  NOT NULL,
    created_by      VARCHAR(36)  NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ  NOT NULL,
    updated_at      TIMESTAMPTZ  NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_ticket_link_uniq ON ticket_link(ticket_id, object_type, object_id);

COMMENT ON TABLE ticket_link IS 'Polymorphic ticket-object links; object_type in alert|resource|execution|change|incident';

INSERT INTO iam_permission (permission_id, code, name, resource, action, description, created_at, updated_at)
VALUES
    ('00000000-0000-0000-0001-000000000083', 'app:tickets:read', 'Read tickets', 'tickets', 'read', 'Query ticket lists and details', NOW(), NOW()),
    ('00000000-0000-0000-0001-000000000084', 'app:tickets:write', 'Write tickets', 'tickets', 'write', 'Create/update tickets, comment, transition status', NOW(), NOW()),
    ('00000000-0000-0000-0001-000000000085', 'app:tickets:assign', 'Assign tickets', 'tickets', 'assign', 'Assign ticket owner and manage participants', NOW(), NOW())
ON CONFLICT (code) DO UPDATE SET
    name = EXCLUDED.name,
    resource = EXCLUDED.resource,
    action = EXCLUDED.action,
    description = EXCLUDED.description,
    updated_at = NOW();

INSERT INTO iam_role_permission (role_id, permission_id, created_at, updated_at)
SELECT r.role_id, p.permission_id, NOW(), NOW()
FROM iam_role r
JOIN iam_permission p ON p.code IN ('app:tickets:read', 'app:tickets:write', 'app:tickets:assign')
WHERE r.code = 'admin'
ON CONFLICT DO NOTHING;
