-- 0092 Ticket attachment metadata (batch X4).
-- 工单附件元数据；文件本体存本地磁盘（单实例 v1，诚实边界见契约），
-- 库内只存相对路径与校验信息。删除工单不级联删附件行（工单本身无删除语义）。

CREATE TABLE IF NOT EXISTS ticket_attachment (
    id BIGSERIAL PRIMARY KEY,
    attachment_id VARCHAR(36) NOT NULL UNIQUE,
    ticket_id VARCHAR(36) NOT NULL,
    filename VARCHAR(255) NOT NULL,
    content_type VARCHAR(128) NOT NULL DEFAULT '',
    size_bytes BIGINT NOT NULL DEFAULT 0,
    storage_path VARCHAR(512) NOT NULL,
    uploader_id VARCHAR(64) NOT NULL DEFAULT '',
    uploader_name VARCHAR(128) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_ticket_attachment_ticket ON ticket_attachment(ticket_id);

COMMENT ON TABLE ticket_attachment IS 'Ticket attachment metadata (batch X4): file body on local disk, DB stores relative path + uploader only';
