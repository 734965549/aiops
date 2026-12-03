-- 人工回滚参考（runner 不自动执行）。
-- 注意：origin/trust_level 数据回填无法无损逆向，回滚仅删除新增列；
-- 被改写为 ai_auto 的关系不会恢复为 manual。
ALTER TABLE asset_resource DROP COLUMN IF EXISTS trust_level;
ALTER TABLE asset_resource_relation DROP COLUMN IF EXISTS verified_at;
ALTER TABLE asset_resource_relation DROP COLUMN IF EXISTS automation_batch_id;
ALTER TABLE asset_resource_relation DROP COLUMN IF EXISTS decided_by;
ALTER TABLE asset_resource_relation DROP COLUMN IF EXISTS evidence_refs;
ALTER TABLE asset_resource_relation DROP COLUMN IF EXISTS trust_level;
