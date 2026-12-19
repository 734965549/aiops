-- 回滚 0120：删除 AI 拓扑编织批次表。
-- 注意：asset_resource_relation 中 ai_run_id 引用本表 run_id 的编织边不受影响
-- （ai_run_id 是业务 ID 引用而非外键）；如需连同清理编织边，先按 ai_run_id 删除边再执行本回滚。
DROP TABLE IF EXISTS asset_topology_weave_run;
