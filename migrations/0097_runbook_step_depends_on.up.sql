-- 0097 runbook step depends_on (batch 13 cross-medium DAG).
-- 模板级依赖声明：元素为同模板内步骤 step_order（int 序引用——步骤 step_id 是服务端生成的
-- UUID，作者编写时无法引用，故模板层以 step_order 声明，展开时重映射为物化步骤 ID）。
-- 空数组语义按模板整体分两种——
-- 模板内无任何声明时按 step_order 合成线性链（legacy 桥，展开时处理非数据回填），
-- 有声明时未声明步骤为根节点（并行入口）。环/未知引用校验在应用层（写时+展开时双层）。

ALTER TABLE runbook_step
    ADD COLUMN IF NOT EXISTS depends_on JSONB NOT NULL DEFAULT '[]'::jsonb;

COMMENT ON COLUMN runbook_step.depends_on IS 'template-level dependency step_orders within same template (batch 13); empty = root in DAG template or linear-chain synthesis in legacy template';
