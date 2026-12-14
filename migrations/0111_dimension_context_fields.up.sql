-- 0111 全局维度上下文字段（docs/adr-global-context-switcher.md 决策 1，批次 L4c-1）。
-- asset_application 增加 business_line/cluster 锚点字段（人工维护的自由文本维度）；
-- change_request 增加 business_line/environment/cluster 拷贝字段——创建/更新时从关联应用
-- 快照拷贝（snapshot 语义，应用后续改维度不回溯历史变更单）。
-- 存量 change_request 行以哨兵值 'unknown' 回填（列默认值即回填）：
-- 记录不因筛选静默消失、可被显式筛选，且不伪造 prod 等真实环境归属（证据链诚实原则）。
ALTER TABLE asset_application ADD COLUMN IF NOT EXISTS business_line VARCHAR(128) NOT NULL DEFAULT '';
ALTER TABLE asset_application ADD COLUMN IF NOT EXISTS cluster VARCHAR(128) NOT NULL DEFAULT '';

ALTER TABLE change_request ADD COLUMN IF NOT EXISTS business_line VARCHAR(128) NOT NULL DEFAULT 'unknown';
ALTER TABLE change_request ADD COLUMN IF NOT EXISTS environment VARCHAR(64) NOT NULL DEFAULT 'unknown';
ALTER TABLE change_request ADD COLUMN IF NOT EXISTS cluster VARCHAR(128) NOT NULL DEFAULT 'unknown';

CREATE INDEX IF NOT EXISTS idx_asset_application_business_line ON asset_application (business_line);
CREATE INDEX IF NOT EXISTS idx_change_request_environment ON change_request (environment);
CREATE INDEX IF NOT EXISTS idx_change_request_business_line ON change_request (business_line);
