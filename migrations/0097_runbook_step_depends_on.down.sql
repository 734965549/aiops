-- 0097 down：人工回滚参考。
ALTER TABLE runbook_step DROP COLUMN IF EXISTS depends_on;
