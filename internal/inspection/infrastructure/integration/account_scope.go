// Package integration 适配 Integration 账号注册表，供 Inspection 解析巡检范围默认值。
package integration

import (
	"context"

	integdomain "github.com/734965549/aiops/internal/integration/domain"
)

// AccountScopeAdapter 将 Integration AccountRepository 适配为 AccountScopePort。
type AccountScopeAdapter struct {
	accounts integdomain.AccountRepository
}

// NewAccountScopeAdapter 构造适配器。
func NewAccountScopeAdapter(accounts integdomain.AccountRepository) *AccountScopeAdapter {
	return &AccountScopeAdapter{accounts: accounts}
}

// DefaultRegion 返回账号登记的首个 region；账号不存在或未登记 region 时
// 返回空串——巡检层不得臆造默认 region，空值语义由 provider 各自处理。
func (a *AccountScopeAdapter) DefaultRegion(ctx context.Context, accountID string) (string, error) {
	if a == nil || a.accounts == nil {
		return "", nil
	}
	account, err := a.accounts.GetByID(ctx, accountID)
	if err != nil || account == nil {
		return "", err
	}
	if len(account.Regions) == 0 {
		return "", nil
	}
	return account.Regions[0], nil
}
