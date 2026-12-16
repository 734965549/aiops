-- 回滚 0117：恢复 credential_id 为 VARCHAR(36)。
-- 注意：若已存在 dbcred-<uuid> 等超过 36 字符的登记，回滚会失败；需先删除或改写超长行。

ALTER TABLE asset_db_direct_credential
    ALTER COLUMN credential_id TYPE VARCHAR(36);
