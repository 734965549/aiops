package application

import (
	"context"
	"fmt"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// 批次 J5d：traces.search / topology.get 对话工具（ops/ai-contract.md §10.12.1/§10.12.2）。
// 自由链路检索与服务拓扑快照——cloud.traces.query / cloud.topology.get 规划愿景的实现。

// refreshTraceSearchObservation 自由检索链路并写入观测。
func (s *ChatService) refreshTraceSearchObservation(ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
	obs := s.checkTool(ctx, userID, chatToolTracesSearch)
	if !obs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if s.traceSearch == nil {
		obs.Status = "skipped"
		obs.Reason = "trace search reader is not configured"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	query, status, reason := buildTraceSearchQueryWithWindow(data.Resource, params, s.analysisWindowFor(session, data), s.now().Unix())
	if status != "" {
		obs.Status = status
		obs.Reason = reason
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	result, err := s.traceSearch.Search(ctx, userID, query)
	if err != nil {
		logger.From(ctx).Warn("ai chat trace search failed", logger.Error(err))
		obs.Status = EvidenceStatusError
		obs.Reason = "trace search failed"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if result == nil {
		obs.Status = EvidenceStatusError
		obs.Reason = "empty trace search result"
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
		obs.Summary = "链路检索 " + obs.Status
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if len(result.Spans) == 0 {
		obs.Summary = "窗口内无匹配链路"
	} else {
		obs.Summary = fmt.Sprintf("链路 span %d 条", len(result.Spans))
	}
	obs.Data = map[string]any{
		"spans": result.Spans, "limit": query.Limit, "account_id": query.AccountID,
	}
	if query.Minutes > 0 {
		obs.Data["minutes"] = query.Minutes
	}
	if query.Service != "" {
		obs.Data["service"] = query.Service
	}
	if query.TraceID != "" {
		obs.Data["trace_id"] = query.TraceID
	}
	if query.ErrorOnly {
		obs.Data["error_only"] = true
	}
	annotateObservationWindow(&obs, AnalysisWindow{From: query.From, To: query.To, Source: query.TimeSource, Timezone: query.Timezone})
	obs.Data["time_label"] = query.TimeLabel
	s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
	return true
}

// refreshTopologyGetObservation 读取服务依赖拓扑快照并写入观测。
func (s *ChatService) refreshTopologyGetObservation(ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
	obs := s.checkTool(ctx, userID, chatToolTopologyGet)
	if !obs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if s.topologyGet == nil {
		obs.Status = "skipped"
		obs.Reason = "topology reader is not configured"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	query, status, reason := buildTopologyGetQueryWithWindow(data.Resource, params, s.analysisWindowFor(session, data), s.now().Unix())
	if status != "" {
		obs.Status = status
		obs.Reason = reason
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	result, err := s.topologyGet.Get(ctx, userID, query)
	if err != nil {
		logger.From(ctx).Warn("ai chat topology query failed", logger.Error(err))
		obs.Status = EvidenceStatusError
		obs.Reason = "topology query failed"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if result == nil {
		obs.Status = EvidenceStatusError
		obs.Reason = "empty topology result"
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
		obs.Summary = "拓扑读取 " + obs.Status
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	obs.Summary = fmt.Sprintf("拓扑快照 %d 节点 %d 边", len(result.Nodes), len(result.Edges))
	obs.Data = map[string]any{
		"nodes": result.Nodes, "edges": result.Edges,
		"account_id": query.AccountID, "truncated": result.Truncated,
	}
	if query.Minutes > 0 {
		obs.Data["minutes"] = query.Minutes
	}
	if query.ApplicationID != "" {
		obs.Data["application_id"] = query.ApplicationID
	}
	annotateObservationWindow(&obs, AnalysisWindow{From: query.From, To: query.To, Source: query.TimeSource, Timezone: query.Timezone})
	obs.Data["time_label"] = query.TimeLabel
	s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
	return true
}
