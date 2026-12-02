-- Slice 5：服务身份 AI 自动判定批次。自动产物以批次为准，支持审计与一键回滚。
CREATE TABLE IF NOT EXISTS asset_service_identity_automation (
  id BIGSERIAL PRIMARY KEY,
  batch_id VARCHAR(36) NOT NULL,
  identity_id VARCHAR(36) NOT NULL,
  identity_name VARCHAR(255) NOT NULL,
  status VARCHAR(32) NOT NULL,
  decision_payload JSONB NOT NULL,
  application_id VARCHAR(36),
  resource_id VARCHAR(36),
  error_message TEXT,
  created_by VARCHAR(64) NOT NULL,
  rolled_back_by VARCHAR(64),
  rolled_back_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS uk_asset_service_identity_automation_id ON asset_service_identity_automation(batch_id);
CREATE INDEX IF NOT EXISTS idx_asset_service_identity_automation_identity ON asset_service_identity_automation(identity_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_asset_service_identity_automation_status ON asset_service_identity_automation(status, created_at DESC);

COMMENT ON TABLE asset_service_identity_automation IS 'AI dual-model service identity judgment batches and rollback metadata';
