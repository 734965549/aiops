-- AI 拓扑编织运行时开关表（2026-12-22）。
-- 部署配置 asset.weave_enabled / asset.weave_lifecycle_enabled 默认开启并作为部署级上限；
-- 前端拓扑页允许按需关闭/重新开启两个周期 worker，开关持久化于此（单行 setting_id=default）。
-- 无行时按部署配置默认值执行；有行时生效值 = 部署配置 && 行值。
CREATE TABLE IF NOT EXISTS asset_topology_weave_setting (
    id                BIGSERIAL   PRIMARY KEY,
    setting_id        VARCHAR(36) NOT NULL,
    weave_enabled     BOOLEAN     NOT NULL DEFAULT TRUE,
    lifecycle_enabled BOOLEAN     NOT NULL DEFAULT TRUE,
    updated_by        VARCHAR(64) NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ NOT NULL,
    updated_at        TIMESTAMPTZ NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS uk_asset_topology_weave_setting_id ON asset_topology_weave_setting(setting_id);

COMMENT ON TABLE asset_topology_weave_setting IS 'Runtime on/off switches for topology weave periodic worker and weave edge lifecycle worker (UI-toggleable; deployment config remains upper bound)';
COMMENT ON COLUMN asset_topology_weave_setting.weave_enabled IS 'whether the periodic topology weave worker runs (effective = deployment config && this value)';
COMMENT ON COLUMN asset_topology_weave_setting.lifecycle_enabled IS 'whether the weave edge lifecycle worker runs (effective = deployment config && this value)';
COMMENT ON COLUMN asset_topology_weave_setting.updated_by IS 'user_id of the last toggle action';
