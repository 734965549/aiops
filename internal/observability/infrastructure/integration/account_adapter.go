package integration

import (
	"context"
	"strings"

	integdomain "github.com/734965549/aiops/internal/integration/domain"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// AccountAdapter 实现 IntegrationAccountPort，俾 Observability 只读取账号摘要同能力。
//
// 这个 adapter 不解密凭据，只传 credential_ref_id，避免明文凭据跨上下文流动。
type AccountAdapter struct {
	accounts     integdomain.AccountRepository
	capabilities integdomain.CapabilityRepository
}

func NewAccountAdapter(
	accounts integdomain.AccountRepository,
	capabilities integdomain.CapabilityRepository,
) *AccountAdapter {
	return &AccountAdapter{
		accounts: accounts, capabilities: capabilities,
	}
}

func (a *AccountAdapter) ResolveAccount(ctx context.Context, accountID string) (*domain.AccountSnapshot, error) {
	if a == nil || a.accounts == nil || a.capabilities == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "observability account adapter is not configured")
	}
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return nil, integdomain.ErrNotFound
	}
	acc, err := a.accounts.GetByID(ctx, accountID)
	if err != nil {
		return nil, err
	}
	if acc == nil || acc.Deleted {
		return nil, integdomain.ErrNotFound
	}
	if !acc.Enabled {
		return nil, integdomain.ErrAccountDisabled
	}
	caps, err := a.capabilities.ListByAccountID(ctx, accountID)
	if err != nil {
		return nil, err
	}
	capStrs := make([]string, 0, len(caps))
	for _, c := range caps {
		capStrs = append(capStrs, string(c))
	}
	return &domain.AccountSnapshot{
		AccountID:       acc.AccountID,
		Provider:        string(acc.Provider),
		AuthType:        string(acc.AuthType),
		Regions:         append([]string(nil), acc.Regions...),
		ProjectID:       acc.ProjectID,
		CredentialRefID: acc.CredentialRefID,
		OwnerTeam:       acc.OwnerTeam,
		Capabilities:    capStrs,
		ExtraConfig:     acc.ExtraConfig,
	}, nil
}

// ListLogAccounts 枚举启用且声明 logs 能力的账号摘要，供应用日志证据采集逐后端查询。
// v1 语义：不按 provider 过滤——任何声明 logs 能力的后端（signoz/未来 lts）都参与，
// 由 observability registry 路由到对应 adapter；凭证解密仍在各 adapter 内完成。
func (a *AccountAdapter) ListLogAccounts(ctx context.Context) ([]domain.AccountSnapshot, error) {
	return a.listCapableAccounts(ctx, integdomain.CapabilityLogs)
}

// ListAssetAccounts 枚举启用且声明 assets 能力的账号摘要（证据完备性 P1-2 Pod IP 清单发现 CCE 集群所属账号）。
func (a *AccountAdapter) ListAssetAccounts(ctx context.Context) ([]domain.AccountSnapshot, error) {
	return a.listCapableAccounts(ctx, integdomain.CapabilityAssets)
}

// ListTraceAccounts 枚举启用且声明 traces 能力的账号摘要（批次 X5b 依赖证据扫描）。
func (a *AccountAdapter) ListTraceAccounts(ctx context.Context) ([]domain.AccountSnapshot, error) {
	return a.listCapableAccounts(ctx, integdomain.CapabilityTraces)
}

// ListMetricsAccounts 枚举启用且声明 metrics 能力的账号摘要（证据完备性 P1-6
// 应用指标采集逐后端查询；signoz 类后端承载 OTel 应用指标，云厂商后端承载云资源指标，
// 采集方按 provider 语义自行选择）。
func (a *AccountAdapter) ListMetricsAccounts(ctx context.Context) ([]domain.AccountSnapshot, error) {
	return a.listCapableAccounts(ctx, integdomain.CapabilityMetrics)
}

func (a *AccountAdapter) listCapableAccounts(ctx context.Context, wanted integdomain.Capability) ([]domain.AccountSnapshot, error) {
	if a == nil || a.accounts == nil || a.capabilities == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "observability account adapter is not configured")
	}
	accounts, err := a.accounts.List(ctx, integdomain.AccountFilter{})
	if err != nil {
		return nil, err
	}
	out := []domain.AccountSnapshot{}
	for _, acc := range accounts {
		if acc.Deleted || !acc.Enabled {
			continue
		}
		caps, err := a.capabilities.ListByAccountID(ctx, acc.AccountID)
		if err != nil {
			continue
		}
		hasLogs := false
		capStrs := make([]string, 0, len(caps))
		for _, c := range caps {
			capStrs = append(capStrs, string(c))
			if c == wanted {
				hasLogs = true
			}
		}
		if !hasLogs {
			continue
		}
		out = append(out, domain.AccountSnapshot{
			AccountID: acc.AccountID, Provider: string(acc.Provider), AuthType: string(acc.AuthType),
			Regions: append([]string(nil), acc.Regions...), ProjectID: acc.ProjectID,
			CredentialRefID: acc.CredentialRefID, OwnerTeam: acc.OwnerTeam,
			Capabilities: capStrs, ExtraConfig: acc.ExtraConfig,
		})
	}
	return out, nil
}

// ResolveAccountScope 实现 IntegrationAccountScopePort，只解析数据范围校验所需的归属字段。
// 与 ResolveAccount 不同：不校验 enabled/capabilities，且软删除账号行仍返回 owner_team/regions——
// 历史证据在账号停用或软删除后仍需要按原归属做数据范围校验；只有账号行完全不存在才返回 not found。
func (a *AccountAdapter) ResolveAccountScope(ctx context.Context, accountID string) (*obsapp.AccountScopeSnapshot, error) {
	if a == nil || a.accounts == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "observability account adapter is not configured")
	}
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return nil, integdomain.ErrNotFound
	}
	acc, err := a.accounts.GetByID(ctx, accountID)
	if err != nil {
		return nil, err
	}
	if acc == nil {
		return nil, integdomain.ErrNotFound
	}
	return &obsapp.AccountScopeSnapshot{
		AccountID: acc.AccountID,
		OwnerTeam: acc.OwnerTeam,
		Regions:   append([]string(nil), acc.Regions...),
	}, nil
}
