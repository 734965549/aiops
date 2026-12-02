-- 资产可信度模型：身份登记产物名称来自客户端自报，未经验证不得当作事实。
-- 1) 资源：verified 标记 + 验证来源/时间。存量手工/云同步资源默认已验证（人工/云 API 作证），
--    身份登记产物按登记通道回填（AI 自动通道登记前已完成 SigNoz 验证，手工登记标记未验证）。
ALTER TABLE asset_resource ADD COLUMN IF NOT EXISTS verified BOOLEAN NOT NULL DEFAULT TRUE;
ALTER TABLE asset_resource ADD COLUMN IF NOT EXISTS verification_source VARCHAR(64) NOT NULL DEFAULT '';
ALTER TABLE asset_resource ADD COLUMN IF NOT EXISTS verified_at TIMESTAMPTZ;

-- 2) 应用：origin 来源（manual/cloud_sync/identity_registration）与未验证观测别名层。
--    未验证别名不参与日志证据采集，验证通过后提升进 observability_service_names。
ALTER TABLE asset_application ADD COLUMN IF NOT EXISTS origin VARCHAR(32) NOT NULL DEFAULT 'manual';
ALTER TABLE asset_application ADD COLUMN IF NOT EXISTS unverified_service_names JSONB NOT NULL DEFAULT '[]'::jsonb;

-- 3) 身份候选：最近一次验证结果快照，供列表/登记弹窗展示，不作为验证凭证本身。
ALTER TABLE asset_service_identity_candidate ADD COLUMN IF NOT EXISTS last_verification JSONB;

COMMENT ON COLUMN asset_resource.verified IS 'Whether the resource identity claim is corroborated by independent evidence or human/cloud attestation';
COMMENT ON COLUMN asset_resource.verification_source IS 'Evidence source that verified the identity, e.g. signoz_service_name/cmdb_cloud_resource/manual';
COMMENT ON COLUMN asset_application.origin IS 'Application origin: manual/cloud_sync/identity_registration';
COMMENT ON COLUMN asset_application.unverified_service_names IS 'Service name aliases claimed by identity registration but not yet corroborated; excluded from evidence collection';
COMMENT ON COLUMN asset_service_identity_candidate.last_verification IS 'Snapshot of the latest verification outcome for display purposes';

-- 4) 云容器应用是云同步产物，修正 origin。
UPDATE asset_application SET origin = 'cloud_sync' WHERE application_id LIKE 'cloud-%' AND origin = 'manual';

-- 5) 身份登记产物来源修正：registered_resource_id 指向的资源由登记事务创建。
--    AI 自动通道（存在 auto_registered 批次）登记前已完成 SigNoz 第二证据验证，标已验证；
--    手工登记产物无第二证据，标未验证。
UPDATE asset_resource r
SET source = 'identity_registration', verified = TRUE, verification_source = 'signoz_service_name'
FROM asset_service_identity_candidate c
WHERE r.resource_id = c.registered_resource_id
  AND EXISTS (
    SELECT 1 FROM asset_service_identity_automation b
    WHERE b.identity_id = c.identity_id AND b.status = 'auto_registered'
  );

UPDATE asset_resource r
SET source = 'identity_registration', verified = FALSE, verification_source = ''
FROM asset_service_identity_candidate c
WHERE r.resource_id = c.registered_resource_id
  AND NOT EXISTS (
    SELECT 1 FROM asset_service_identity_automation b
    WHERE b.identity_id = c.identity_id AND b.status = 'auto_registered'
  );

-- 6) 登记创建的应用 origin 修正：应用名与身份名一致且应用下只有登记资源时视为登记产物。
UPDATE asset_application a
SET origin = 'identity_registration'
FROM asset_service_identity_candidate c
WHERE a.application_id = c.registered_application_id
  AND a.name = c.identity_name
  AND a.origin = 'manual';

-- 7) 未验证手工登记的观测别名自证修复：把 identity_name 从已验证别名层移到未验证层。
--    AI 自动通道（auto_registered 批次存在）登记前已验证，别名保留在已验证层。
WITH moved AS (
  SELECT a.id AS app_pk, c.identity_name,
         (SELECT COALESCE(jsonb_agg(el), '[]'::jsonb)
            FROM jsonb_array_elements_text(a.observability_service_names) el
           WHERE el <> c.identity_name) AS new_verified,
         (SELECT COALESCE(jsonb_agg(el), '[]'::jsonb)
            FROM (
              SELECT existing.el AS el FROM jsonb_array_elements_text(a.unverified_service_names) existing(el)
              UNION
              SELECT c.identity_name
            ) merged) AS new_unverified
    FROM asset_application a
    JOIN asset_service_identity_candidate c ON c.registered_application_id = a.application_id
   WHERE c.registered_application_id IS NOT NULL
     AND c.identity_name IN (SELECT el FROM jsonb_array_elements_text(a.observability_service_names) el)
     AND NOT EXISTS (
       SELECT 1 FROM asset_service_identity_automation b
       WHERE b.identity_id = c.identity_id AND b.status = 'auto_registered'
     )
)
UPDATE asset_application a
SET observability_service_names = moved.new_verified,
    unverified_service_names = moved.new_unverified,
    updated_at = NOW()
FROM moved
WHERE a.id = moved.app_pk;
