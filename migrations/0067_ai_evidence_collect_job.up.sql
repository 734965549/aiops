-- 0067: 告警触发证据采集作业（docs/AI证据驱动诊断设计.md §6.3，P1-2）。
-- 告警 firing 入队（幂等键 = 告警 + 生命周期 + 发生批次 + 采集器模板 + 采集时机），
-- 后台 worker 异步执行，告警接入主链路不被慢采集阻塞。
-- 查询参数在入队时冻结（query_params），不受告警后续变更影响。
CREATE TABLE IF NOT EXISTS ai_evidence_collect_job (
    id BIGSERIAL PRIMARY KEY,
    job_id VARCHAR(64) NOT NULL UNIQUE,
    alert_id VARCHAR(64) NOT NULL,
    lifecycle_seq INTEGER NOT NULL,
    occurrence_count INTEGER NOT NULL,
    collector VARCHAR(64) NOT NULL,
    timing VARCHAR(32) NOT NULL,
    dedup_key VARCHAR(255) NOT NULL UNIQUE,
    query_params JSONB,
    status VARCHAR(16) NOT NULL DEFAULT 'pending',
    reason VARCHAR(512) NOT NULL DEFAULT '',
    evidence_id VARCHAR(64) NOT NULL DEFAULT '',
    attempts INTEGER NOT NULL DEFAULT 0,
    run_after TIMESTAMPTZ,
    started_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_ai_evidence_collect_job_pending
    ON ai_evidence_collect_job(status, run_after) WHERE status IN ('pending', 'running');

CREATE INDEX IF NOT EXISTS idx_ai_evidence_collect_job_alert
    ON ai_evidence_collect_job(alert_id, collector, created_at DESC);

COMMENT ON TABLE ai_evidence_collect_job IS '告警触发证据采集作业：入队幂等、异步执行、状态落库';
COMMENT ON COLUMN ai_evidence_collect_job.collector IS '采集器模板版本，例如 postgres_activity.v1';
COMMENT ON COLUMN ai_evidence_collect_job.timing IS '采集时机：alert_triggered / ai_query / recovery';
COMMENT ON COLUMN ai_evidence_collect_job.dedup_key IS '幂等键：alert_id:lifecycle_seq:occurrence_count:collector:timing';
COMMENT ON COLUMN ai_evidence_collect_job.query_params IS '入队时冻结的采集查询参数（脱敏，无凭据）';
COMMENT ON COLUMN ai_evidence_collect_job.status IS 'pending / running / done / failed / skipped';
