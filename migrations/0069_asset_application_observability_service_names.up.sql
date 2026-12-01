-- 应用到观测后端 service.name 的显式别名，供 AI 应用日志证据解析使用。
ALTER TABLE asset_application
  ADD COLUMN IF NOT EXISTS observability_service_names JSONB NOT NULL DEFAULT '[]'::jsonb;

COMMENT ON COLUMN asset_application.observability_service_names IS 'Observability backend service.name aliases used for evidence collection';
