-- 证据驱动的服务-数据库依赖候选；自动候选不是权威拓扑，确认后才创建手工关系。
CREATE TABLE IF NOT EXISTS asset_dependency_candidate (
  id BIGSERIAL PRIMARY KEY,
  candidate_id VARCHAR(36) NOT NULL,
  source_resource_id VARCHAR(36) NOT NULL,
  target_resource_id VARCHAR(36) NOT NULL,
  relation_type VARCHAR(32) NOT NULL,
  status VARCHAR(16) NOT NULL,
  confidence VARCHAR(16) NOT NULL,
  evidence_refs JSONB NOT NULL,
  first_seen_at TIMESTAMPTZ NOT NULL,
  last_seen_at TIMESTAMPTZ NOT NULL,
  observation_count INTEGER NOT NULL,
  source_types JSONB NOT NULL,
  conflict_reason TEXT,
  confirmed_relation_id VARCHAR(36),
  confirmed_by VARCHAR(64),
  confirmed_at TIMESTAMPTZ,
  rejected_by VARCHAR(64),
  rejected_at TIMESTAMPTZ,
  reject_reason TEXT,
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS uk_asset_dependency_candidate_id ON asset_dependency_candidate(candidate_id);
CREATE UNIQUE INDEX IF NOT EXISTS uk_asset_dependency_candidate_pair ON asset_dependency_candidate(source_resource_id, target_resource_id, relation_type);
CREATE INDEX IF NOT EXISTS idx_asset_dependency_candidate_status_seen ON asset_dependency_candidate(status, last_seen_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_asset_dependency_candidate_target ON asset_dependency_candidate(target_resource_id);
CREATE INDEX IF NOT EXISTS idx_asset_dependency_candidate_source ON asset_dependency_candidate(source_resource_id);

COMMENT ON TABLE asset_dependency_candidate IS 'Evidence-driven service-to-database dependency candidates; manual confirmation required before topology materialization';
