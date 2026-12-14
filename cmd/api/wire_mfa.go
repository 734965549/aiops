package main

import (
	"errors"

	identityapp "github.com/734965549/aiops/internal/identity/application"
	identityaudit "github.com/734965549/aiops/internal/identity/infrastructure/audit"
	identitypg "github.com/734965549/aiops/internal/identity/infrastructure/persistence"
	integdomain "github.com/734965549/aiops/internal/integration/domain"
	integcred "github.com/734965549/aiops/internal/integration/infrastructure/credential"
	auditapp "github.com/734965549/aiops/internal/audit/application"
	"gorm.io/gorm"
)

// mfaSecretCipher 把 integration credential vault 适配为 MFA 字符串加解密端口
// （契约 §10.2：复用同一平台加密钥与版本字节格式；秘密编码进 material 单键映射）。
type mfaSecretCipher struct {
	vault *integcred.Vault
}

func (c mfaSecretCipher) EncryptString(plaintext string) ([]byte, error) {
	if c.vault == nil {
		return nil, errors.New("credential vault is not configured")
	}
	ciphertext, _, err := c.vault.Encrypt(integdomain.CredentialMaterial{"secret": plaintext})
	return ciphertext, err
}

func (c mfaSecretCipher) DecryptString(ciphertext []byte) (string, error) {
	if c.vault == nil {
		return "", errors.New("credential vault is not configured")
	}
	material, err := c.vault.Decrypt(ciphertext)
	if err != nil {
		return "", err
	}
	return material["secret"], nil
}

// wireMFA 装配 MFA 用例并挂到认证服务（批次 F6d）：迁移 0107 仓储 +
// vault 秘密加密 + 操作审计适配。返回装配是否成功——vault/db 缺失时 MFA 不启用，
// 登录链路自动回落无 MFA 旧行为（completeLogin 的 nil 分支）。
func wireMFA(db *gorm.DB, vault *integcred.Vault, auditSvc *auditapp.OperationAuditService, authSvc *identityapp.AuthService) {
	if db == nil || vault == nil || authSvc == nil {
		return
	}
	mfaRepo := identitypg.NewUserMFARepository(db)
	mfaSvc := identityapp.NewMFAService(mfaRepo, mfaSecretCipher{vault: vault}, identityaudit.NewMFARecorder(auditSvc))
	authSvc.SetMFAService(mfaSvc)
}
