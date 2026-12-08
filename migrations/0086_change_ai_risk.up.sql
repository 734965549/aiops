-- 批次 W4e：变更 AI 风险分析结论存储。
ALTER TABLE change_request ADD COLUMN IF NOT EXISTS ai_risk_analysis TEXT NOT NULL DEFAULT '';
ALTER TABLE change_request ADD COLUMN IF NOT EXISTS ai_risk_analyzed_at TIMESTAMPTZ;
