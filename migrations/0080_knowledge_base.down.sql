-- down migrations are manual rollback references; runner does not execute them.
DROP TABLE IF EXISTS kb_document_version;
DROP TABLE IF EXISTS kb_document;
DELETE FROM iam_role_permission WHERE permission_id IN (
    '00000000-0000-0000-0001-000000000080',
    '00000000-0000-0000-0001-000000000081',
    '00000000-0000-0000-0001-000000000082');
DELETE FROM iam_permission WHERE permission_id IN (
    '00000000-0000-0000-0001-000000000080',
    '00000000-0000-0000-0001-000000000081',
    '00000000-0000-0000-0001-000000000082');
