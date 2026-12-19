-- 人工回滚参考（runner 不自动执行）。
-- 仅删除新增列与索引；origin=ai_weave 的边不回滚（编织 worker W3 才产出，回滚时应已先行清理）。
DROP INDEX IF EXISTS idx_asset_resource_relation_ai_run_id;
ALTER TABLE asset_resource_relation DROP COLUMN IF EXISTS ai_run_id;
ALTER TABLE asset_resource_relation DROP COLUMN IF EXISTS reasoning_summary;
ALTER TABLE asset_resource_relation DROP COLUMN IF EXISTS confidence;
