-- down reference only (manual rollback; runner does not execute down files).
DELETE FROM iam_role_permission WHERE permission_id IN (
    '00000000-0000-0000-0001-000000000086',
    '00000000-0000-0000-0001-000000000087',
    '00000000-0000-0000-0001-000000000088');
DELETE FROM iam_permission WHERE permission_id IN (
    '00000000-0000-0000-0001-000000000086',
    '00000000-0000-0000-0001-000000000087',
    '00000000-0000-0000-0001-000000000088');
DROP TABLE IF EXISTS incident_event;
DROP TABLE IF EXISTS incident_link;
DROP TABLE IF EXISTS incident;
