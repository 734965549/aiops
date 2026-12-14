-- 0111 down：人工回滚参考，不由 runner 自动执行。
DROP INDEX IF EXISTS idx_change_request_business_line;
DROP INDEX IF EXISTS idx_change_request_environment;
DROP INDEX IF EXISTS idx_asset_application_business_line;

ALTER TABLE change_request DROP COLUMN IF EXISTS cluster;
ALTER TABLE change_request DROP COLUMN IF EXISTS environment;
ALTER TABLE change_request DROP COLUMN IF EXISTS business_line;

ALTER TABLE asset_application DROP COLUMN IF EXISTS cluster;
ALTER TABLE asset_application DROP COLUMN IF EXISTS business_line;
