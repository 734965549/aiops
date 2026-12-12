-- 0100 down reference (manual rollback): 服务名-工作负载机器观测绑定。
-- 注意：绑定是可重建的观测缓存（来自 SigNoz k8sattributes 资源属性），删除后重新启用扫描即可重建；历史诊断证据只记录当时的比对结论。
DROP TABLE IF EXISTS asset_service_workload_binding;
