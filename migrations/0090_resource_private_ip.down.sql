-- 0090 down reference (manual rollback): private_ip column.
-- 注意：列值在回填/持续写入后与 labels 可能存在分叉（列是权威），删除列不丢失 labels 中的原始数据。
DROP INDEX IF EXISTS idx_asset_resource_private_ip;
ALTER TABLE asset_resource DROP COLUMN IF EXISTS private_ip;
