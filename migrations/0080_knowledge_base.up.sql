-- 0080 initialize Knowledge context (batch N4a).

CREATE TABLE IF NOT EXISTS kb_document (
    id              BIGSERIAL    PRIMARY KEY,
    document_id     VARCHAR(36)  NOT NULL UNIQUE,
    title           VARCHAR(255) NOT NULL,
    summary         VARCHAR(1024) NOT NULL DEFAULT '',
    content_md      TEXT         NOT NULL DEFAULT '',
    tags            JSONB        NOT NULL DEFAULT '[]'::jsonb,
    entities        JSONB        NOT NULL DEFAULT '[]'::jsonb,
    status          VARCHAR(32)  NOT NULL DEFAULT 'draft',
    current_version INTEGER      NOT NULL DEFAULT 1,
    created_by      VARCHAR(36)  NOT NULL DEFAULT '',
    updated_by      VARCHAR(36)  NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ  NOT NULL,
    updated_at      TIMESTAMPTZ  NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_kb_document_status ON kb_document(status);
CREATE INDEX IF NOT EXISTS idx_kb_document_created_at ON kb_document(created_at);
CREATE INDEX IF NOT EXISTS idx_kb_document_tags ON kb_document USING GIN (tags);

COMMENT ON TABLE kb_document IS 'Knowledge base document: human-curated operational knowledge (markdown)';
COMMENT ON COLUMN kb_document.entities IS 'JSON array of {type,id}; type in alert/service/application';
COMMENT ON COLUMN kb_document.tags IS 'JSON array of tag strings';

CREATE TABLE IF NOT EXISTS kb_document_version (
    id              BIGSERIAL    PRIMARY KEY,
    version_id      VARCHAR(36)  NOT NULL UNIQUE,
    document_id     VARCHAR(36)  NOT NULL,
    version         INTEGER      NOT NULL,
    title           VARCHAR(255) NOT NULL,
    content_md      TEXT         NOT NULL DEFAULT '',
    tags            JSONB        NOT NULL DEFAULT '[]'::jsonb,
    change_summary  VARCHAR(512) NOT NULL DEFAULT '',
    created_by      VARCHAR(36)  NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ  NOT NULL,
    updated_at      TIMESTAMPTZ  NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_kb_document_version_doc_ver ON kb_document_version(document_id, version);

COMMENT ON TABLE kb_document_version IS 'Immutable knowledge document version snapshots';

INSERT INTO iam_permission (permission_id, code, name, resource, action, description, created_at, updated_at)
VALUES
    ('00000000-0000-0000-0001-000000000080', 'app:knowledge:read', 'Read knowledge documents', 'knowledge', 'read', 'Query and search knowledge base documents', NOW(), NOW()),
    ('00000000-0000-0000-0001-000000000081', 'app:knowledge:write', 'Write knowledge documents', 'knowledge', 'write', 'Create and update knowledge base documents', NOW(), NOW()),
    ('00000000-0000-0000-0001-000000000082', 'app:knowledge:publish', 'Publish knowledge documents', 'knowledge', 'publish', 'Publish or archive knowledge base documents', NOW(), NOW())
ON CONFLICT (code) DO UPDATE SET
    name = EXCLUDED.name,
    resource = EXCLUDED.resource,
    action = EXCLUDED.action,
    description = EXCLUDED.description,
    updated_at = NOW();

INSERT INTO iam_role_permission (role_id, permission_id, created_at, updated_at)
SELECT r.role_id, p.permission_id, NOW(), NOW()
FROM iam_role r
JOIN iam_permission p ON p.code IN ('app:knowledge:read', 'app:knowledge:write', 'app:knowledge:publish')
WHERE r.code = 'admin'
ON CONFLICT (role_id, permission_id) DO UPDATE SET updated_at = NOW();
