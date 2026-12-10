-- 0094 cloud_run_command medium integration account binding (batch 9).
-- cloud_run_command 介体代表"某云账号某 region 的命令执行域"：平台直连 worker
-- 经 integration_account_id 解出 AK/SK 调华为 COC 执行；目标实例由任务/步骤参数指定。
-- 非 cloud_run_command 类型介体该列恒空（语义不适用，不做跨类型约束）。

ALTER TABLE exec_medium
    ADD COLUMN IF NOT EXISTS integration_account_id VARCHAR(64) NOT NULL DEFAULT '';

COMMENT ON COLUMN exec_medium.integration_account_id IS 'cloud_run_command medium bound integration account (batch 9); empty for other medium types';
