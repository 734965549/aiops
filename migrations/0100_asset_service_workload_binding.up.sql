-- 0100 服务名-工作负载机器观测绑定（证据完备性 P1-3，adr-cmdb-trust-provenance 决策 7）。
-- 来源是 OTel Collector k8sattributes 处理器给遥测打的 k8s.* 资源属性：由平台侧补充，不是应用自报，
-- 因此与人工维护的 observability_service_names 别名分开存放，不复用、不覆盖别名表。
-- 一行 = 某 SigNoz 账号内某 service.name 在某工作负载上被观测到；每次扫描累加观测计数并刷新 last_seen_at。
CREATE TABLE IF NOT EXISTS asset_service_workload_binding (
  id BIGSERIAL PRIMARY KEY,
  binding_id VARCHAR(36) NOT NULL,
  integration_account_id VARCHAR(64) NOT NULL,
  service_name VARCHAR(256) NOT NULL,
  cluster_name VARCHAR(253) NOT NULL,
  namespace VARCHAR(253) NOT NULL,
  workload_kind VARCHAR(64) NOT NULL,
  workload_name VARCHAR(253) NOT NULL,
  source VARCHAR(32) NOT NULL,
  observation_count BIGINT NOT NULL,
  first_seen_at TIMESTAMPTZ NOT NULL,
  last_seen_at TIMESTAMPTZ NOT NULL,
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS uk_asset_service_workload_binding_id ON asset_service_workload_binding(binding_id);
-- 同一账号内同一 service.name 在同一工作负载上只有一行（cluster_name 空串表示遥测没有 k8s.cluster.name）。
CREATE UNIQUE INDEX IF NOT EXISTS uk_asset_service_workload_binding_identity ON asset_service_workload_binding(integration_account_id, service_name, cluster_name, namespace, workload_kind, workload_name);
-- 诊断按工作负载反查服务名。
CREATE INDEX IF NOT EXISTS idx_asset_service_workload_binding_workload ON asset_service_workload_binding(namespace, workload_kind, workload_name, last_seen_at DESC);
CREATE INDEX IF NOT EXISTS idx_asset_service_workload_binding_last_seen ON asset_service_workload_binding(last_seen_at);

COMMENT ON TABLE asset_service_workload_binding IS 'Machine-observed service.name to Kubernetes workload binding from k8sattributes resource attributes; separate from manually maintained service aliases';
