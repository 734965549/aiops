-- 0088 Knowledge enhancement (batch W8a): categories, document category, feedback counters.

CREATE TABLE IF NOT EXISTS kb_category (
    id          BIGSERIAL    PRIMARY KEY,
    category_id VARCHAR(36)  NOT NULL UNIQUE,
    name        VARCHAR(128) NOT NULL UNIQUE,
    description VARCHAR(512) NOT NULL DEFAULT '',
    enabled     BOOLEAN      NOT NULL DEFAULT TRUE,
    sort_order  INTEGER      NOT NULL DEFAULT 0,
    created_by  VARCHAR(36)  NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ  NOT NULL,
    updated_at  TIMESTAMPTZ  NOT NULL
);

COMMENT ON TABLE kb_category IS 'Knowledge document categories (batch W8a); managed list, documents reference by name';

ALTER TABLE kb_document ADD COLUMN IF NOT EXISTS category VARCHAR(128) NOT NULL DEFAULT '';
ALTER TABLE kb_document ADD COLUMN IF NOT EXISTS useful_count INTEGER NOT NULL DEFAULT 0;
ALTER TABLE kb_document ADD COLUMN IF NOT EXISTS not_useful_count INTEGER NOT NULL DEFAULT 0;

CREATE INDEX IF NOT EXISTS idx_kb_document_category ON kb_document(category);

COMMENT ON COLUMN kb_document.category IS 'Category name referencing kb_category.name; empty = uncategorized';
COMMENT ON COLUMN kb_document.useful_count IS 'User feedback: useful votes (batch W8a)';
COMMENT ON COLUMN kb_document.not_useful_count IS 'User feedback: not useful votes (batch W8a)';

-- 预置分类种子（幂等）：对齐运维知识常见分类。
INSERT INTO kb_category (category_id, name, description, sort_order, created_at, updated_at)
VALUES
    ('00000000-0000-0000-0002-000000000001', 'runbook', 'Standard operating procedures and runbooks', 10, NOW(), NOW()),
    ('00000000-0000-0000-0002-000000000002', 'postmortem', 'Incident postmortems and lessons learned', 20, NOW(), NOW()),
    ('00000000-0000-0000-0002-000000000003', 'architecture', 'Architecture and system design notes', 30, NOW(), NOW()),
    ('00000000-0000-0000-0002-000000000004', 'troubleshooting', 'Troubleshooting guides and FAQs', 40, NOW(), NOW())
ON CONFLICT (name) DO NOTHING;
