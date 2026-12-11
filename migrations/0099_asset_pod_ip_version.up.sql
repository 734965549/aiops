-- 0099 Pod IP 时间版本清单（证据完备性 P1-2，design §5.3，adr-cmdb-trust-provenance 决策 7）。
-- 每行是“某 Pod 在某个 IP 上存活的一段时间”：IP 变化或 Pod 消失即关闭旧版本，不覆盖旧区间。
-- 诊断按 pod_ip + 会话采样时间命中版本，得到工作负载；同一 IP 同一时刻命中多行视为歧义，不归属。
-- Pod IP 与 ECS 私网 IP 同属基础设施资产属性（不是客户端 IP 证据）；不存 Pod 环境变量/secret/configmap。
CREATE TABLE IF NOT EXISTS asset_pod_ip_version (
  id BIGSERIAL PRIMARY KEY,
  version_id VARCHAR(36) NOT NULL,
  integration_account_id VARCHAR(64) NOT NULL,
  cluster_resource_id VARCHAR(36) NOT NULL,
  cloud_cluster_id VARCHAR(128) NOT NULL,
  namespace VARCHAR(253) NOT NULL,
  pod_name VARCHAR(253) NOT NULL,
  pod_uid VARCHAR(64) NOT NULL,
  pod_ip VARCHAR(64) NOT NULL,
  node_name VARCHAR(253) NOT NULL,
  workload_kind VARCHAR(64) NOT NULL,
  workload_name VARCHAR(253) NOT NULL,
  first_seen_at TIMESTAMPTZ NOT NULL,
  last_seen_at TIMESTAMPTZ NOT NULL,
  deleted_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS uk_asset_pod_ip_version_id ON asset_pod_ip_version(version_id);
-- 每个 Pod 同一时刻最多一个未关闭版本，保证并发 worker 不会产生重复开放区间。
CREATE UNIQUE INDEX IF NOT EXISTS uk_asset_pod_ip_version_open ON asset_pod_ip_version(cluster_resource_id, pod_uid) WHERE deleted_at IS NULL;
-- 诊断命中：账号内按 IP 与时间区间查找。
CREATE INDEX IF NOT EXISTS idx_asset_pod_ip_version_ip_time ON asset_pod_ip_version(integration_account_id, pod_ip, first_seen_at, last_seen_at);
CREATE INDEX IF NOT EXISTS idx_asset_pod_ip_version_cluster_seen ON asset_pod_ip_version(cluster_resource_id, last_seen_at DESC);
-- 保留期清理扫描。
CREATE INDEX IF NOT EXISTS idx_asset_pod_ip_version_last_seen ON asset_pod_ip_version(last_seen_at);

COMMENT ON TABLE asset_pod_ip_version IS 'Pod IP time-versioned inventory from CCE Kubernetes API; new version on IP change, closed (deleted_at) when the pod disappears; retention-purged';
