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

-- 链校验端点权限（仅 admin，含篡改证据语义，不授予普通只读角色）。
INSERT INTO iam_permission (permission_id, code, name, resource, action, description, created_at, updated_at)
VALUES
    ('00000000-0000-0000-0001-000000000079', 'app:audits:verify', 'Verify audit hash chain', 'audits', 'verify', 'Run hash chain verification over audit entries', NOW(), NOW())
ON CONFLICT (code) DO UPDATE SET
    name = EXCLUDED.name,
    description = EXCLUDED.description,
    updated_at = NOW();

INSERT INTO iam_role_permission (role_id, permission_id, created_at, updated_at)
SELECT r.role_id, p.permission_id, NOW(), NOW()
FROM iam_role r
JOIN iam_permission p ON p.code = 'app:audits:verify'
WHERE r.code = 'admin'
ON CONFLICT (role_id, permission_id) DO UPDATE SET updated_at = NOW();
