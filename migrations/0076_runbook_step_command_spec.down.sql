-- 回滚 0076：移除 Runbook 步骤的命令规格与介体选择器字段。
ALTER TABLE runbook_step DROP COLUMN IF EXISTS medium_selector;
ALTER TABLE runbook_step DROP COLUMN IF EXISTS command_spec_id;
