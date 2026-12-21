package identity

import (
	"context"
	"testing"

	alertapp "github.com/734965549/aiops/internal/alert/application"
	identityapp "github.com/734965549/aiops/internal/identity/application"
	"github.com/734965549/aiops/internal/identity/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// stubAccessRepo 嵌入接口只覆盖授权所需方法；未实现方法被调用即 panic（测试防御）。
type stubAccessRepo struct {
	domain.AccessControlRepository
	grant *domain.UserGrantContext
}

func (s *stubAccessRepo) LoadUserGrantContext(context.Context, string) (*domain.UserGrantContext, error) {
	return s.grant, nil
}

func grantWithScopes(scopes ...domain.DataScope) *domain.UserGrantContext {
	return &domain.UserGrantContext{
		Roles:      []domain.Role{{Code: "ops"}},
		DataScopes: scopes,
	}
}

func regionScope(regions ...string) domain.DataScope {
	list := make([]any, 0, len(regions))
	for _, r := range regions {
		list = append(list, r)
	}
	return domain.DataScope{Code: "ds-region", ScopeType: domain.DataScopeRegion, ScopeConfig: map[string]any{"region_ids": list}}
}

func teamScope(teams ...string) domain.DataScope {
	list := make([]any, 0, len(teams))
	for _, v := range teams {
		list = append(list, v)
	}
	return domain.DataScope{Code: "ds-team", ScopeType: domain.DataScopeTeam, ScopeConfig: map[string]any{"team_ids": list}}
}

func newCheckerWithGrant(grant *domain.UserGrantContext) *AccountAccessChecker {
	return NewAccountAccessChecker(identityapp.NewAuthorizationService(&stubAccessRepo{grant: grant}))
}

func twoRegionAccount() *alertapp.IntegrationAccountInfo {
	return &alertapp.IntegrationAccountInfo{
		AccountID: "acc-1", OwnerTeam: "sre", Regions: []string{"cn-south-1", "cn-north-4"},
	}
}

func TestCheckAccountAccessMultiRegionPartialScopeDenied(t *testing.T) {
	// 用户只覆盖 cn-south-1：账号数据跨两个区域，任一区域越权即拒绝。
	checker := newCheckerWithGrant(grantWithScopes(regionScope("cn-south-1")))
	err := checker.CheckAccountAccess(context.Background(), "u-1", twoRegionAccount())
	if apperr.CodeOf(err) != apperr.CodePermissionDenied {
		t.Fatalf("expected permission denied for partial region scope, got %v", err)
	}
}

func TestCheckAccountAccessMultiRegionFullScopeAllowed(t *testing.T) {
	checker := newCheckerWithGrant(grantWithScopes(regionScope("cn-south-1", "cn-north-4")))
	if err := checker.CheckAccountAccess(context.Background(), "u-1", twoRegionAccount()); err != nil {
		t.Fatalf("user covering all account regions must pass: %v", err)
	}
}

func TestCheckAccountAccessTeamScopeCoversAllRegions(t *testing.T) {
	// team 数据范围与 region 无关：owner_team 命中即覆盖账号全部区域。
	checker := newCheckerWithGrant(grantWithScopes(teamScope("sre")))
	if err := checker.CheckAccountAccess(context.Background(), "u-1", twoRegionAccount()); err != nil {
		t.Fatalf("team scope must cover every region, got %v", err)
	}
}

func TestCheckAccountAccessSingleRegionAccount(t *testing.T) {
	checker := newCheckerWithGrant(grantWithScopes(regionScope("cn-south-1")))
	acc := &alertapp.IntegrationAccountInfo{AccountID: "acc-1", OwnerTeam: "sre", Regions: []string{"cn-south-1"}}
	if err := checker.CheckAccountAccess(context.Background(), "u-1", acc); err != nil {
		t.Fatalf("single region account with matching scope must pass: %v", err)
	}
}

func TestCheckAccountAccessEmptyRegionsFallsBackToTeamOnly(t *testing.T) {
	checker := newCheckerWithGrant(grantWithScopes(teamScope("sre")))
	acc := &alertapp.IntegrationAccountInfo{AccountID: "acc-1", OwnerTeam: "sre"}
	if err := checker.CheckAccountAccess(context.Background(), "u-1", acc); err != nil {
		t.Fatalf("empty regions must fall back to team-only check: %v", err)
	}
}
