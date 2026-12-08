-- 0089 Resolution negative samples (batch W9a): persist why dependency/identity resolution failed,
-- aggregated per (kind, reason, key, target) so ops can see what registration is missing.

CREATE TABLE IF NOT EXISTS asset_resolution_negative_sample (
    id                      BIGSERIAL    PRIMARY KEY,
    sample_id               VARCHAR(36)  NOT NULL UNIQUE,
    kind                    VARCHAR(32)  NOT NULL,
    reason_code             VARCHAR(64)  NOT NULL,
    observed_key            VARCHAR(255) NOT NULL DEFAULT '',
    integration_account_id  VARCHAR(36)  NOT NULL DEFAULT '',
    region                  VARCHAR(64)  NOT NULL DEFAULT '',
    cloud_resource_id       VARCHAR(128) NOT NULL DEFAULT '',
    detail                  VARCHAR(512) NOT NULL DEFAULT '',
    last_evidence_id        VARCHAR(36)  NOT NULL DEFAULT '',
    occurrence_count        INTEGER      NOT NULL DEFAULT 1,
    first_seen_at           TIMESTAMPTZ  NOT NULL,
    last_seen_at            TIMESTAMPTZ  NOT NULL,
    created_at              TIMESTAMPTZ  NOT NULL,
    updated_at              TIMESTAMPTZ  NOT NULL
);

-- 同一（类型/原因/对象/目标资源）聚合一行：计数递增而非行爆炸。
CREATE UNIQUE INDEX IF NOT EXISTS idx_resolution_negative_dedup
    ON asset_resolution_negative_sample(kind, reason_code, observed_key, cloud_resource_id);
CREATE INDEX IF NOT EXISTS idx_resolution_negative_last_seen
    ON asset_resolution_negative_sample(last_seen_at);
CREATE INDEX IF NOT EXISTS idx_resolution_negative_reason
    ON asset_resolution_negative_sample(reason_code);

COMMENT ON TABLE asset_resolution_negative_sample IS 'Resolution negative samples (batch W9a): why dependency/identity resolution failed, aggregated for ops statistics';
COMMENT ON COLUMN asset_resolution_negative_sample.observed_key IS 'The unresolved name or cloud resource id involved; never contains IP addresses or credentials';
COMMENT ON COLUMN asset_resolution_negative_sample.detail IS 'Short sanitized static explanation; no dynamic sensitive content';
