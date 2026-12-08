-- 0090 Resource private_ip first-class column (batch W9c, adr-cmdb-trust-provenance 决策 4).
-- 私网 IP 从 labels JSONB 提升为一等列：索引支撑采集时内存阶段 IP 精确关联的高频查询。

ALTER TABLE asset_resource ADD COLUMN IF NOT EXISTS private_ip VARCHAR(45) NOT NULL DEFAULT '';

-- 存量回填：labels.private_ip 已写入的行提升为列值（hybrid/native 增强产物）。
UPDATE asset_resource SET private_ip = labels->>'private_ip'
WHERE private_ip = '' AND labels ? 'private_ip' AND labels->>'private_ip' <> '';

-- 精确匹配查询索引（空串占多数但不影响等值查询效率；行数小无需部分索引）。
CREATE INDEX IF NOT EXISTS idx_asset_resource_private_ip ON asset_resource(private_ip) WHERE private_ip <> '';

COMMENT ON COLUMN asset_resource.private_ip IS 'First-class private IPv4/IPv6 (batch W9c); extracted from labels at persistence boundary, indexed for memory-phase IP exact matching';
