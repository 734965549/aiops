-- 0077: Notification 限界上下文初始化（通道、模板、发送记录）。
-- v1 通道类型仅 webhook/wecom_bot 真实落地，dingtalk/feishu/email/slack 枚举预留显式 unsupported。
-- 发送语义：同步直发 + 失败记录 + 手动重发；无自动重试 worker（登记后续）。

CREATE TABLE IF NOT EXISTS notification_channel (
    id              BIGSERIAL       PRIMARY KEY,
    channel_id      VARCHAR(64)     NOT NULL UNIQUE,
    name            VARCHAR(128)    NOT NULL,
    channel_type    VARCHAR(32)     NOT NULL,
    endpoint        TEXT            NOT NULL,
    secret_ref      VARCHAR(255)    NOT NULL DEFAULT '',
    enabled         BOOLEAN         NOT NULL DEFAULT TRUE,
    timeout_seconds INT             NOT NULL DEFAULT 10,
    description     VARCHAR(512)    NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ     NOT NULL,
    updated_at      TIMESTAMPTZ     NOT NULL
);

COMMENT ON TABLE notification_channel IS 'Notification delivery channels (webhook/wecom_bot v1; endpoint stores webhook URL which for bot types is itself a credential)';
COMMENT ON COLUMN notification_channel.endpoint IS 'Webhook URL or delivery endpoint; treated as credential material for bot types, never logged or returned in full after create';
COMMENT ON COLUMN notification_channel.secret_ref IS 'Optional reference to external secret material (signing secret etc), never the secret itself';

CREATE INDEX IF NOT EXISTS idx_notification_channel_type ON notification_channel (channel_type);
CREATE INDEX IF NOT EXISTS idx_notification_channel_enabled ON notification_channel (enabled);

CREATE TABLE IF NOT EXISTS notification_template (
    id              BIGSERIAL       PRIMARY KEY,
    template_id     VARCHAR(64)     NOT NULL UNIQUE,
    name            VARCHAR(128)    NOT NULL,
    channel_type    VARCHAR(32)     NOT NULL,
    title_template  TEXT            NOT NULL,
    body_template   TEXT            NOT NULL,
    enabled         BOOLEAN         NOT NULL DEFAULT TRUE,
    description     VARCHAR(512)    NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ     NOT NULL,
    updated_at      TIMESTAMPTZ     NOT NULL
);

COMMENT ON TABLE notification_template IS 'Notification content templates with {placeholder} syntax rendered per send';
COMMENT ON COLUMN notification_template.channel_type IS 'Channel type this template targets; empty-compatible rendering only within matching type';

CREATE TABLE IF NOT EXISTS notification_message (
    id              BIGSERIAL       PRIMARY KEY,
    message_id      VARCHAR(64)     NOT NULL UNIQUE,
    channel_id      VARCHAR(64)     NOT NULL,
    template_id     VARCHAR(64)     NOT NULL DEFAULT '',
    receiver        VARCHAR(255)    NOT NULL DEFAULT '',
    title           VARCHAR(512)    NOT NULL DEFAULT '',
    content         TEXT            NOT NULL DEFAULT '',
    status          VARCHAR(32)     NOT NULL DEFAULT 'pending',
    attempts        INT             NOT NULL DEFAULT 0,
    max_attempts    INT             NOT NULL DEFAULT 1,
    last_error      VARCHAR(1024)   NOT NULL DEFAULT '',
    source_type     VARCHAR(64)     NOT NULL DEFAULT 'manual',
    source_id       VARCHAR(64)     NOT NULL DEFAULT '',
    sent_at         TIMESTAMPTZ,
    created_at      TIMESTAMPTZ     NOT NULL,
    updated_at      TIMESTAMPTZ     NOT NULL
);

COMMENT ON TABLE notification_message IS 'Delivery records; status pending/sending/success/failed; v1 max_attempts=1 (manual resend creates new attempt on same row)';
COMMENT ON COLUMN notification_message.content IS 'Rendered body after template substitution and redaction; never contains channel credentials';
COMMENT ON COLUMN notification_message.source_type IS 'manual/test/inspection_recommendation/...; future event types registered in contract';

CREATE INDEX IF NOT EXISTS idx_notification_message_status ON notification_message (status);
CREATE INDEX IF NOT EXISTS idx_notification_message_channel ON notification_message (channel_id);
CREATE INDEX IF NOT EXISTS idx_notification_message_source ON notification_message (source_type, source_id);
CREATE INDEX IF NOT EXISTS idx_notification_message_created ON notification_message (created_at DESC);

-- 权限种子：notifications 读写/管理/发送
INSERT INTO iam_permission (permission_id, code, name, resource, action, description, created_at, updated_at)
VALUES
    ('00000000-0000-0000-0001-000000000072', 'app:notifications:read', 'Read notification resources', 'notifications', 'read', 'Read channels, templates and delivery records', NOW(), NOW()),
    ('00000000-0000-0000-0001-000000000073', 'app:notifications:manage', 'Manage notification resources', 'notifications', 'manage', 'Create, update, enable or disable channels and templates', NOW(), NOW()),
    ('00000000-0000-0000-0001-000000000074', 'app:notifications:send', 'Send notifications', 'notifications', 'send', 'Trigger test sends and manual resend of delivery records', NOW(), NOW())
ON CONFLICT (code) DO UPDATE SET
    name = EXCLUDED.name,
    resource = EXCLUDED.resource,
    action = EXCLUDED.action,
    description = EXCLUDED.description;

-- admin 角色绑定
INSERT INTO iam_role_permission (role_id, permission_id, created_at, updated_at)
SELECT r.role_id, p.permission_id, NOW(), NOW()
FROM iam_role r
JOIN iam_permission p ON p.code IN (
    'app:notifications:read',
    'app:notifications:manage',
    'app:notifications:send'
)
WHERE r.code = 'admin'
ON CONFLICT DO NOTHING;
