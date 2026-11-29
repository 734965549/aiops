// Package identity 将统一授权服务适配为 Observability 证据查看的数据范围校验端口。
package identity

import (
	"context"
	"strings"

	identityapp "github.com/734965549/aiops/internal/identity/application"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// AuthorizationChecker 是统一授权服务的最小依赖面，便于单测注入。
type AuthorizationChecker interface {
	Authorize(ctx context.Context, in identityapp.AuthorizationInput) (*identityapp.AuthorizationResult, error)
}

// EvidenceAccessAuthorizer 使用统一授权服务校验用户对证据所属账号的数据范围。
// 与 AI 证据采集路径的 AccountAccessAuthorizer 同一套语义：
// 仅传 ObjectTeam/ObjectRegion，由授权服务按用户数据范围判定，不涉及资源操作权限。
type EvidenceAccessAuthorizer struct {
	checker AuthorizationChecker
}

func NewEvidenceAccessAuthorizer(checker AuthorizationChecker) *EvidenceAccessAuthorizer {
	return &EvidenceAccessAuthorizer{checker: checker}
}

var _ obsapp.EvidenceAccessAuthorizer = (*EvidenceAccessAuthorizer)(nil)

func (a *EvidenceAccessAuthorizer) AuthorizeEvidenceAccess(ctx context.Context, userID string, scope *obsapp.AccountScopeSnapshot) error {
	if a == nil || a.checker == nil || strings.TrimSpace(userID) == "" || scope == nil {
		return nil
	}
	in := identityapp.AuthorizationInput{UserID: strings.TrimSpace(userID), ObjectTeam: strings.TrimSpace(scope.OwnerTeam)}
	if len(scope.Regions) > 0 {
		in.ObjectRegion = strings.TrimSpace(scope.Regions[0])
	}
	res, err := a.checker.Authorize(ctx, in)
	if err != nil {
		return err
	}
	if res == nil || !res.Allowed {
		return apperr.New(apperr.CodePermissionDenied, "no access to integration account for evidence")
	}
	return nil
}
