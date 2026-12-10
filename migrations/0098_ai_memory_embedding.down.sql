-- 0098 down: drop embedding columns (extension intentionally left in place — shared server resource).
ALTER TABLE ai_memory_case DROP COLUMN IF EXISTS embedding;
ALTER TABLE ai_memory_case DROP COLUMN IF EXISTS embedding_model;
ALTER TABLE ai_memory_case DROP COLUMN IF EXISTS embedded_at;
