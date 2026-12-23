-- 0129 down: 移除巡检建议关联与效果验证字段。
ALTER TABLE inspection_recommendation
    DROP COLUMN IF EXISTS effect_verified_at,
    DROP COLUMN IF EXISTS effect_verified_by,
    DROP COLUMN IF EXISTS effect_note,
    DROP COLUMN IF EXISTS effect_status,
    DROP COLUMN IF EXISTS knowledge_document_id,
    DROP COLUMN IF EXISTS runbook_template_id;
