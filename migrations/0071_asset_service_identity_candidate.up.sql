-- 证据驱动的服务身份候选；自动收录不是权威资产，一键登记后才创建业务应用/资源。
CREATE TABLE IF NOT EXISTS asset_service_identity_candidate (
  id BIGSERIAL PRIMARY KEY,
  identity_id VARCHAR(36) NOT NULL,
  identity_name VARCHAR(255) NOT NULL,
  status VARCHAR(16) NOT NULL,
  evidence_refs JSONB NOT NULL,
  first_seen_at TIMESTAMPTZ NOT NULL,
  last_seen_at TIMESTAMPTZ NOT NULL,
  observation_count INTEGER NOT NULL,
  registered_application_id VARCHAR(36),
  registered_resource_id VARCHAR(36),
  registered_by VARCHAR(64),
  registered_at TIMESTAMPTZ,
  ignored_by VARCHAR(64),
  ignored_at TIMESTAMPTZ,
  ignore_reason VARCHAR(256),
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS uk_asset_service_identity_candidate_id ON asset_service_identity_candidate(identity_id);
CREATE UNIQUE INDEX IF NOT EXISTS uk_asset_service_identity_candidate_name ON asset_service_identity_candidate(identity_name);
CREATE INDEX IF NOT EXISTS idx_asset_service_identity_candidate_status_seen ON asset_service_identity_candidate(status, last_seen_at DESC, id DESC);

COMMENT ON TABLE asset_service_identity_candidate IS 'Evidence-driven service identity candidates observed in postgres sessions; one-click registration required before asset materialization';
