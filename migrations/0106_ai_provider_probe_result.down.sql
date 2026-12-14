ALTER TABLE ai_provider DROP COLUMN IF EXISTS last_probe_latency_ms;
ALTER TABLE ai_provider DROP COLUMN IF EXISTS last_probe_detail;
ALTER TABLE ai_provider DROP COLUMN IF EXISTS last_probe_ok;
ALTER TABLE ai_provider DROP COLUMN IF EXISTS last_probe_at;
