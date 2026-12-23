-- 巡检趋势分析 + 结构化解决方案（2026-12-23）。
-- inspection_finding.evidence_details：随发现持久化脱敏证据摘要快照
-- （指标曲线采样点/统计/拓扑上下文），供前端详情抽屉直接渲染趋势与阈值带。
-- inspection_recommendation：新增结构化方案字段（步骤/影响/验证/回滚/预期效果）。
ALTER TABLE inspection_finding
    ADD COLUMN IF NOT EXISTS evidence_details JSONB NOT NULL DEFAULT '[]'::jsonb;

ALTER TABLE inspection_recommendation
    ADD COLUMN IF NOT EXISTS steps JSONB NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS impact TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS verification TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS rollback TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS expected_effect TEXT NOT NULL DEFAULT '';

COMMENT ON COLUMN inspection_finding.evidence_details IS 'JSON array of evidence summary snapshots (series points, stats, topology context) for finding detail charts';
COMMENT ON COLUMN inspection_recommendation.steps IS 'JSON array of ordered remediation/optimization steps';
COMMENT ON COLUMN inspection_recommendation.impact IS 'Expected impact and risk constraints of applying the recommendation';
COMMENT ON COLUMN inspection_recommendation.verification IS 'How to verify the effect after applying the recommendation';
COMMENT ON COLUMN inspection_recommendation.rollback IS 'Rollback plan if the change causes regressions';
COMMENT ON COLUMN inspection_recommendation.expected_effect IS 'Expected measurable effect of the recommendation';
