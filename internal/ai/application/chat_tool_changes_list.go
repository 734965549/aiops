package application

import (
	"context"
	"fmt"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// 批次 J5b：changes.list 对话工具——自由浏览变更单（ops/ai-contract.md §10.12.1）。
// 区别于 changes.query 的证据锚点定点补查：无溯源约束，支持应用/关键词/状态/风险/时间窗过滤。
// 数据范围与变更管理 UI 同口径（对象无范围元数据，契约如实登记）。

// refreshChangesListObservation 浏览变更单并写入观测。
func (s *ChatService) refreshChangesListObservation(ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
	obs := s.checkTool(ctx, userID, chatToolChangesList)
	if !obs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if s.changeList == nil {
		obs.Status = "skipped"
		obs.Reason = "change list reader is not configured"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	query, status, reason := buildChangeListQueryWithWindow(params, s.analysisWindowFor(session, data), s.now().Unix())
	if status != "" {
		obs.Status = status
		obs.Reason = reason
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	result, err := s.changeList.List(ctx, userID, query)
	if err != nil {
		logger.From(ctx).Warn("ai chat change list query failed", logger.Error(err))
		obs.Status = EvidenceStatusError
		obs.Reason = "change list query failed"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if result == nil {
		obs.Status = EvidenceStatusError
		obs.Reason = "empty change list result"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	obs.Status = result.Status
	if obs.Status == "" {
		obs.Status = EvidenceStatusOK
	}
	obs.Reason = result.Reason
	if obs.Status != EvidenceStatusOK {
		obs.Summary = "变更浏览 " + obs.Status
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	releaseCount := len(result.ReleaseEvents)
	if len(result.Changes) == 0 && releaseCount == 0 {
		obs.Summary = "窗口内无变更单或发版事件"
	} else {
		obs.Summary = fmt.Sprintf("变更单 %d 条、发版事件 %d 条", len(result.Changes), releaseCount)
		if result.ReleaseStale {
			obs.Summary += "（发版数据可能不完整：同步已过期，不得表述为“没有发版”）"
		}
	}
	annotateChangeListLocalTimes(result.Changes, query.Timezone)
	annotateChangeReleaseLocalTimes(result.ReleaseEvents, query.Timezone)
	obs.Data = map[string]any{
		"changes": result.Changes, "limit": query.Limit,
		"release_events":          result.ReleaseEvents,
		"release_stale":           result.ReleaseStale,
		"release_last_success_at": result.ReleaseLastSuccessAt,
	}
	if query.Days > 0 {
		obs.Data["days"] = query.Days
	}
	if query.ApplicationID != "" {
		obs.Data["application_id"] = query.ApplicationID
	}
	if query.Status != "" {
		obs.Data["status"] = query.Status
	}
	annotateObservationWindow(&obs, AnalysisWindow{From: query.From, To: query.To, Source: query.TimeSource, Timezone: query.Timezone})
	obs.Data["time_label"] = query.TimeLabel
	s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
	return true
}
