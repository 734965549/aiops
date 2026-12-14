-- 0106: AI provider 连通性探测结果持久化（验收 9.7.16 健康状态展示）。
-- last_probe_at/last_probe_ok 可空：NULL 表示从未探测（区别于探测失败）；
-- detail 已是脱敏错误类别（probe 层 sanitize），latency 为毫秒。
-- 探测结果属运行时健康信号，不进 upsert 路径，由专用 UpdateProbeResult 维护。
ALTER TABLE ai_provider ADD COLUMN IF NOT EXISTS last_probe_at TIMESTAMPTZ;
ALTER TABLE ai_provider ADD COLUMN IF NOT EXISTS last_probe_ok BOOLEAN;
ALTER TABLE ai_provider ADD COLUMN IF NOT EXISTS last_probe_detail VARCHAR(256) NOT NULL DEFAULT '';
ALTER TABLE ai_provider ADD COLUMN IF NOT EXISTS last_probe_latency_ms BIGINT NOT NULL DEFAULT 0;
