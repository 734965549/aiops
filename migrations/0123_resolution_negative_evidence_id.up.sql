-- 解析负样本表 last_evidence_id 保存 AI 证据业务 ID（如 ev-<uuid>，39 字符），
-- 0089 建表时设为 VARCHAR(36)，依赖负样本首次落库会因超长失败；放宽到 VARCHAR(64)。
ALTER TABLE asset_resolution_negative_sample
    ALTER COLUMN last_evidence_id TYPE VARCHAR(64);
