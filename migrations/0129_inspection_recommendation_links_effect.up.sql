-- 0129: 巡检建议关联 Runbook/知识库与效果验证闭环（2026-12-23）。
-- 建议可绑定处置预案模板与知识库文档；用户采纳/转执行后可回写效果验证
-- （effective/ineffective/inconclusive + 备注 + 验证人/时间）。
ALTER TABLE inspection_recommendation
    ADD COLUMN IF NOT EXISTS runbook_template_id VARCHAR(64) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS knowledge_document_id VARCHAR(64) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS effect_status VARCHAR(16) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS effect_note TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS effect_verified_by VARCHAR(64) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS effect_verified_at TIMESTAMPTZ;

COMMENT ON COLUMN inspection_recommendation.runbook_template_id IS 'Linked runbook template business ID (empty = not linked)';
COMMENT ON COLUMN inspection_recommendation.knowledge_document_id IS 'Linked knowledge document business ID (empty = not linked)';
COMMENT ON COLUMN inspection_recommendation.effect_status IS 'Verified effect: effective / ineffective / inconclusive (empty = not verified)';
COMMENT ON COLUMN inspection_recommendation.effect_note IS 'Human note recorded when verifying recommendation effect';
COMMENT ON COLUMN inspection_recommendation.effect_verified_by IS 'User ID who recorded the effect verification';
COMMENT ON COLUMN inspection_recommendation.effect_verified_at IS 'When the effect verification was recorded';
