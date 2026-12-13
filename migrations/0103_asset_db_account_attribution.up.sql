-- 0103 数据库账号归属登记（证据完备性 P1-7，design §5.5，adr 决策 7 口径澄清）。
-- 登记表存账号名（非密钥标识，不存密码）：由 DBA/运维登记核实为 T4；
-- 平台从“会话账号（内存）+ 已解析工作负载”的共现生成 candidate 候选，
-- 候选人工确认后生效，不自动写入 confirmed。
-- 证据链路仍只留 user_hash——账号名只在采集内存阶段使用，本表是 CMDB 登记事实而非证据。
CREATE TABLE IF NOT EXISTS asset_db_account_attribution (
  id BIGSERIAL PRIMARY KEY,
  attribution_id VARCHAR(36) NOT NULL,
  integration_account_id VARCHAR(64) NOT NULL,
  region VARCHAR(64) NOT NULL,
  instance_id VARCHAR(128) NOT NULL,
  account_name VARCHAR(128) NOT NULL,
  database_name VARCHAR(128) NOT NULL DEFAULT '',
  cluster_name VARCHAR(253) NOT NULL DEFAULT '',
  namespace VARCHAR(253) NOT NULL DEFAULT '',
  workload_kind VARCHAR(64) NOT NULL DEFAULT '',
  workload_name VARCHAR(253) NOT NULL DEFAULT '',
  application_id VARCHAR(36) NOT NULL DEFAULT '',
  is_shared BOOLEAN NOT NULL DEFAULT FALSE,
  status VARCHAR(16) NOT NULL,
  source VARCHAR(32) NOT NULL,
  observation_count BIGINT NOT NULL,
  first_seen_at TIMESTAMPTZ NOT NULL,
  last_seen_at TIMESTAMPTZ NOT NULL,
  confirmed_by VARCHAR(64) NOT NULL DEFAULT '',
  confirmed_at TIMESTAMPTZ,
  note VARCHAR(512) NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS uk_asset_db_account_attribution_id ON asset_db_account_attribution(attribution_id);
-- 同一实例上同一账号归属同一工作负载只有一行（workload 空串表示尚未解析到工作负载的人工登记）。
CREATE UNIQUE INDEX IF NOT EXISTS uk_asset_db_account_attribution_identity ON asset_db_account_attribution(integration_account_id, instance_id, account_name, namespace, workload_kind, workload_name);
CREATE INDEX IF NOT EXISTS idx_asset_db_account_attribution_instance ON asset_db_account_attribution(instance_id, status, last_seen_at DESC);
CREATE INDEX IF NOT EXISTS idx_asset_db_account_attribution_status ON asset_db_account_attribution(status, last_seen_at DESC);
CREATE INDEX IF NOT EXISTS idx_asset_db_account_attribution_workload ON asset_db_account_attribution(namespace, workload_kind, workload_name);

COMMENT ON TABLE asset_db_account_attribution IS 'Database account attribution registry: DB account to owning workload/application; candidates from session-workload co-occurrence, effective after manual confirmation (evidence chain keeps only user_hash)';
