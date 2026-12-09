package application

import "context"

// OwnerTeamScopeResolver 解析当前用户数据范围允许的 owner_team 集合（批次 2）。
// hasAll=true 表示无数据范围或具备 all 范围，调用方跳过过滤；
// hasAll=false 且 teams 为空表示用户仅持有非 team 范围（严格语义下列表为空）。
type OwnerTeamScopeResolver interface {
	ResolveAccessibleOwnerTeams(ctx context.Context, userID string) (teams []string, hasAll bool, err error)
}
