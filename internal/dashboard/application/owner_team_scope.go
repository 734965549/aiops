package application

import (
	"context"
	"sort"
	"strings"

	alertdomain "github.com/734965549/aiops/internal/alert/domain"
)

// OwnerTeamScopeResolver 解析当前用户数据范围允许的 owner_team 集合（批次 2）。
// 与 alert 模块同签名——装配层可复用同一适配器实例（Go 接口结构化满足）。
type OwnerTeamScopeResolver interface {
	ResolveAccessibleOwnerTeams(ctx context.Context, userID string) (teams []string, hasAll bool, err error)
}

// ownerTeamScope 一次请求的解析结果；byPass 表示不过滤（无端口/无操作者/all 范围）。
type ownerTeamScope struct {
	teams       []string
	strictEmpty bool // 仅非 team 范围用户：告警派生块严格返回空集
}

// resolveOwnerTeamScope 统一三种服务的解析语义。
// resolver 为 nil 或 userID 为空时不过滤（接入前行为不变）；
// 解析失败返回错误由调用方决定传播或降级——dashboard 选择传播（安全相关失败不应静默放宽）。
func resolveOwnerTeamScope(ctx context.Context, resolver OwnerTeamScopeResolver, userID string) (ownerTeamScope, error) {
	if resolver == nil || strings.TrimSpace(userID) == "" {
		return ownerTeamScope{}, nil
	}
	teams, hasAll, err := resolver.ResolveAccessibleOwnerTeams(ctx, strings.TrimSpace(userID))
	if err != nil {
		return ownerTeamScope{}, err
	}
	if hasAll {
		return ownerTeamScope{}, nil
	}
	if len(teams) == 0 {
		return ownerTeamScope{strictEmpty: true}, nil
	}
	return ownerTeamScope{teams: teams}, nil
}

// scopedStatsReader 包装 StatsReader，为每次告警查询注入数据范围（批次 2）。
// 只收窄告警派生查询；执行任务/变更/事件计数不在批次 2 范围（蓝图决策：执行过滤后续批次）。
type scopedStatsReader struct {
	StatsReader
	scope ownerTeamScope
}

func (r scopedStatsReader) CountAlerts(ctx context.Context, filter alertdomain.AlertFilter) (int64, error) {
	if r.scope.strictEmpty {
		return 0, nil
	}
	if len(r.scope.teams) > 0 {
		filter.OwnerTeams = r.scope.teams
	}
	return r.StatsReader.CountAlerts(ctx, filter)
}

func (r scopedStatsReader) ListAlerts(ctx context.Context, filter alertdomain.AlertFilter) ([]alertdomain.Alert, error) {
	if r.scope.strictEmpty {
		return []alertdomain.Alert{}, nil
	}
	if len(r.scope.teams) > 0 {
		filter.OwnerTeams = r.scope.teams
	}
	return r.StatsReader.ListAlerts(ctx, filter)
}

// cacheKey 范围指纹：all/绕过为 "all"，严格空集为 "none"，team 集合取排序后拼接。
// 同一指纹的用户共享缓存安全（可见集相同）；不同指纹绝不共享（批次 2 防泄露）。
func (sc ownerTeamScope) cacheKey() string {
	if sc.strictEmpty {
		return "none"
	}
	if len(sc.teams) == 0 {
		return "all"
	}
	sorted := append([]string(nil), sc.teams...)
	sort.Strings(sorted)
	return "teams:" + strings.Join(sorted, ",")
}

// scopedStats 按解析结果包装读口；无需过滤时原样返回避免装饰开销。
func scopedStats(stats StatsReader, scope ownerTeamScope) StatsReader {
	if len(scope.teams) == 0 && !scope.strictEmpty {
		return stats
	}
	return scopedStatsReader{StatsReader: stats, scope: scope}
}
