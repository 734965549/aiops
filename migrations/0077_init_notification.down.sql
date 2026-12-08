-- 0077 down: drop notification tables and permission seeds (manual rollback reference).
DELETE FROM iam_role_permission WHERE permission_id IN (SELECT permission_id FROM iam_permission WHERE code IN ('app:notifications:read','app:notifications:manage','app:notifications:send'));
DELETE FROM iam_permission WHERE code IN ('app:notifications:read','app:notifications:manage','app:notifications:send');
DROP TABLE IF EXISTS notification_message;
DROP TABLE IF EXISTS notification_template;
DROP TABLE IF EXISTS notification_channel;
