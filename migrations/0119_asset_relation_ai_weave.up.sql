-- AI 拓扑编织边模型增量（adr-huawei-native-first-sync §3.4，W1）：
-- 复用既有 asset_resource_relation（Origin/TrustLevel/EvidenceRefs 已存在），
-- 增量补齐编织专属字段。信任级三档（verified/inferred/hypothesis）不新增平行列，
-- 按文档化映射复用 trust_level：verified→T3、inferred→T1、hypothesis→T0
-- （映射评审见 docs/asset-dependency-candidate-discovery.md §13）。

-- 1) confidence：AI 自报置信度 0–1（应用层校验范围），三档粗粒度之外的细粒度信号。
--    可空——非编织边（manual/cloud_sync/ai_auto/inferred 确定性通道）无置信度语义，
--    NULL 与合法的 0 值区分。
ALTER TABLE asset_resource_relation ADD COLUMN IF NOT EXISTS confidence DOUBLE PRECISION;

-- 2) reasoning_summary：AI 推理摘要（≤200 字符，应用层按字符截断兜底），
--    供人审与 decay 解释；非编织边为空串。
ALTER TABLE asset_resource_relation ADD COLUMN IF NOT EXISTS reasoning_summary VARCHAR(200) NOT NULL DEFAULT '';

-- 3) ai_run_id：产出该边的编织批次业务 ID；空串=非编织产物。
--    不复用 automation_batch_id——该列语义绑定服务身份自动判定批次表，
--    编织批次（W3）是独立审计实体，混用会造成多态引用歧义。
ALTER TABLE asset_resource_relation ADD COLUMN IF NOT EXISTS ai_run_id VARCHAR(36) NOT NULL DEFAULT '';

-- 4) 按批次回滚/审计/decay 扫描都按 ai_run_id 过滤；空串占绝对多数，用部分索引。
CREATE INDEX IF NOT EXISTS idx_asset_resource_relation_ai_run_id
    ON asset_resource_relation(ai_run_id) WHERE ai_run_id <> '';

COMMENT ON COLUMN asset_resource_relation.confidence IS 'AI-reported confidence 0-1 for ai_weave edges; NULL for non-weave edges where confidence is meaningless';
COMMENT ON COLUMN asset_resource_relation.reasoning_summary IS 'AI reasoning digest (max 200 chars, app-layer truncation) for human review and decay explanation';
COMMENT ON COLUMN asset_resource_relation.ai_run_id IS 'Weave batch business ID that produced this edge; empty for non-weave edges';
