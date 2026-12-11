-- 0099 down reference (manual rollback): Pod IP 时间版本清单。
-- 注意：清单是可重建的观测缓存（来自 CCE Kubernetes API），删除后重新启用 worker 即可重建；历史诊断证据只记录匹配结果，不依赖本表。
DROP TABLE IF EXISTS asset_pod_ip_version;
