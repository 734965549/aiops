package identity

import (
	"context"
	"strings"

	alertapp "github.com/734965549/aiops/internal/alert/application"
	identityapp "github.com/734965549/aiops/internal/identity/application"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// AccountAccessChecker 使用统一授权服务校验用户对绑定账号的数据范围。
// 多区域语义：owner_team 与账号每个 region 逐一校验，任一 region 越权即拒绝——
// 告警 CES 拉取按账号全部区域扇出，部分命中即放行会越出用户数据范围。
// 与资产同步 checkSyncAccountScope 同一参照语义。
type AccountAccessChecker struct {
	authorizer *identityapp.AuthorizationService
}

func NewAccountAccessChecker(authorizer *identityapp.AuthorizationService) *AccountAccessChecker {
	return &AccountAccessChecker{authorizer: authorizer}
}

var _ alertapp.AccountAccessChecker = (*AccountAccessChecker)(nil)

func (c *AccountAccessChecker) CheckAccountAccess(ctx context.Context, userID string, account *alertapp.IntegrationAccountInfo) error {
	if c == nil || c.authorizer == nil || account == nil {
		return nil
	}
	if strings.TrimSpace(userID) == "" {
		return nil
	}
	ownerTeam := strings.TrimSpace(account.OwnerTeam)
	if len(account.Regions) == 0 {
		return c.authorizeOnce(ctx, userID, ownerTeam, "")
	}
	for _, region := range account.Regions {
		if err := c.authorizeOnce(ctx, userID, ownerTeam, region); err != nil {
			return err
		}
	}
	return nil
}

func (c *AccountAccessChecker) authorizeOnce(ctx context.Context, userID, ownerTeam, region string) error {
	res, err := c.authorizer.Authorize(ctx, identityapp.AuthorizationInput{
		UserID: strings.TrimSpace(userID), ObjectTeam: ownerTeam, ObjectRegion: strings.TrimSpace(region),
	})
	if err != nil {
		return err
	}
	if res == nil || !res.Allowed {
		return apperr.New(apperr.CodePermissionDenied, "no access to bound integration account")
	}
	return nil
}
