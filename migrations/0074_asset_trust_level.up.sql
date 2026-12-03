-- CMDB 可信度分级（adr-cmdb-trust-provenance 决策 2 / 迁移步骤 2）：
-- 每条资源与关系必须能回答"谁、凭什么证据、在什么级别上写入"。
-- 级别语义：T4 人工确认 / T3 基础设施观测 / T2 双渠道名称互证 / T1 单源自报 / T0 模型推断。

-- 1) 关系：可信度字段。origin 取值扩展为 manual/cloud_sync/ai_auto/inferred（应用层约束）。
ALTER TABLE asset_resource_relation ADD COLUMN IF NOT EXISTS trust_level VARCHAR(4) NOT NULL DEFAULT 'T4';
ALTER TABLE asset_resource_relation ADD COLUMN IF NOT EXISTS evidence_refs JSONB NOT NULL DEFAULT '[]'::jsonb;
ALTER TABLE asset_resource_relation ADD COLUMN IF NOT EXISTS decided_by VARCHAR(64) NOT NULL DEFAULT '';
ALTER TABLE asset_resource_relation ADD COLUMN IF NOT EXISTS automation_batch_id VARCHAR(36) NOT NULL DEFAULT '';
ALTER TABLE asset_resource_relation ADD COLUMN IF NOT EXISTS verified_at TIMESTAMPTZ;

-- 2) 资源：与关系口径统一的 trust_level（0073 的 verified/verification_source/verified_at 保持不变）。
ALTER TABLE asset_resource ADD COLUMN IF NOT EXISTS trust_level VARCHAR(4) NOT NULL DEFAULT 'T4';

COMMENT ON COLUMN asset_resource_relation.trust_level IS 'Trust level T0-T4 per adr-cmdb-trust-provenance: T4 human confirmed, T3 infrastructure observation, T2 dual-channel name corroboration, T1 single-source self-report, T0 model inference';
COMMENT ON COLUMN asset_resource_relation.evidence_refs IS 'Evidence IDs supporting this relation (max 10, aligned with dependency candidate table)';
COMMENT ON COLUMN asset_resource_relation.decided_by IS 'Operator user ID for manual decisions; empty for automated channels';
COMMENT ON COLUMN asset_resource_relation.automation_batch_id IS 'AI automation batch that created or confirmed this relation';
COMMENT ON COLUMN asset_resource_relation.verified_at IS 'When the relation last reached its current trust level';
COMMENT ON COLUMN asset_resource.trust_level IS 'Trust level T0-T4 for the resource identity claim, aligned with relation semantics';

-- 3) 存量 AI 自动边回填：能通过自动判定批次 decision_payload.auto_created_relation_ids 追溯的边，
--    此前错误地写为 origin=manual。此类边的证据为 PG application_name + SigNoz service.name
--    双渠道名称互证，按决策 1 定级 T2；verified_at 取批次创建时间（达到当前级别的时间）。
UPDATE asset_resource_relation r
SET origin = 'ai_auto',
    trust_level = 'T2',
    automation_batch_id = b.batch_id,
    verified_at = b.created_at,
    updated_at = NOW()
FROM asset_service_identity_automation b
WHERE b.decision_payload->'auto_created_relation_ids' ? r.relation_id
  AND r.origin = 'manual';

-- 4) 云同步写入的关系（attached_to 等）属于基础设施观测，定级 T3。
UPDATE asset_resource_relation
SET trust_level = 'T3', updated_at = NOW()
WHERE origin = 'cloud_sync' AND trust_level = 'T4';

-- 5) 资源级别回填：云同步资源是云平台观测（T3）；身份登记产物按验证状态定级
--    （SigNoz 第二证据互证为 T2，未验证单源自报为 T1）；手工资源保持默认 T4。
UPDATE asset_resource SET trust_level = 'T3', updated_at = NOW()
WHERE source = 'cloud_sync' AND trust_level = 'T4';

UPDATE asset_resource SET trust_level = 'T2', updated_at = NOW()
WHERE source = 'identity_registration' AND verified = TRUE AND trust_level = 'T4';

UPDATE asset_resource SET trust_level = 'T1', updated_at = NOW()
WHERE source = 'identity_registration' AND verified = FALSE AND trust_level = 'T4';
