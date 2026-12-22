-- 解析负样本表 integration_account_id 保存接入账号业务 ID（格式 acc-<uuid>，40 字符），
-- 0089 建表时设为 VARCHAR(36)，依赖负样本首次落库会因超长失败；与 0117/0123 同口径放宽到 VARCHAR(64)。
ALTER TABLE asset_resolution_negative_sample
    ALTER COLUMN integration_account_id TYPE VARCHAR(64);
