-- 0098 ai memory pgvector embedding (batch 14A).
-- 向量增强为可选路径（ops/ai-contract.md：数据规模或召回质量证明必要时启用）——
-- pgvector 扩展不可用时迁移不得阻塞：DO 块捕获异常降级，列仅在扩展存在时创建。
-- 运行期启动探测 information_schema 决定向量/关键词路径（fail-soft 语义闭环）。

-- 扩展创建：权限不足或服务器未安装 pgvector 均吞掉异常记 WARNING。
DO $$
BEGIN
    CREATE EXTENSION IF NOT EXISTS vector;
EXCEPTION WHEN OTHERS THEN
    RAISE WARNING 'pgvector extension unavailable, vector memory retrieval disabled: %', SQLERRM;
END $$;

-- embedding 列（vector 类型依赖扩展存在）；model/embedded_at 标量列不依赖扩展恒创建。
-- 无量纲 vector 声明（pgvector 0.5+）：记忆案例量级（百~千行/用户）下暴力余弦扫描
-- 代价可忽略，无需 ivfflat/hnsw 索引（索引才要求定维列）；换嵌入模型/调维度免重建列。
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'vector') THEN
        ALTER TABLE ai_memory_case ADD COLUMN IF NOT EXISTS embedding vector;
        COMMENT ON COLUMN ai_memory_case.embedding IS 'pgvector embedding of summary+keywords+recommendations (batch 14A); NULL = not yet embedded or vector path unavailable';
    ELSE
        RAISE WARNING 'ai_memory_case.embedding column skipped: pgvector extension missing';
    END IF;
END $$;

ALTER TABLE ai_memory_case ADD COLUMN IF NOT EXISTS embedding_model VARCHAR(128) NOT NULL DEFAULT '';
ALTER TABLE ai_memory_case ADD COLUMN IF NOT EXISTS embedded_at TIMESTAMPTZ;

COMMENT ON COLUMN ai_memory_case.embedding_model IS 'model used for embedding write; dimension change requires re-embed (batch 14A)';
COMMENT ON COLUMN ai_memory_case.embedded_at IS 'last embedding write time; stale when content updated (batch 14A)';
