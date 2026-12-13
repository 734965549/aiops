package application

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/ticket/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// service_scope.go 批次 G1 工单数据范围过滤职责：
// 端口定义、列表谓词注入与对象级判定。可见性语义与登记见 ops/ticket-contract.md。
//
// 谓词设计与 execution 对齐（批次 G3 决策对照）：
//   - 无 alert 链接的工单 ↔ 非告警来源执行任务：无归属载体的协同对象，全员可见；
//   - 有 alert 链接的工单 ↔ 告警来源执行任务：本人相关（creator/assignee/participant，
//     工单特有的协同关系腿）OR 任一链接告警在 owner_team 派生链内。

// OwnerTeamScopeResolver 解析用户数据范围允许的 owner_team 集合（批次 G1）。
// 与 alert/execution/dashboard 模块同签名——装配层复用同一适配器实例（Go 接口结构化满足）。
type OwnerTeamScopeResolver interface {
	ResolveAccessibleOwnerTeams(ctx context.Context, userID string) (teams []string, hasAll bool, err error)
}

// SetOwnerTeamScopeResolver 注入数据范围解析端口。
func (s *Service) SetOwnerTeamScopeResolver(resolver OwnerTeamScopeResolver) {
	if s != nil {
		s.ownerTeamScope = resolver
	}
}

// applyScopeToFilter 把操作者数据范围注入列表过滤；解析失败 fail-closed 返回错误不放行。
func (s *Service) applyScopeToFilter(ctx context.Context, actorUserID string, filter *domain.Filter) error {
	if s.ownerTeamScope == nil || strings.TrimSpace(actorUserID) == "" {
		return nil
	}
	teams, hasAll, err := s.ownerTeamScope.ResolveAccessibleOwnerTeams(ctx, strings.TrimSpace(actorUserID))
	if err != nil {
		return mapError(err)
	}
	if hasAll {
		return nil
	}
	filter.ScopeUserID = strings.TrimSpace(actorUserID)
	filter.ScopeOwnerTeams = teams
	return nil
}

// checkScope 对象级数据范围判定（读详情与全部写动作/附件/AI 子操作共用）：
// 与列表同一谓词。调用方须先完成存在性装载（404 先于 403——
// 不存在判 not-found，存在但不可见判 permission-denied）。
// 无端口/无操作者保持接入前行为；解析失败 fail-closed 不放行。
func (s *Service) checkScope(ctx context.Context, ticketID, actorUserID string) error {
	if s.ownerTeamScope == nil || strings.TrimSpace(actorUserID) == "" {
		return nil
	}
	teams, hasAll, err := s.ownerTeamScope.ResolveAccessibleOwnerTeams(ctx, strings.TrimSpace(actorUserID))
	if err != nil {
		return mapError(err)
	}
	if hasAll {
		return nil
	}
	visible, err := s.repo.VisibleForUser(ctx, strings.TrimSpace(ticketID), strings.TrimSpace(actorUserID), teams)
	if err != nil {
		return mapError(err)
	}
	if !visible {
		return apperr.New(apperr.CodePermissionDenied, "ticket is outside your data scope")
	}
	return nil
}
