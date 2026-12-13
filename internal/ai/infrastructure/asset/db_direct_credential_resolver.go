package asset

import (
	"context"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	assetdomain "github.com/734965549/aiops/internal/asset/domain"
	integdomain "github.com/734965549/aiops/internal/integration/domain"
)

// 直连凭据解析适配器（P2-2）：组合 asset 凭据仓储与 Integration Vault——
// 解密只在采集内存阶段发生，明文不出适配器边界之外的持久层/日志/证据。

// DBDirectCredentialResolver 实现 aiapp.DBDirectCredentialPort。
type DBDirectCredentialResolver struct {
	credentials assetdomain.DBDirectCredentialRepository
	vault       integdomain.CredentialVault
}

func NewDBDirectCredentialResolver(credentials assetdomain.DBDirectCredentialRepository, vault integdomain.CredentialVault) *DBDirectCredentialResolver {
	return &DBDirectCredentialResolver{credentials: credentials, vault: vault}
}

var _ aiapp.DBDirectCredentialPort = (*DBDirectCredentialResolver)(nil)

func (r *DBDirectCredentialResolver) ResolveForInstance(ctx context.Context, accountID, instanceID string) (*aiapp.DBDirectConnCredential, error) {
	if r == nil || r.credentials == nil || r.vault == nil {
		return nil, nil
	}
	row, err := r.credentials.FindByInstance(ctx, accountID, instanceID)
	if err != nil || row == nil {
		return nil, err
	}
	ciphertext, err := r.credentials.GetCiphertext(ctx, row.CredentialID)
	if err != nil {
		return nil, err
	}
	if len(ciphertext) == 0 {
		// 登记行存在但无口令：按未登记处理（采集端不可能建立连接）。
		return nil, nil
	}
	material, err := r.vault.Decrypt(ciphertext)
	if err != nil {
		return nil, err
	}
	return &aiapp.DBDirectConnCredential{
		CredentialID: row.CredentialID,
		Host:         row.Host, Port: row.Port, DBName: row.DBName,
		Username: row.Username, Password: material["password"],
	}, nil
}

func (r *DBDirectCredentialResolver) HasCredential(ctx context.Context, accountID, instanceID string) bool {
	if r == nil || r.credentials == nil {
		return false
	}
	row, err := r.credentials.FindByInstance(ctx, accountID, instanceID)
	if err != nil || row == nil {
		return false
	}
	ciphertext, err := r.credentials.GetCiphertext(ctx, row.CredentialID)
	return err == nil && len(ciphertext) > 0
}

func (r *DBDirectCredentialResolver) TryMarkCollected(ctx context.Context, credentialID string, cutoff, now time.Time) (bool, error) {
	if r == nil || r.credentials == nil {
		return false, nil
	}
	return r.credentials.TryMarkCollected(ctx, credentialID, cutoff, now)
}
