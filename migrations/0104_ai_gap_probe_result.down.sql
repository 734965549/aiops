-- 0104 回滚参考（runner 不自动执行 down）。
DELETE FROM iam_role_permission WHERE permission_id IN (SELECT permission_id FROM iam_permission WHERE code = 'app:ai:evidence-gaps:read');
DELETE FROM iam_permission WHERE code = 'app:ai:evidence-gaps:read';
DROP TABLE IF EXISTS ai_gap_probe_result;
