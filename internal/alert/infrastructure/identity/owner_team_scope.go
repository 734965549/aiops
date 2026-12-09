package identity

import (
	"context"

	alertapp "github.com/734965549/aiops/internal/alert/application"
	identityapp "github.com/734965549/aiops/internal/identity/application"
)

// OwnerTeamScopeResolver 委托 identity 授权服务解析用户可访问的 owner_team 集合。
type OwnerTeamScopeResolver struct {
	authorizer *identityapp.AuthorizationService
}

func NewOwnerTeamScopeResolver(authorizer *identityapp.AuthorizationService) *OwnerTeamScopeResolver {
	return &OwnerTeamScopeResolver{authorizer: authorizer}
}

var _ alertapp.OwnerTeamScopeResolver = (*OwnerTeamScopeResolver)(nil)

func (r *OwnerTeamScopeResolver) ResolveAccessibleOwnerTeams(ctx context.Context, userID string) ([]string, bool, error) {
	return r.authorizer.ResolveAccessibleOwnerTeams(ctx, userID)
}
