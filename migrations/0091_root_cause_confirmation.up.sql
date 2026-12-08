-- 0091 Root cause human confirmation (batch W10c, P0-3 legacy).
-- 根因人工确认通道：确认人/时间落库；confirmed 状态机语义仍属证据自动分类，
-- 人工确认是独立治理维度，不回写诊断结构。

CREATE TABLE IF NOT EXISTS ai_root_cause_confirmation (
    id BIGSERIAL PRIMARY KEY,
    confirmation_id VARCHAR(36) NOT NULL UNIQUE,
    alert_id VARCHAR(36) NOT NULL,
    root_cause_code VARCHAR(128) NOT NULL DEFAULT '',
    root_cause_statement TEXT NOT NULL DEFAULT '',
    evidence_refs JSONB NOT NULL DEFAULT '[]'::jsonb,
    note TEXT NOT NULL DEFAULT '',
    status VARCHAR(16) NOT NULL DEFAULT 'active',
    confirmed_by VARCHAR(64) NOT NULL DEFAULT '',
    confirmed_by_name VARCHAR(128) NOT NULL DEFAULT '',
    confirmed_at TIMESTAMPTZ NOT NULL,
    revoked_by VARCHAR(64) NOT NULL DEFAULT '',
    revoked_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_ai_rc_confirmation_alert ON ai_root_cause_confirmation(alert_id, status);

COMMENT ON TABLE ai_root_cause_confirmation IS 'Root cause human confirmations (batch W10c): alert-scoped, snapshot of confirmed root cause, active/revoked lifecycle';
