-- down migrations are manual rollback references; runner does not execute them.
ALTER TABLE audit_operation DROP COLUMN IF EXISTS entry_hash;
ALTER TABLE audit_operation DROP COLUMN IF EXISTS prev_hash;
ALTER TABLE audit_operation DROP COLUMN IF EXISTS chain_seq;
