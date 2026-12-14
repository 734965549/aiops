-- 0107 down: 人工回滚参考（runner 不自动执行）。
DELETE FROM iam_role_permission WHERE permission_id IN (SELECT permission_id FROM iam_permission WHERE code = 'app:identity:mfa:reset');
DELETE FROM iam_permission WHERE code = 'app:identity:mfa:reset';
DROP TABLE IF EXISTS iam_user_mfa_backup_code;
DROP TABLE IF EXISTS iam_user_mfa;
