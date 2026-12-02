-- 人工回滚参考（runner 不自动执行）。
-- 注意：别名层迁移与 source/verified/origin 回填属于数据修正，无法无损逆向，
-- 回滚仅删除新增列，不恢复被移动的数据。
ALTER TABLE asset_service_identity_candidate DROP COLUMN IF EXISTS last_verification;
ALTER TABLE asset_application DROP COLUMN IF EXISTS unverified_service_names;
ALTER TABLE asset_application DROP COLUMN IF EXISTS origin;
ALTER TABLE asset_resource DROP COLUMN IF EXISTS verified_at;
ALTER TABLE asset_resource DROP COLUMN IF EXISTS verification_source;
ALTER TABLE asset_resource DROP COLUMN IF EXISTS verified;
