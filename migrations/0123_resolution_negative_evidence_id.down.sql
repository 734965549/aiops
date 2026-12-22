-- 人工回滚参考：若已写入超过 36 字符的 evidence ID，需先确认可截断/清理再执行。
ALTER TABLE asset_resolution_negative_sample
    ALTER COLUMN last_evidence_id TYPE VARCHAR(36);
