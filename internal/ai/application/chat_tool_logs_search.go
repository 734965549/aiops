package application

import (
	"context"
	"fmt"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// 批次 J5c：logs.search 对话工具——自由日志检索（ops/ai-contract.md §10.12.1）。
// 区别于 logs.query 的工作负载+证据锚点定点补查：无溯源约束。
// 数据范围与 metrics.query 同一姿势（账号对象级授权，fail-closed）。

// refreshLogSearchObservation 自由检索日志并写入观测。
func (s *ChatService) refreshLogSearchObservation(ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
	obs := s.checkTool(ctx, userID, chatToolLogsSearch)
	if !obs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if s.logSearch == nil {
		obs.Status = "skipped"
		obs.Reason = "log search reader is not configured"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	query, status, reason := buildLogSearchQueryWithWindow(data.Resource, params, s.analysisWindowFor(session, data), s.now().Unix())
	if status != "" {
		obs.Status = status
		obs.Reason = reason
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	result, err := s.logSearch.Search(ctx, userID, query)
	if err != nil {
		logger.From(ctx).Warn("ai chat log search failed", logger.Error(err))
		obs.Status = EvidenceStatusError
		obs.Reason = "log search failed"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if result == nil {
		obs.Status = EvidenceStatusError
		obs.Reason = "empty log search result"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	obs.Status = result.Status
	if obs.Status == "" {
		obs.Status = EvidenceStatusOK
	}
	obs.Reason = result.Reason
	obs.EvidenceID = result.EvidenceID
	if obs.Status != EvidenceStatusOK {
		obs.Summary = "日志检索 " + obs.Status
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if len(result.Entries) == 0 {
		obs.Summary = "窗口内无匹配日志"
	} else {
		obs.Summary = fmt.Sprintf("日志 %d 条", len(result.Entries))
	}
	obs.Data = map[string]any{
		"entries": result.Entries, "limit": query.Limit, "account_id": query.AccountID,
	}
	if query.Minutes > 0 {
		obs.Data["minutes"] = query.Minutes
	}
	if query.Service != "" {
		obs.Data["service"] = query.Service
	}
	if query.Keyword != "" {
		obs.Data["keyword"] = query.Keyword
	}
	if query.TraceID != "" {
		obs.Data["trace_id"] = query.TraceID
	}
	if query.MinSeverity != "" {
		obs.Data["min_severity"] = query.MinSeverity
	}
	annotateObservationWindow(&obs, AnalysisWindow{From: query.From, To: query.To, Source: query.TimeSource, Timezone: query.Timezone})
	obs.Data["time_label"] = query.TimeLabel
	s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
	return true
}
