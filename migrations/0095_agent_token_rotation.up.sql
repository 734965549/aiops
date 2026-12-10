-- 批次 10：Agent Token 强化——TTL+主动轮换+吊销列表。
-- 每个 agent 可持多个 token（轮换宽限期重叠）；鉴权改经本表，
-- exec_agent.token_hash 保留作回滚安全网但不再被新链路消费。

CREATE TABLE IF NOT EXISTS exec_agent_token (
    id                BIGSERIAL     PRIMARY KEY,
    token_ref_id      VARCHAR(64)   NOT NULL UNIQUE,
    agent_id          VARCHAR(64)   NOT NULL,
    token_hash        VARCHAR(128)  NOT NULL UNIQUE,
    status            VARCHAR(16)   NOT NULL DEFAULT 'active',
    issued_at         TIMESTAMPTZ   NOT NULL,
    expires_at        TIMESTAMPTZ   NOT NULL,
    grace_expires_at  TIMESTAMPTZ,
    replaced_by       VARCHAR(64)   NOT NULL DEFAULT '',
    revoked_at        TIMESTAMPTZ,
    revoke_reason     VARCHAR(256)  NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ   NOT NULL,
    updated_at        TIMESTAMPTZ   NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_exec_agent_token_agent_status
    ON exec_agent_token(agent_id, status);

COMMENT ON TABLE exec_agent_token IS 'Agent token inventory with TTL/rotation/revocation (batch 10)';

-- 回填：现存 agent 的 token 迁移为 active，有效期自迁移时刻起 30 天。
-- 升级窗口语义（契约登记）：agent 二进制须在此窗口内升级以获得轮换拾取能力，
-- 否则 token 到期后需人工重注册（与现行恢复语义一致）。
INSERT INTO exec_agent_token (
    token_ref_id, agent_id, token_hash, status,
    issued_at, expires_at, created_at, updated_at
)
SELECT
    'agtok-backfill-' || agent_id,
    agent_id,
    token_hash,
    'active',
    NOW(),
    NOW() + INTERVAL '30 days',
    NOW(),
    NOW()
FROM exec_agent
WHERE token_hash <> ''
ON CONFLICT (token_hash) DO NOTHING;
