-- 0094 down: drop integration account binding column.
ALTER TABLE exec_medium DROP COLUMN IF EXISTS integration_account_id;
