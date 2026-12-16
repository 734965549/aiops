-- 0114 执行编排条件表达式（批次 L5e，ops/execution-contract.md §3.6）。
-- runbook_step.condition_expr / exec_step.condition_expr：闭集声明式 JSON（pkg/stepcond 语法），
-- 空对象 {} = 无条件执行。条件只影响调度（false/求值出错 → 步骤 skipped），永不进入命令构造。
-- 列名用 condition_expr 而非 condition：避开 SQL 标准关键字 CONDITION，裸 DDL 与手写 SQL 均无需引号。
-- 步骤状态 skipped 无需约束迁移（status 列为 VARCHAR 无 CHECK 约束）。
ALTER TABLE runbook_step ADD COLUMN IF NOT EXISTS condition_expr JSONB NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE exec_step ADD COLUMN IF NOT EXISTS condition_expr JSONB NOT NULL DEFAULT '{}'::jsonb;
