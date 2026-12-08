-- 0088 down reference (manual rollback): knowledge enhancement.
ALTER TABLE kb_document DROP COLUMN IF EXISTS category;
ALTER TABLE kb_document DROP COLUMN IF EXISTS useful_count;
ALTER TABLE kb_document DROP COLUMN IF EXISTS not_useful_count;
DROP TABLE IF EXISTS kb_category;
