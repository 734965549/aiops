-- 0107: 用户 MFA（TOTP 二次校验，批次 F6d，契约 ops/auth-contract.md §10）。
-- iam_user_mfa：每用户一行，pending/enabled 两段式；秘密为 AES-GCM 密文（平台加密钥）。
-- iam_user_mfa_backup_code：一次性备份码只存 SHA-256 哈希，used_at 标记消费。

CREATE TABLE IF NOT EXISTS iam_user_mfa (
    id                    BIGSERIAL    PRIMARY KEY,
    user_id               VARCHAR(36)  NOT NULL UNIQUE,
    status                VARCHAR(16)  NOT NULL DEFAULT 'pending',
    totp_secret_encrypted BYTEA        NOT NULL,
    enabled_at            TIMESTAMPTZ,
    created_at            TIMESTAMPTZ  NOT NULL,
    updated_at            TIMESTAMPTZ  NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_iam_user_mfa_status ON iam_user_mfa (status);

CREATE TABLE IF NOT EXISTS iam_user_mfa_backup_code (
    id          BIGSERIAL    PRIMARY KEY,
    user_id     VARCHAR(36)  NOT NULL,
    code_hash   VARCHAR(64)  NOT NULL,
    used_at     TIMESTAMPTZ,
    created_at  TIMESTAMPTZ  NOT NULL,
    updated_at  TIMESTAMPTZ  NOT NULL,
    UNIQUE (user_id, code_hash)
);

CREATE INDEX IF NOT EXISTS idx_iam_user_mfa_backup_code_user ON iam_user_mfa_backup_code (user_id);

INSERT INTO iam_permission (permission_id, code, name, resource, action, description, created_at, updated_at)
VALUES
    ('00000000-0000-0000-0001-000000000105', 'app:identity:mfa:reset', 'Reset user MFA', 'identity.mfa', 'reset', 'Admin reset of another user MFA state', NOW(), NOW())
ON CONFLICT (code) DO UPDATE SET
    name = EXCLUDED.name,
    resource = EXCLUDED.resource,
    action = EXCLUDED.action,
    description = EXCLUDED.description,
    updated_at = NOW();

INSERT INTO iam_role_permission (role_id, permission_id, created_at, updated_at)
SELECT r.role_id, p.permission_id, NOW(), NOW()
FROM iam_role r
JOIN iam_permission p ON p.code IN ('app:identity:mfa:reset')
WHERE r.code = 'admin'
ON CONFLICT (role_id, permission_id) DO UPDATE SET updated_at = NOW();
