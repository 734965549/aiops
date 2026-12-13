package application

import (
	"context"
	"sort"
	"strings"

	alertdomain "github.com/734965549/aiops/internal/alert/domain"
	execdomain "github.com/734965549/aiops/internal/execution/domain"
)

// OwnerTeamScopeResolver 解析当前用户数据范围允许的 owner_team 集合（批次 2）。
// 与 alert 模块同签名——装配层可复用同一适配器实例（Go 接口结构化满足）。
type OwnerTeamScopeResolver interface {
	ResolveAccessibleOwnerTeams(ctx context.Context, userID string) (teams []string, hasAll bool, err error)
}

// ownerTeamScope 一次请求的解析结果；byPass 表示不过滤（无端口/无操作者/all 范围）。
type ownerTeamScope struct {
	teams       []string
	strictEmpty bool   // 仅非 team 范围用户：告警派生块严格返回空集
	userID      string // 批次 Z4b：执行可见性的创建者腿需要操作者身份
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
		return ownerTeamScope{strictEmpty: true, userID: strings.TrimSpace(userID)}, nil
	}
	return ownerTeamScope{teams: teams, userID: strings.TrimSpace(userID)}, nil
}

// scopedStatsReader 包装 StatsReader，为每次告警查询注入数据范围（批次 2）。
// 批次 Z4b 起同时收窄执行派生查询（创建者腿 + 告警派生腿，与执行模块同一谓词）；
// 变更/事件计数无归属载体不过滤（协作对象设计决策，ops/dashboard-contract.md 登记）。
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

// 执行计数/列表收窄（批次 Z4b）：创建者腿恒在——strictEmpty 用户也可见本人创建的执行
// （与告警严格空集语义不同：创建者腿是归属事实而非团队派生）。
func (r scopedStatsReader) CountTasks(ctx context.Context, filter execdomain.TaskFilter) (int64, error) {
	if r.scope.userID != "" {
		filter.ScopeCreator = r.scope.userID
		filter.ScopeOwnerTeams = r.scope.teams
	}
	return r.StatsReader.CountTasks(ctx, filter)
}

func (r scopedStatsReader) ListTasks(ctx context.Context, filter execdomain.TaskFilter) ([]execdomain.Task, error) {
	if r.scope.userID != "" {
		filter.ScopeCreator = r.scope.userID
		filter.ScopeOwnerTeams = r.scope.teams
	}
	return r.StatsReader.ListTasks(ctx, filter)
}

// cacheKey 范围指纹：all/绕过为 "all"；启用过滤的用户按 userID+teams 联合指纹——
// 批次 Z4b 起执行可见性含创建者腿，同 team 不同用户的可见集已不相同，
// 缓存键必须用户级隔离（批次 2 防泄露口径的必然收紧）；不同指纹绝不共享。
func (sc ownerTeamScope) cacheKey() string {
	if sc.strictEmpty {
		return "none:u:" + sc.userID
	}
	if len(sc.teams) == 0 {
		return "all"
	}
	sorted := append([]string(nil), sc.teams...)
	sort.Strings(sorted)
	return "teams:" + strings.Join(sorted, ",") + ":u:" + sc.userID
}

// scopedStats 按解析结果包装读口；无需过滤时原样返回避免装饰开销。
func scopedStats(stats StatsReader, scope ownerTeamScope) StatsReader {
	if len(scope.teams) == 0 && !scope.strictEmpty {
		return stats
	}
	return scopedStatsReader{StatsReader: stats, scope: scope}
}
