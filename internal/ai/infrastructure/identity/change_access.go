package identity

import (
	"context"
	"strings"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	identityapp "github.com/734965549/aiops/internal/identity/application"
)

// ChangeScopeAuthorizer 使用统一授权服务按用户数据范围逐条判定变更/发版可见性（步骤 13）。
// 只做数据范围判断：RBAC 与工具权限已由路由/工具网关完成，这里不拼 resource/action。
type ChangeScopeAuthorizer struct {
	checker AuthorizationChecker
}

func NewChangeScopeAuthorizer(checker AuthorizationChecker) *ChangeScopeAuthorizer {
	return &ChangeScopeAuthorizer{checker: checker}
}

var _ aiapp.ChangeScopeAuthorizer = (*ChangeScopeAuthorizer)(nil)

func (a *ChangeScopeAuthorizer) AuthorizeChangeScope(ctx context.Context, userID string, ref aiapp.ChangeScopeRef) (bool, error) {
	if a == nil || a.checker == nil {
		return true, nil
	}
	res, err := a.checker.Authorize(ctx, identityapp.AuthorizationInput{
		UserID:      strings.TrimSpace(userID),
		ObjectOwner: strings.TrimSpace(ref.OwnerID),
		ObjectTags:  append([]string(nil), ref.Tags...),
	})
	if err != nil {
		return false, err
	}
	return res != nil && res.Allowed, nil
}
