-- 0079 audit_operation hash chain columns (batch N3).
-- 只新增列与索引；存量行回填由 cmd/audit-verify -backfill 执行（Go 侧 canonical JSON
-- 无法在 SQL 迁移中确定性复现，见 ops/audit-contract.md §8）。

ALTER TABLE audit_operation ADD COLUMN IF NOT EXISTS chain_seq BIGINT;
ALTER TABLE audit_operation ADD COLUMN IF NOT EXISTS prev_hash VARCHAR(64) NOT NULL DEFAULT '';
ALTER TABLE audit_operation ADD COLUMN IF NOT EXISTS entry_hash VARCHAR(64) NOT NULL DEFAULT '';

CREATE UNIQUE INDEX IF NOT EXISTS idx_audit_operation_chain_seq ON audit_operation(chain_seq) WHERE chain_seq IS NOT NULL;

COMMENT ON COLUMN audit_operation.chain_seq IS '哈希链顺序号（写入时单调递增，独立于 id）';
COMMENT ON COLUMN audit_operation.prev_hash IS '链上前一条 entry_hash；链首为空串';
COMMENT ON COLUMN audit_operation.entry_hash IS 'sha256(resource_type|resource_id|action|user_id|payload-canonical-json|created_at-utc-rfc3339nano|prev_hash)';
