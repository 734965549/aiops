-- 0082 initialize Incident context (batch W3a).
-- 事件管理：告警升格、处置协同、复盘沉淀（信息架构 §4.3.4）。

CREATE TABLE IF NOT EXISTS incident (
    id                  BIGSERIAL    PRIMARY KEY,
    incident_id         VARCHAR(36)  NOT NULL UNIQUE,
    title               VARCHAR(255) NOT NULL,
    summary             TEXT         NOT NULL DEFAULT '',
    severity            VARCHAR(16)  NOT NULL DEFAULT 'p2',
    impact_scope        TEXT         NOT NULL DEFAULT '',
    status              VARCHAR(32)  NOT NULL DEFAULT 'open',
    commander_id        VARCHAR(36)  NOT NULL DEFAULT '',
    commander_name      VARCHAR(128) NOT NULL DEFAULT '',
    root_cause          TEXT         NOT NULL DEFAULT '',
    resolution_summary  TEXT         NOT NULL DEFAULT '',
    postmortem_conclusion TEXT       NOT NULL DEFAULT '',
    postmortem_action_items TEXT     NOT NULL DEFAULT '',
    postmortem_at       TIMESTAMPTZ,
    resolved_at         TIMESTAMPTZ,
    creator_id          VARCHAR(36)  NOT NULL DEFAULT '',
    creator_name        VARCHAR(128) NOT NULL DEFAULT '',
    created_at          TIMESTAMPTZ  NOT NULL,
    updated_at          TIMESTAMPTZ  NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_incident_status ON incident(status);
CREATE INDEX IF NOT EXISTS idx_incident_severity ON incident(severity);
CREATE INDEX IF NOT EXISTS idx_incident_created_at ON incident(created_at);

COMMENT ON TABLE incident IS 'Incident: escalated alert handling with postmortem knowledge precipitation';
COMMENT ON COLUMN incident.status IS 'open|mitigating|resolved|postmortem';
COMMENT ON COLUMN incident.postmortem_action_items IS 'Postmortem action items (newline separated text in v1)';

CREATE TABLE IF NOT EXISTS incident_link (
    id              BIGSERIAL    PRIMARY KEY,
    incident_id     VARCHAR(36)  NOT NULL,
    object_type     VARCHAR(32)  NOT NULL,
    object_id       VARCHAR(64)  NOT NULL,
    created_by      VARCHAR(36)  NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ  NOT NULL,
    updated_at      TIMESTAMPTZ  NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_incident_link_uniq ON incident_link(incident_id, object_type, object_id);

COMMENT ON TABLE incident_link IS 'Polymorphic incident links; object_type in alert|change|execution|ticket';

CREATE TABLE IF NOT EXISTS incident_event (
    id              BIGSERIAL    PRIMARY KEY,
    event_id        VARCHAR(36)  NOT NULL UNIQUE,
    incident_id     VARCHAR(36)  NOT NULL,
    event_type      VARCHAR(32)  NOT NULL,
    actor_id        VARCHAR(36)  NOT NULL DEFAULT '',
    actor_name      VARCHAR(128) NOT NULL DEFAULT '',
    message         TEXT         NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ  NOT NULL,
    updated_at      TIMESTAMPTZ  NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_incident_event_incident ON incident_event(incident_id, created_at);

COMMENT ON TABLE incident_event IS 'Incident own timeline events (created/transition/root_cause/resolution/postmortem); merged view aggregates linked alert timelines at read time';

INSERT INTO iam_permission (permission_id, code, name, resource, action, description, created_at, updated_at)
VALUES
    ('00000000-0000-0000-0001-000000000086', 'app:incidents:read', 'Read incidents', 'incidents', 'read', 'Query incident lists and details', NOW(), NOW()),
    ('00000000-0000-0000-0001-000000000087', 'app:incidents:write', 'Write incidents', 'incidents', 'write', 'Create/update incidents, transition status, manage links', NOW(), NOW()),
    ('00000000-0000-0000-0001-000000000088', 'app:incidents:postmortem', 'Publish incident postmortem', 'incidents', 'postmortem', 'Publish incident postmortem and knowledge precipitation', NOW(), NOW())
ON CONFLICT (code) DO UPDATE SET
    name = EXCLUDED.name,
    resource = EXCLUDED.resource,
    action = EXCLUDED.action,
    description = EXCLUDED.description,
    updated_at = NOW();

INSERT INTO iam_role_permission (role_id, permission_id, created_at, updated_at)
SELECT r.role_id, p.permission_id, NOW(), NOW()
FROM iam_role r
JOIN iam_permission p ON p.code IN ('app:incidents:read', 'app:incidents:write', 'app:incidents:postmortem')
WHERE r.code = 'admin'
ON CONFLICT DO NOTHING;
