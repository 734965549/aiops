-- 0105 数据库只读直连凭据登记（证据完备性 P2-2，design §6.4/§11）。
-- 登记表存连接坐标与加密口令：口令经 Integration CredentialVault AES-GCM 加密
--（密钥版本内嵌密文，多版本解密见批次 N5b），API 响应只回 has_credential（掩码也不回——掩码是口令派生信息）。
-- 唯一键 (integration_account_id, instance_id)：实例坐标与告警触发取证链
-- derivePostgresEvidenceQuery 的 AccountID/InstanceID 同一推导口径。
-- last_collected_at 兼作每实例频率上限的原子 check-and-set 载体（应用层维护）。
CREATE TABLE IF NOT EXISTS asset_db_direct_credential (
  id BIGSERIAL PRIMARY KEY,
  credential_id VARCHAR(36) NOT NULL,
  integration_account_id VARCHAR(64) NOT NULL,
  region VARCHAR(64) NOT NULL DEFAULT '',
  instance_id VARCHAR(128) NOT NULL,
  resource_id VARCHAR(36) NOT NULL DEFAULT '',
  host VARCHAR(253) NOT NULL,
  port INT NOT NULL,
  dbname VARCHAR(128) NOT NULL,
  username VARCHAR(128) NOT NULL,
  password_ciphertext BYTEA,
  enabled BOOLEAN NOT NULL DEFAULT TRUE,
  last_verified_at TIMESTAMPTZ,
  last_verify_status VARCHAR(32) NOT NULL DEFAULT '',
  last_collected_at TIMESTAMPTZ,
  note VARCHAR(512) NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS uk_asset_db_direct_credential_id ON asset_db_direct_credential(credential_id);
-- 同一接入账号下同一实例只登记一条直连凭据。
CREATE UNIQUE INDEX IF NOT EXISTS uk_asset_db_direct_credential_instance ON asset_db_direct_credential(integration_account_id, instance_id);
CREATE INDEX IF NOT EXISTS idx_asset_db_direct_credential_instance ON asset_db_direct_credential(instance_id, enabled);

COMMENT ON TABLE asset_db_direct_credential IS 'Database read-only direct-connection credential registry: per-instance coordinates with vault-encrypted password; used only by alert-triggered evidence collection (P2-2), never exposed plaintext';
