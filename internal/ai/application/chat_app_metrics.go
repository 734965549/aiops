package application

import (
	"context"
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// app.metrics.query 工具执行器（证据完备性 P1-6，design L8/§7.2）：
// 按工作负载锚定查询连接池/JVM 线程等应用指标，回答"应用是不是被连接池/线程打满"。
// 溯源约束（design §7.2）：工作负载必须来自 workload_resolution 证据，
// 指标名只能取白名单；锚点可选——缺省取告警时间窗，携带时必须贴近证据时间字段。
const (
	// appMetricsDefaultWindowSeconds 是缺省查询窗口（锚点前后各一半）。
	appMetricsDefaultWindowSeconds = 3600
	// appMetricsMaxWindowSeconds 是窗口上限：连接池/线程状态是现场证据，
	// 更长窗口的周期性判断由 CES 长窗口指标承担（P1-6 L10）。
	appMetricsMaxWindowSeconds = 6 * 3600
)

// refreshAppMetricsObservation 实现 app.metrics.query。
func (s *ChatService) refreshAppMetricsObservation(ctx context.Context, userID string, session *domain.Session, data *chatContextData, raw map[string]any) bool {
	obs := s.checkTool(ctx, userID, chatToolAppMetricsQuery)
	if !obs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if s.diagnosticAppMetrics == nil {
		obs.Status = EvidenceStatusSkipped
		obs.Reason = "application metrics collector is not configured"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	query, skip := derivePostgresEvidenceQuery(data.Alert, data.Resource)
	if skip != "" {
		obs.Status = EvidenceStatusSkipped
		obs.Reason = skip
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	params := chatAppMetricsQueryParams{}
	if _, err := decodeToolParams(raw, &params); err != nil {
		obs.Status = chatObservationStatusInvalidArgument
		obs.Reason = "invalid app.metrics.query params"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	metric := strings.ToLower(strings.TrimSpace(params.Metric))
	if !ApplicationMetricsWhitelisted(metric) {
		obs.Status = chatObservationStatusInvalidArgument
		obs.Reason = "metric not in whitelist: " + metric
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	cluster, namespace, name := params.Workload.values()
	scope, found := diagnosticWorkloadScope(data, cluster, namespace, name)
	if !found {
		obs.Status = EvidenceStatusSkipped
		obs.Reason = "workload scope not resolvable in session evidence"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	window := int64(params.WindowSeconds)
	if window <= 0 {
		window = appMetricsDefaultWindowSeconds
	}
	if window > appMetricsMaxWindowSeconds {
		obs.Status = chatObservationStatusInvalidArgument
		obs.Reason = fmt.Sprintf("window_seconds must be at most %d", appMetricsMaxWindowSeconds)
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	anchor := params.AnchorTime
	if anchor <= 0 {
		anchor = appMetricsFallbackAnchor(data)
	}
	if anchor <= 0 {
		obs.Status = EvidenceStatusSkipped
		obs.Reason = "no usable time anchor in session evidence"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	collectQuery := ApplicationMetricsCollectQuery{
		Metric: metric, WorkloadScope: scope,
		From: anchor - window/2, To: anchor + window/2,
		Aggregator: strings.TrimSpace(params.Aggregator),
	}
	result, err := s.diagnosticAppMetrics.CollectApplicationMetrics(ctx, userID, collectQuery)
	if err != nil {
		logger.From(ctx).Warn("application metrics targeted query failed", logger.Error(err))
		result = &ApplicationMetricsEvidenceResult{Status: EvidenceStatusError, Reason: "application metrics query failed"}
	}
	result = finalizeApplicationMetricsEvidence(ctx, s.postgresStore, query, result, s.postgresPayloadMaxBytes)
	obs.Status = result.Status
	obs.Reason = result.Reason
	obs.EvidenceID = result.EvidenceID
	obs.Summary = fmt.Sprintf("应用指标定点查询 %s：工作负载 %s 指标 %s 窗口内 %d 条序列", result.Status, scope.Label(), metric, len(result.Series))
	obs.Data = map[string]any{
		"status": result.Status, "reason": result.Reason, "evidence_id": result.EvidenceID,
		"schema_version": result.SchemaVersion, "resource_id": result.ResourceID,
		"window_start": result.WindowStart, "window_end": result.WindowEnd, "collected_at": result.CollectedAt,
		"metric": result.Metric, "series": result.Series, "limitations": result.Limitations,
		"truncated": result.Truncated, "matched_workload": scope.Label(),
		"time_note": "series 携带 first/last/peak/peak_at/avg/point_count 窗口统计；空序列且 limitation=no_series_for_workload_scope 表示该工作负载可能无 OTel 指标管道或命名未校准，不得据此断言连接池/线程无压力。",
	}
	s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
	if result.EvidenceID != "" {
		appendEvidenceEnvelope(data, EvidenceEnvelope{
			EvidenceID: result.EvidenceID, Type: "application_metrics", Status: result.Status,
			Subject: result.ResourceID, WindowStart: result.WindowStart, WindowEnd: result.WindowEnd,
			CollectedAt: result.CollectedAt, Payload: result, Purpose: "app_metrics_targeted_requery",
		})
	}
	return obs.Status == EvidenceStatusOK
}

// appMetricsFallbackAnchor 缺省锚点：优先 postgres 证据窗口末端（事故现场），
// 其次告警最近发生时间。
func appMetricsFallbackAnchor(data *chatContextData) int64 {
	if data == nil {
		return 0
	}
	if postgres := postgresEvidencePayload(data); postgres != nil && postgres.WindowEnd > 0 {
		return postgres.WindowEnd
	}
	if data.Alert != nil && data.Alert.LastSeenAt > 0 {
		return data.Alert.LastSeenAt
	}
	return 0
}
