-- 0076: Runbook 步骤绑定受控命令规格与介体选择器（Runbook→Agent 展开前置）。
-- command_spec_id 引用 exec_command_spec（跨上下文弱引用，应用层校验存在性，不加外键）；
-- medium_selector 为 JSON 对象 {medium_type, environment, capabilities[]}，可空表示不指定。
ALTER TABLE runbook_step ADD COLUMN IF NOT EXISTS command_spec_id VARCHAR(64) NOT NULL DEFAULT '';
ALTER TABLE runbook_step ADD COLUMN IF NOT EXISTS medium_selector JSONB NOT NULL DEFAULT '{}'::jsonb;

COMMENT ON COLUMN runbook_step.command_spec_id IS 'Controlled command spec business id (exec_command_spec), empty = not agent-dispatchable';
COMMENT ON COLUMN runbook_step.medium_selector IS 'Medium selection criteria {medium_type, environment, capabilities} for agent expansion';
