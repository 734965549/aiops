-- 0096 cross-medium DAG orchestration (batch 13).
-- 跨介体 DAG 编排的两根数据模型支柱：
--   1. exec_step.medium_id —— 步骤级介体绑定（原介质是任务级单值，跨介体必须逐步承载）；
--      步骤执行模式按步骤介体实时派生（agent=lease 路径 / adapter=平台 worker 路径）。
--   2. exec_step.depends_on —— 依赖图快照（JSON 数组，元素为同任务内物化步骤 step_id）；
--      空数组语义按任务来源分两种：legacy 顺序任务在展开时合成线性链后物化（列内恒显式），
--      DAG 模板未声明依赖的步骤为根节点（列内空数组=根）。消费方不区分来源——
--      列内值即完整依赖事实。

ALTER TABLE exec_step
    ADD COLUMN IF NOT EXISTS medium_id VARCHAR(36) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS depends_on JSONB NOT NULL DEFAULT '[]'::jsonb;

COMMENT ON COLUMN exec_step.medium_id IS 'step-level medium binding (batch 13); empty only for rows predating migration backfill';
COMMENT ON COLUMN exec_step.depends_on IS 'materialized dependency step_ids within same task (batch 13); empty array = root';

-- 回填：现存步骤 medium_id 继承任务介质（跨介体前任务级介质即步骤介质）；
-- depends_on 按 step_order 合成线性链（现存任务全是顺序语义——legacy 桥的数据层形态）。
UPDATE exec_step s
SET medium_id = t.medium_id
FROM exec_task t
WHERE s.task_id = t.task_id AND s.medium_id = '';

-- 相位内合成（关键正确性）：回滚步骤绝不依赖正向步骤——fail-fast 后从未运行的
-- 正向 pending 步骤若成为回滚依赖，回滚链将永远阻塞。正/回滚各自独立成链。
UPDATE exec_step s
SET depends_on = jsonb_build_array(prev.step_id)
FROM exec_step prev
WHERE s.task_id = prev.task_id
  AND s.phase = prev.phase
  AND prev.step_order = (
      SELECT max(p2.step_order) FROM exec_step p2
      WHERE p2.task_id = s.task_id AND p2.phase = s.phase AND p2.step_order < s.step_order
  )
  AND s.depends_on = '[]'::jsonb;

CREATE INDEX IF NOT EXISTS idx_exec_step_medium_status ON exec_step(medium_id, status);
