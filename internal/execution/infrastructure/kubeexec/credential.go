package kubeexec

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/execution/application"
	integdomain "github.com/734965549/aiops/internal/integration/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// credential.go 批次 11：integration 账号链 kubeconfig 凭据解析。
// 与 cloudrun credential.go 同范式——execution 直接依赖 integration domain 公开端口，
// fail-closed 逐环校验，凭据明文不进错误文案/日志。

// CredentialResolver 经 integration 账号+凭据引用+Vault 解密链解析 kubeconfig。
type CredentialResolver struct {
	accounts    integdomain.AccountRepository
	credentials integdomain.CredentialRepository
	vault       integdomain.CredentialVault
}

var _ application.KubeCredentialResolver = (*CredentialResolver)(nil)

func NewCredentialResolver(
	accounts integdomain.AccountRepository,
	credentials integdomain.CredentialRepository,
	vault integdomain.CredentialVault,
) *CredentialResolver {
	return &CredentialResolver{accounts: accounts, credentials: credentials, vault: vault}
}

// ResolveKubeconfig fail-closed 链：账号存在未删且 enabled → provider=kubernetes →
// auth_type=kubeconfig → 凭据引用解密含 kubeconfig 键 → ParseKubeconfig 静态形态校验。
func (r *CredentialResolver) ResolveKubeconfig(ctx context.Context, accountID string) (*application.KubeClusterCredentials, error) {
	if r == nil || r.accounts == nil || r.credentials == nil || r.vault == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "kube credential resolver is not configured")
	}
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "integration account id is required")
	}
	account, err := r.accounts.GetByID(ctx, accountID)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "load integration account failed")
	}
	if account == nil || account.Deleted {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "integration account is not configured")
	}
	if account.Provider != integdomain.ProviderKubernetes {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "kubernetes_pod requires a kubernetes integration account")
	}
	if !account.Enabled {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "integration account is disabled")
	}
	if account.AuthType != integdomain.AuthKubeconfig {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "kubernetes_pod requires kubeconfig auth type")
	}
	ref, err := r.credentials.GetByAccountID(ctx, accountID)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "load credential reference failed")
	}
	if ref == nil || len(ref.Ciphertext) == 0 {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "credential is not configured")
	}
	material, err := r.vault.Decrypt(ref.Ciphertext)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "decrypt kubeconfig credential failed")
	}
	raw := strings.TrimSpace(material["kubeconfig"])
	if raw == "" {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "credential material missing kubeconfig")
	}
	creds, err := ParseKubeconfig(raw)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeFailedPrecondition, "kubeconfig parse failed")
	}
	return creds, nil
}
