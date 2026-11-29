-- 0066: 证据-主体关联表（docs/AI证据驱动诊断设计.md §5.1）。
-- 一条证据可关联多个主体（alert / ai_session / ai_message / analysis_run / asset_resource），
-- 应用层保证完整性，不建数据库外键；重复关联按唯一索引幂等忽略。
CREATE TABLE IF NOT EXISTS obs_evidence_link (
    id BIGSERIAL PRIMARY KEY,
    link_id VARCHAR(64) NOT NULL UNIQUE,
    evidence_id VARCHAR(64) NOT NULL,
    subject_type VARCHAR(32) NOT NULL,
    subject_id VARCHAR(64) NOT NULL,
    relation VARCHAR(32) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS uk_obs_evidence_link_natural
    ON obs_evidence_link(evidence_id, subject_type, subject_id, relation);

CREATE INDEX IF NOT EXISTS idx_obs_evidence_link_subject
    ON obs_evidence_link(subject_type, subject_id);

CREATE INDEX IF NOT EXISTS idx_obs_evidence_link_evidence
    ON obs_evidence_link(evidence_id);

COMMENT ON TABLE obs_evidence_link IS '证据与业务主体的关联：evidence_id -> subject_type + subject_id + relation';
COMMENT ON COLUMN obs_evidence_link.link_id IS '对外业务 ID，evl-*';
COMMENT ON COLUMN obs_evidence_link.subject_type IS 'alert / ai_session / ai_message / analysis_run / asset_resource';
COMMENT ON COLUMN obs_evidence_link.relation IS '关联语义：supporting（支撑事实/推断）/ missing（缺失引用）/ context（上下文触发）等';
