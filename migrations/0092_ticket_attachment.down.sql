-- 0092 down: drop ticket attachment metadata table.
-- 注意：磁盘上的附件文件不由此脚本清理（应用层/运维手动处置）。
DROP TABLE IF EXISTS ticket_attachment;
