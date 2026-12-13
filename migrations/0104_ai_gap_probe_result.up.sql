-- 0104 证据缺口治理（证据完备性 P2-1，design §9 闭环 C）。
-- ai_gap_probe_result：周期探测的最新结果，按 (probe_type, target_key) 每目标一行 upsert 保界——
-- v1 不保留探测历史（行数有界优先），probed_at 为最近一次探测时间；
-- 探测失败以 status=error 如实记录，不伪装成"无缺口"。
CREATE TABLE IF NOT EXISTS ai_gap_probe_result (
  id BIGSERIAL PRIMARY KEY,
  probe_result_id VARCHAR(36) NOT NULL,
  probe_type VARCHAR(64) NOT NULL,
  target_key VARCHAR(512) NOT NULL,
  gap_code VARCHAR(64) NOT NULL DEFAULT '',
  status VARCHAR(16) NOT NULL,
  detail JSONB,
  probed_at TIMESTAMPTZ NOT NULL,
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS uk_ai_gap_probe_result_id ON ai_gap_probe_result(probe_result_id);
CREATE UNIQUE INDEX IF NOT EXISTS uk_ai_gap_probe_result_target ON ai_gap_probe_result(probe_type, target_key);
CREATE INDEX IF NOT EXISTS idx_ai_gap_probe_result_gap ON ai_gap_probe_result(gap_code, status, probed_at DESC);
CREATE INDEX IF NOT EXISTS idx_ai_gap_probe_result_probed_at ON ai_gap_probe_result(probed_at DESC);

COMMENT ON TABLE ai_gap_probe_result IS 'Evidence gap probe latest results per (probe_type, target_key); upsert-bounded, no probe history in v1; probe failures recorded as status=error (P2-1 closed loop C)';

-- 缺口聚合视图只读权限（仅 admin，含全平台数据源覆盖面语义）。
INSERT INTO iam_permission (permission_id, code, name, resource, action, description, created_at, updated_at)
VALUES
    ('00000000-0000-0000-0001-000000000104', 'app:ai:evidence-gaps:read', 'Read evidence gap aggregation', 'ai', 'evidence-gaps:read', 'Query evidence gap aggregation summary/details and probe states (evidence completeness P2-1)', NOW(), NOW())
ON CONFLICT (code) DO UPDATE SET
    name = EXCLUDED.name,
    description = EXCLUDED.description,
    updated_at = NOW();

INSERT INTO iam_role_permission (role_id, permission_id, created_at, updated_at)
SELECT r.role_id, p.permission_id, NOW(), NOW()
FROM iam_role r
JOIN iam_permission p ON p.code = 'app:ai:evidence-gaps:read'
WHERE r.code = 'admin'
ON CONFLICT (role_id, permission_id) DO UPDATE SET updated_at = NOW();
