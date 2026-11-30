-- 人工回滚参考：删除 AI 分析输出表，并移除证据 payload 清理元数据列。
DROP TABLE IF EXISTS ai_analysis_output;
ALTER TABLE obs_evidence_ref DROP COLUMN IF EXISTS payload_purge_reason;
ALTER TABLE obs_evidence_ref DROP COLUMN IF EXISTS payload_purged_at;
