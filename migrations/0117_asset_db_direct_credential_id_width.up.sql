-- 0117 放宽数据库只读直连凭据业务 ID 列宽。
-- 0105 建表时 credential_id 为 VARCHAR(36)，但应用层生成格式是 dbcred-<uuid>（43 字符），
-- 导致任何首次登记都在真实 PostgreSQL 上以 SQLSTATE 22001 失败。
-- 放宽到 VARCHAR(64)，保留 dbcred- 前缀语义并为后续业务 ID 形态留出余量。

ALTER TABLE asset_db_direct_credential
    ALTER COLUMN credential_id TYPE VARCHAR(64);
