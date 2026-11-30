-- 0068: 证据留存治理与 AI 分析输出独立留存（docs/AI证据驱动诊断设计.md §5.7）。
-- 证据到期/超容量只清空 payload，保留 evidence_id、hash、查询、窗口、状态等审计最小元数据。
ALTER TABLE obs_evidence_ref ADD COLUMN IF NOT EXISTS payload_purged_at TIMESTAMPTZ;
ALTER TABLE obs_evidence_ref ADD COLUMN IF NOT EXISTS payload_purge_reason VARCHAR(32) NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_obs_evidence_payload_retention
    ON obs_evidence_ref(created_at ASC) WHERE payload IS NOT NULL;

COMMENT ON COLUMN obs_evidence_ref.payload_purged_at IS 'payload 因保留期或容量预算被清理的时间；NULL 表示 payload 仍可复查或从未存在';
COMMENT ON COLUMN obs_evidence_ref.payload_purge_reason IS 'payload 清理原因：retention_expired / storage_budget';

CREATE TABLE IF NOT EXISTS ai_analysis_output (
    id BIGSERIAL PRIMARY KEY,
    output_id VARCHAR(64) NOT NULL UNIQUE,
    run_type VARCHAR(32) NOT NULL,
    run_id VARCHAR(64) NOT NULL,
    user_id VARCHAR(64) NOT NULL DEFAULT '',
    alert_id VARCHAR(64) NOT NULL DEFAULT '',
    session_id VARCHAR(64) NOT NULL DEFAULT '',
    message_id VARCHAR(64) NOT NULL DEFAULT '',
    trace_id VARCHAR(128) NOT NULL DEFAULT '',
    provider_id VARCHAR(64) NOT NULL DEFAULT '',
    provider_name VARCHAR(128) NOT NULL DEFAULT '',
    model VARCHAR(128) NOT NULL DEFAULT '',
    prompt_version VARCHAR(64) NOT NULL DEFAULT '',
    status VARCHAR(32) NOT NULL DEFAULT '',
    window_start TIMESTAMPTZ,
    window_end TIMESTAMPTZ,
    raw_output JSONB,
    raw_output_hash VARCHAR(64) NOT NULL DEFAULT '',
    final_answer JSONB,
    final_answer_hash VARCHAR(64) NOT NULL DEFAULT '',
    validation JSONB,
    evidence_refs JSONB,
    coverage JSONB,
    output_bytes INTEGER NOT NULL DEFAULT 0,
    truncated BOOLEAN NOT NULL DEFAULT FALSE,
    output_purged_at TIMESTAMPTZ,
    output_purge_reason VARCHAR(32) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS uk_ai_analysis_output_run
    ON ai_analysis_output(run_type, run_id);

CREATE INDEX IF NOT EXISTS idx_ai_analysis_output_alert
    ON ai_analysis_output(alert_id, created_at DESC) WHERE alert_id <> '';

CREATE INDEX IF NOT EXISTS idx_ai_analysis_output_session
    ON ai_analysis_output(session_id, created_at DESC) WHERE session_id <> '';

CREATE INDEX IF NOT EXISTS idx_ai_analysis_output_retention
    ON ai_analysis_output(created_at ASC) WHERE raw_output IS NOT NULL OR final_answer IS NOT NULL;

COMMENT ON TABLE ai_analysis_output IS 'AI 分析原始结构化输出、服务端最终回答与校验结果独立留存；不保存 Prompt 明文或凭据';
COMMENT ON COLUMN ai_analysis_output.run_type IS 'analyze_alert / chat_message';
COMMENT ON COLUMN ai_analysis_output.run_id IS 'analyze_alert 的 conversation_id 或 chat_message 的 assistant message_id';
COMMENT ON COLUMN ai_analysis_output.raw_output IS '模型最终结构化输出的原始 JSON；非法/无模型输出或到期清理后为 NULL';
COMMENT ON COLUMN ai_analysis_output.final_answer IS '服务端校验与确定性覆盖后的最终回答 JSON；到期清理后为 NULL';
COMMENT ON COLUMN ai_analysis_output.validation IS '服务端引用校验结果，只含计数、字段与证据 ID，不含原文';
COMMENT ON COLUMN ai_analysis_output.evidence_refs IS '本轮输入证据 ID 与状态；payload hash 留存于 obs_evidence_ref 供回放 join 校验';
COMMENT ON COLUMN ai_analysis_output.coverage IS '本轮证据覆盖度 profile 结果（如有）';
COMMENT ON COLUMN ai_analysis_output.output_bytes IS '清理前 raw_output 与 final_answer 的原始字节数';
COMMENT ON COLUMN ai_analysis_output.output_purge_reason IS '内容清理原因：retention_expired / storage_budget';
