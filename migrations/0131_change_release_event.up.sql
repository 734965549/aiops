-- 0131: 发版事件接入（ops/change-contract.md §7，docs/ai-landing/phase-3-change-relation.md 步骤 12.2）。
-- 发版事件只记录事实，不承载审批；CCE 只读采集自动生成，手工补录兜底。
-- 时间戳由 Go 程序维护，无数据库默认值/触发器；不加数据库外键，幂等由唯一索引与仓储事务保证。

CREATE TABLE IF NOT EXISTS change_release_event (
    id BIGSERIAL PRIMARY KEY,
    event_id VARCHAR(64) NOT NULL,
    source_id VARCHAR(64) NOT NULL,
    external_id VARCHAR(255) NOT NULL,
    application_id VARCHAR(64) NOT NULL DEFAULT '',
    service_name VARCHAR(253) NOT NULL,
    environment VARCHAR(64) NOT NULL DEFAULT '',
    cluster_id VARCHAR(64) NOT NULL DEFAULT '',
    namespace VARCHAR(253) NOT NULL DEFAULT '',
    workload_kind VARCHAR(64) NOT NULL DEFAULT '',
    workload_name VARCHAR(253) NOT NULL DEFAULT '',
    images_before JSONB NOT NULL DEFAULT '[]'::jsonb,
    images_after JSONB NOT NULL DEFAULT '[]'::jsonb,
    kind VARCHAR(32) NOT NULL,
    started_at TIMESTAMPTZ NOT NULL,
    finished_at TIMESTAMPTZ,
    status VARCHAR(32) NOT NULL,
    operator_name VARCHAR(128) NOT NULL DEFAULT '',
    commit_id VARCHAR(64) NOT NULL DEFAULT '',
    change_url VARCHAR(512) NOT NULL DEFAULT '',
    change_id VARCHAR(64) NOT NULL DEFAULT '',
    origin VARCHAR(32) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS uk_change_release_event_id ON change_release_event (event_id);
CREATE UNIQUE INDEX IF NOT EXISTS uk_change_release_event_source_external ON change_release_event (source_id, external_id);
CREATE INDEX IF NOT EXISTS idx_change_release_event_service_time ON change_release_event (service_name, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_change_release_event_env_time ON change_release_event (environment, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_change_release_event_workload ON change_release_event (cluster_id, namespace, workload_kind, workload_name);
CREATE INDEX IF NOT EXISTS idx_change_release_event_started_at ON change_release_event (started_at DESC);

COMMENT ON TABLE change_release_event IS 'Release fact events detected from CCE workloads or manually backfilled (ops/change-contract.md 7)';

-- 采集器每轮保存的当前生效工作负载状态：回滚切换识别与 StatefulSet/DaemonSet 无历史回补时的逐轮比对基准。
-- images/image_digests 只保存镜像引用与运行摘要，不保存环境变量/Secret/ConfigMap。
CREATE TABLE IF NOT EXISTS change_release_workload_state (
    id BIGSERIAL PRIMARY KEY,
    integration_account_id VARCHAR(64) NOT NULL,
    region VARCHAR(64) NOT NULL,
    cloud_cluster_id VARCHAR(64) NOT NULL,
    namespace VARCHAR(253) NOT NULL,
    workload_kind VARCHAR(64) NOT NULL,
    workload_name VARCHAR(253) NOT NULL,
    active_revision VARCHAR(64) NOT NULL DEFAULT '',
    active_replicaset VARCHAR(253) NOT NULL DEFAULT '',
    images JSONB NOT NULL DEFAULT '[]'::jsonb,
    image_digests JSONB NOT NULL DEFAULT '[]'::jsonb,
    observed_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS uk_change_release_workload_state_identity
    ON change_release_workload_state (integration_account_id, region, cloud_cluster_id, namespace, workload_kind, workload_name);
CREATE INDEX IF NOT EXISTS idx_change_release_workload_state_cluster
    ON change_release_workload_state (integration_account_id, region, cloud_cluster_id);

COMMENT ON TABLE change_release_workload_state IS 'Latest observed CCE workload state used by release event detection for rollback and StatefulSet/DaemonSet comparison';

-- 采集租约与最近成功时间：多实例部署只允许一个实例采集；last_success_at 供页面/AI 判断数据是否过期。
CREATE TABLE IF NOT EXISTS change_release_sync_lease (
    id BIGSERIAL PRIMARY KEY,
    source_id VARCHAR(64) NOT NULL UNIQUE,
    owner_id VARCHAR(128) NOT NULL,
    lease_until TIMESTAMPTZ NOT NULL,
    last_success_at TIMESTAMPTZ,
    last_error VARCHAR(512) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_change_release_sync_lease_until
    ON change_release_sync_lease (lease_until);

COMMENT ON TABLE change_release_sync_lease IS 'Single-instance lease and freshness state for CCE release event collector';

-- CCE 观测工作负载自动登记为服务（asset_resource source=cce_observation）的幂等唯一键。
-- 与 0026 云同步部分唯一索引并行，互不干扰（source 不同）。
CREATE UNIQUE INDEX IF NOT EXISTS idx_asset_resource_cce_workload_key
    ON asset_resource(integration_account_id, cloud_resource_type, cloud_resource_id, region)
    WHERE source = 'cce_observation' AND cloud_resource_id <> '';
