package application

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/execution/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// task_service_scope.go 批次 Z4b 任务数据范围过滤职责：
// 端口定义、列表谓词注入与详情对象级判定。可见性语义与登记见 ops/execution-contract.md §5.2。

// OwnerTeamScopeResolver 解析用户数据范围允许的 owner_team 集合（批次 Z4b）。
// 与 alert/dashboard 模块同签名——装配层复用同一适配器实例（Go 接口结构化满足）。
type OwnerTeamScopeResolver interface {
	ResolveAccessibleOwnerTeams(ctx context.Context, userID string) (teams []string, hasAll bool, err error)
}

// SetOwnerTeamScopeResolver 注入数据范围解析端口。
func (s *TaskService) SetOwnerTeamScopeResolver(resolver OwnerTeamScopeResolver) {
	if s != nil {
		s.ownerTeamScope = resolver
	}
}

// applyScopeToFilter 把操作者数据范围注入列表过滤：创建者腿恒在（启用过滤时），
// owner_team 腿按解析结果；解析失败 fail-closed 返回错误不放行。
func (s *TaskService) applyScopeToFilter(ctx context.Context, actorUserID string, filter *domain.TaskFilter) error {
	if s.ownerTeamScope == nil || strings.TrimSpace(actorUserID) == "" {
		return nil
	}
	teams, hasAll, err := s.ownerTeamScope.ResolveAccessibleOwnerTeams(ctx, strings.TrimSpace(actorUserID))
	if err != nil {
		return wrapExecError(err, "resolve data scope failed")
	}
	if hasAll {
		return nil
	}
	filter.ScopeCreator = strings.TrimSpace(actorUserID)
	filter.ScopeOwnerTeams = teams
	return nil
}

// checkDetailScope 详情对象级数据范围判定：与列表同一谓词。
// 无端口/无操作者保持接入前行为；非 team 范围用户保留"非告警来源 OR 本人创建"
// 两腿（批次 G3）——创建者自身始终可读本人任务（创建者腿与团队归属无关）。
func (s *TaskService) checkDetailScope(ctx context.Context, taskID, actorUserID string) error {
	if s.ownerTeamScope == nil || strings.TrimSpace(actorUserID) == "" {
		return nil
	}
	teams, hasAll, err := s.ownerTeamScope.ResolveAccessibleOwnerTeams(ctx, strings.TrimSpace(actorUserID))
	if err != nil {
		return wrapExecError(err, "resolve data scope failed")
	}
	if hasAll {
		return nil
	}
	visible, err := s.tasks.VisibleForUser(ctx, taskID, strings.TrimSpace(actorUserID), teams)
	if err != nil {
		return wrapExecError(err, "check execution data scope failed")
	}
	if !visible {
		return apperr.New(apperr.CodePermissionDenied, "execution task is outside your data scope")
	}
	return nil
}

// checkWriteScope 写动作对象级数据范围判定（批次 G2）：
// confirm/reject/execute/rollback 与详情同一谓词；404 先于 403——
// 任务不存在判 not-found，存在但不可见判 permission-denied。
// 无端口/无操作者保持接入前行为（与 checkDetailScope 同口径）。
func (s *TaskService) checkWriteScope(ctx context.Context, taskID, actorUserID string) error {
	if s.ownerTeamScope == nil || strings.TrimSpace(actorUserID) == "" {
		return nil
	}
	taskID = strings.TrimSpace(taskID)
	if _, err := s.tasks.GetByID(ctx, taskID); err != nil {
		return wrapExecError(err, "load execution task failed")
	}
	return s.checkDetailScope(ctx, taskID, actorUserID)
}
