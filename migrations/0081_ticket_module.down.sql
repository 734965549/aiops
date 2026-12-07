-- down reference only (manual rollback; runner does not execute down files).
DELETE FROM iam_role_permission WHERE permission_id IN (
    '00000000-0000-0000-0001-000000000083',
    '00000000-0000-0000-0001-000000000084',
    '00000000-0000-0000-0001-000000000085');
DELETE FROM iam_permission WHERE permission_id IN (
    '00000000-0000-0000-0001-000000000083',
    '00000000-0000-0000-0001-000000000084',
    '00000000-0000-0000-0001-000000000085');
DROP TABLE IF EXISTS ticket_link;
DROP TABLE IF EXISTS ticket_comment;
DROP TABLE IF EXISTS ticket_participant;
DROP TABLE IF EXISTS ticket;
