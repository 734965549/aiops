DELETE FROM iam_role_permission WHERE permission_id IN (
    SELECT permission_id FROM iam_permission WHERE code IN ('app:changes:read', 'app:changes:write')
);
DELETE FROM iam_permission WHERE code IN ('app:changes:read', 'app:changes:write');
DROP TABLE IF EXISTS change_event;
DROP TABLE IF EXISTS change_request;
