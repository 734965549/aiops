-- 0132: 发版观测快照（发版链路自动排查扩容，ops/change-contract.md §7.2）。
-- 每个发版事件一行：工作负载/Pod 健康摘要、K8s 事件、脱敏容器日志、SWR 镜像 tag 元数据。
-- 只保存 status 摘要/截断事件/脱敏日志，不保存环境变量、Secret、ConfigMap；时间戳由 Go 维护，无外键。

CREATE TABLE IF NOT EXISTS change_release_observation (
    id BIGSERIAL PRIMARY KEY,
    observation_id VARCHAR(64) NOT NULL,
    event_id VARCHAR(64) NOT NULL,
    integration_account_id VARCHAR(64) NOT NULL DEFAULT '',
    cloud_cluster_id VARCHAR(64) NOT NULL DEFAULT '',
    namespace VARCHAR(253) NOT NULL DEFAULT '',
    workload_kind VARCHAR(64) NOT NULL DEFAULT '',
    workload_name VARCHAR(253) NOT NULL DEFAULT '',
    observed_at TIMESTAMPTZ NOT NULL,
    health_status VARCHAR(32) NOT NULL,
    summary JSONB NOT NULL DEFAULT '{}'::jsonb,
    events JSONB NOT NULL DEFAULT '[]'::jsonb,
    logs JSONB NOT NULL DEFAULT '[]'::jsonb,
    images JSONB NOT NULL DEFAULT '[]'::jsonb,
    events_status VARCHAR(32) NOT NULL DEFAULT '',
    logs_status VARCHAR(32) NOT NULL DEFAULT '',
    images_status VARCHAR(32) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS uk_change_release_observation_id ON change_release_observation (observation_id);
CREATE UNIQUE INDEX IF NOT EXISTS uk_change_release_observation_event ON change_release_observation (event_id);
CREATE INDEX IF NOT EXISTS idx_change_release_observation_workload
    ON change_release_observation (cloud_cluster_id, namespace, workload_kind, workload_name, observed_at DESC);
CREATE INDEX IF NOT EXISTS idx_change_release_observation_observed_at
    ON change_release_observation (observed_at DESC);

COMMENT ON TABLE change_release_observation IS 'Release-time workload/pod health snapshot with K8s events, sanitized pod logs and SWR image metadata (ops/change-contract.md 7.2)';
