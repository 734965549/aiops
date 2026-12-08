DELETE FROM iam_role_permission WHERE permission_id IN (
    SELECT permission_id FROM iam_permission WHERE code IN ('app:approvals:read', 'app:approvals:write', 'app:approvals:approve')
);
DELETE FROM iam_permission WHERE code IN ('app:approvals:read', 'app:approvals:write', 'app:approvals:approve');
DROP TABLE IF EXISTS approval_step;
DROP TABLE IF EXISTS approval_request;
