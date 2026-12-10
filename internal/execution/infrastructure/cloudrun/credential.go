package cloudrun

import (
	"context"
	"errors"
	"strings"

	"github.com/734965549/aiops/internal/execution/application"
	integdomain "github.com/734965549/aiops/internal/integration/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// CredentialResolver 经 integration 账号+凭据引用+Vault 解密链解析华为云 AK/SK。
// 与 observability huawei CredentialProvider 同语义，按 execution 上下文独立实现。
type CredentialResolver struct {
	accounts    integdomain.AccountRepository
	credentials integdomain.CredentialRepository
	vault       integdomain.CredentialVault
}

var _ application.CloudCredentialResolver = (*CredentialResolver)(nil)

func NewCredentialResolver(
	accounts integdomain.AccountRepository,
	credentials integdomain.CredentialRepository,
	vault integdomain.CredentialVault,
) *CredentialResolver {
	return &CredentialResolver{accounts: accounts, credentials: credentials, vault: vault}
}

// ResolveHuaweiCloud 校验账号为启用的华为云 ak_sk 账号并解密返回 AK/SK 与 project_id。
func (r *CredentialResolver) ResolveHuaweiCloud(ctx context.Context, accountID string) (application.HuaweiCloudCredential, error) {
	if r == nil || r.accounts == nil || r.credentials == nil || r.vault == nil {
		return application.HuaweiCloudCredential{}, apperr.New(apperr.CodeUnavailable, "cloudrun credential resolver is not configured")
	}
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return application.HuaweiCloudCredential{}, apperr.New(apperr.CodeInvalidArgument, "integration account id is required")
	}
	account, err := r.accounts.GetByID(ctx, accountID)
	if err != nil {
		return application.HuaweiCloudCredential{}, wrapAccountError(err)
	}
	if account == nil || account.Deleted {
		return application.HuaweiCloudCredential{}, apperr.New(apperr.CodeFailedPrecondition, "integration account is not configured")
	}
	if account.Provider != integdomain.ProviderHuaweiCloud {
		return application.HuaweiCloudCredential{}, apperr.New(apperr.CodeFailedPrecondition, "cloud_run_command requires a huawei_cloud integration account")
	}
	if !account.Enabled {
		return application.HuaweiCloudCredential{}, apperr.New(apperr.CodeFailedPrecondition, "integration account is disabled")
	}
	if account.AuthType != integdomain.AuthAKSK {
		return application.HuaweiCloudCredential{}, apperr.New(apperr.CodeFailedPrecondition, "cloud_run_command requires ak_sk auth type")
	}
	projectID := strings.TrimSpace(account.ProjectID)
	if projectID == "" {
		return application.HuaweiCloudCredential{}, apperr.New(apperr.CodeFailedPrecondition, "huawei project_id is required on integration account")
	}
	ref, err := r.credentials.GetByAccountID(ctx, accountID)
	if err != nil {
		return application.HuaweiCloudCredential{}, wrapCredentialError(err)
	}
	if ref == nil || len(ref.Ciphertext) == 0 {
		return application.HuaweiCloudCredential{}, apperr.New(apperr.CodeFailedPrecondition, "credential is not configured")
	}
	material, err := r.vault.Decrypt(ref.Ciphertext)
	if err != nil {
		return application.HuaweiCloudCredential{}, apperr.Wrap(err, apperr.CodeInternal, "decrypt huawei credential failed")
	}
	ak := strings.TrimSpace(material["access_key"])
	sk := strings.TrimSpace(material["secret_key"])
	if ak == "" || sk == "" {
		return application.HuaweiCloudCredential{}, apperr.New(apperr.CodeFailedPrecondition, "access_key and secret_key are required")
	}
	return application.HuaweiCloudCredential{AccessKey: ak, SecretKey: sk, ProjectID: projectID}, nil
}

func wrapAccountError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, integdomain.ErrNotFound) {
		return apperr.New(apperr.CodeFailedPrecondition, "integration account is not configured")
	}
	return apperr.Wrap(err, apperr.CodeInternal, "load integration account failed")
}

func wrapCredentialError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, integdomain.ErrNotFound) {
		return apperr.New(apperr.CodeFailedPrecondition, "credential is not configured")
	}
	return apperr.Wrap(err, apperr.CodeInternal, "load credential ref failed")
}
