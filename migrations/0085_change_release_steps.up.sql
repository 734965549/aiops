-- 批次 W4c：变更发布步骤编排（分批+暂停点；执行动作复用 Execution 任务）。
CREATE TABLE IF NOT EXISTS change_release_step (
    id BIGSERIAL PRIMARY KEY,
    change_id VARCHAR(64) NOT NULL,
    step_no INT NOT NULL,
    name VARCHAR(256) NOT NULL,
    batch_label VARCHAR(128) NOT NULL DEFAULT '',
    pause_before BOOLEAN NOT NULL DEFAULT FALSE,
    status VARCHAR(32) NOT NULL DEFAULT 'pending',
    runbook_template_id VARCHAR(64) NOT NULL DEFAULT '',
    target_type VARCHAR(64) NOT NULL DEFAULT '',
    target_id VARCHAR(64) NOT NULL DEFAULT '',
    target_name VARCHAR(128) NOT NULL DEFAULT '',
    exec_task_id VARCHAR(64) NOT NULL DEFAULT '',
    completed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    UNIQUE (change_id, step_no)
);
CREATE INDEX IF NOT EXISTS idx_change_release_step_change ON change_release_step (change_id, step_no);
