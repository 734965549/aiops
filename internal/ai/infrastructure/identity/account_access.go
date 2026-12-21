// Package identity 将统一授权服务适配为 AI 证据取数的账号数据权限端口。
package identity

import (
	"context"
	"strings"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	identityapp "github.com/734965549/aiops/internal/identity/application"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// AuthorizationChecker 是统一授权服务的最小依赖面，便于单测注入。
type AuthorizationChecker interface {
	Authorize(ctx context.Context, in identityapp.AuthorizationInput) (*identityapp.AuthorizationResult, error)
}

// AccountAccessAuthorizer 使用统一授权服务校验用户对 integration 账号的数据范围。
// 多区域语义：owner_team 与账号每个 region 逐一校验，任一 region 越权即拒绝——
// 证据采集会扇出到账号全部区域，部分命中即放行会越出用户数据范围。
// 与资产同步 checkSyncAccountScope 同一参照语义。
type AccountAccessAuthorizer struct {
	checker AuthorizationChecker
}

func NewAccountAccessAuthorizer(checker AuthorizationChecker) *AccountAccessAuthorizer {
	return &AccountAccessAuthorizer{checker: checker}
}

var _ aiapp.AccountAccessAuthorizer = (*AccountAccessAuthorizer)(nil)

func (a *AccountAccessAuthorizer) Authorize(ctx context.Context, userID string, ref aiapp.AccountRef) error {
	if a == nil || a.checker == nil || strings.TrimSpace(userID) == "" {
		return nil
	}
	ownerTeam := strings.TrimSpace(ref.OwnerTeam)
	if len(ref.Regions) == 0 {
		return a.authorizeOnce(ctx, userID, ownerTeam, "")
	}
	for _, region := range ref.Regions {
		if err := a.authorizeOnce(ctx, userID, ownerTeam, region); err != nil {
			return err
		}
	}
	return nil
}

func (a *AccountAccessAuthorizer) authorizeOnce(ctx context.Context, userID, ownerTeam, region string) error {
	res, err := a.checker.Authorize(ctx, identityapp.AuthorizationInput{
		UserID: strings.TrimSpace(userID), ObjectTeam: ownerTeam, ObjectRegion: strings.TrimSpace(region),
	})
	if err != nil {
		return err
	}
	if res == nil || !res.Allowed {
		return apperr.New(apperr.CodePermissionDenied, "no access to integration account for evidence")
	}
	return nil
}
