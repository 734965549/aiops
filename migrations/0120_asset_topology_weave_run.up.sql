-- AI 拓扑编织批次表（adr-huawei-native-first-sync §3.5，W3）。
-- 编织批次是独立审计实体：输入规模、模型、token 消耗、产出边数分级统计全量登记，
-- run_id 被 asset_resource_relation.ai_run_id 引用（0119），支撑按批次审计/回滚/decay 扫描。
-- 不复用 asset_service_identity_automation——该表是逐身份判定行，编织是批次级运行记录。
CREATE TABLE IF NOT EXISTS asset_topology_weave_run (
    id                    BIGSERIAL    PRIMARY KEY,
    run_id                VARCHAR(36)  NOT NULL,
    trigger_type          VARCHAR(16)  NOT NULL,
    status                VARCHAR(16)  NOT NULL DEFAULT 'running',
    provider_id           VARCHAR(64)  NOT NULL DEFAULT '',
    model                 VARCHAR(128) NOT NULL DEFAULT '',
    -- 输入规模与成本：resource_count 参与编织的活跃云资源总数；
    -- batch_count 计划批次数（按账号+Region 分区再按 batch_size 切块）；
    -- batches_capped 因 max_batches 成本上限未执行的批次数——成本纪律的可审计证据。
    resource_count        INT          NOT NULL DEFAULT 0,
    batch_count           INT          NOT NULL DEFAULT 0,
    batches_completed     INT          NOT NULL DEFAULT 0,
    batches_failed        INT          NOT NULL DEFAULT 0,
    batches_capped        INT          NOT NULL DEFAULT 0,
    tokens_used           INT          NOT NULL DEFAULT 0,
    -- 产出边按信任级分级统计（verified→T3/inferred→T1/hypothesis→T0 映射见 0119）。
    edges_verified        INT          NOT NULL DEFAULT 0,
    edges_inferred        INT          NOT NULL DEFAULT 0,
    edges_hypothesis      INT          NOT NULL DEFAULT 0,
    -- edges_dropped_invalid 结构化解析通过但语义非法被丢弃的提议边数
    -- （未知 resource_id/自环/非法类型——幻觉噪声的量化指标）；
    -- edges_conflict_yield 与 manual/cloud_sync/ai_auto 高权威边冲突让步的边数；
    -- edges_already_present 重复提议既有 ai_weave 边（不重写，原批次归属不变）。
    edges_dropped_invalid INT          NOT NULL DEFAULT 0,
    edges_conflict_yield  INT          NOT NULL DEFAULT 0,
    edges_already_present INT          NOT NULL DEFAULT 0,
    message               VARCHAR(512) NOT NULL DEFAULT '',
    triggered_by          VARCHAR(64)  NOT NULL DEFAULT '',
    started_at            TIMESTAMPTZ  NOT NULL,
    finished_at           TIMESTAMPTZ  NULL,
    created_at            TIMESTAMPTZ  NOT NULL,
    updated_at            TIMESTAMPTZ  NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS uk_asset_topology_weave_run_id ON asset_topology_weave_run(run_id);
CREATE INDEX IF NOT EXISTS idx_asset_topology_weave_run_created ON asset_topology_weave_run(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_asset_topology_weave_run_status ON asset_topology_weave_run(status) WHERE status = 'running';

COMMENT ON TABLE asset_topology_weave_run IS 'AI topology weave batch runs: input scale, model, token cost, tiered edge output stats (adr-huawei-native-first-sync W3)';
COMMENT ON COLUMN asset_topology_weave_run.trigger_type IS 'manual or periodic';
COMMENT ON COLUMN asset_topology_weave_run.batches_capped IS 'batches skipped by max_batches cost cap; auditable evidence of cost discipline';
COMMENT ON COLUMN asset_topology_weave_run.edges_conflict_yield IS 'proposed edges yielding to higher-authority manual/cloud_sync/ai_auto edges on the same pair+type';
