package application

import (
	"context"
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/ai/domain"
	aievidence "github.com/734965549/aiops/internal/ai/evidence"
	"github.com/734965549/aiops/pkg/logger"
)

// P1-5 应用侧定点补查工具执行器（design §7.2）：
// trace.query / logs.query / changes.query。
// 参数已在桥接层通过溯源校验；执行器只负责查询构造、采集、定稿与观测输出。

// diagnosticWorkloadScope 从会话 workload_resolution 证据中查找溯源校验过的工作负载，
// 还原检索所需的 namespace/kind/name/pod 范围。找不到时返回 false——
// 桥接层溯源校验保证理论可达，防御性降级避免脏数据 panic。
func diagnosticWorkloadScope(data *chatContextData, cluster, namespace, name string) (aievidence.ApplicationLogWorkloadScope, bool) {
	if data == nil {
		return aievidence.ApplicationLogWorkloadScope{}, false
	}
	for _, env := range data.EvidenceItems {
		result, ok := env.Payload.(*WorkloadResolutionEvidenceResult)
		if !ok || result == nil {
			continue
		}
		for _, resolution := range result.Resolutions {
			if resolution.Granularity != aievidence.WorkloadGranularityWorkload || resolution.Ambiguous {
				continue
			}
			if !strings.EqualFold(resolution.WorkloadName, name) {
				continue
			}
			if namespace != "" && !strings.EqualFold(resolution.Namespace, namespace) {
				continue
			}
			if cluster != "" && !strings.EqualFold(resolution.ClusterName, cluster) && !strings.EqualFold(resolution.ClusterResourceID, cluster) {
				continue
			}
			return aievidence.ApplicationLogWorkloadScope{
				Namespace: resolution.Namespace, WorkloadKind: resolution.WorkloadKind,
				WorkloadName: resolution.WorkloadName, PodName: resolution.PodName,
			}, true
		}
	}
	return aievidence.ApplicationLogWorkloadScope{}, false
}

// refreshTraceQueryObservation 实现 trace.query：
// 按工作负载 k8s 属性过滤 + 时间锚点检索调用链 db span（P1-4b 采集器复用）。
func (s *ChatService) refreshTraceQueryObservation(ctx context.Context, userID string, session *domain.Session, data *chatContextData, raw map[string]any) bool {
	obs := s.checkTool(ctx, userID, chatToolTraceQuery)
	if !obs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if s.diagnosticTraces == nil {
		obs.Status = EvidenceStatusSkipped
		obs.Reason = "trace evidence collector is not configured"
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
	params := chatTraceQueryParams{}
	if _, err := decodeToolParams(raw, &params); err != nil {
		obs.Status = chatObservationStatusInvalidArgument
		obs.Reason = "invalid trace.query params"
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
	anchor := params.AnchorTime
	window := int64(params.WindowSeconds)
	if window <= 0 {
		window = 120
	}
	collectQuery := TraceEvidenceCollectQuery{
		AccountID: query.AccountID, Region: query.Region,
		InstanceID: query.InstanceID, ResourceID: query.ResourceID,
		From: anchor - window, To: anchor + window,
		Anchors:             []ApplicationLogAnchor{{Unix: anchor, Label: "user_requested_anchor"}},
		AnchorWindowSeconds: int(window),
		WorkloadScopes:      []ApplicationLogWorkloadScope{scope},
	}
	result, err := s.diagnosticTraces.CollectTraces(ctx, userID, collectQuery)
	if err != nil {
		logger.From(ctx).Warn("trace targeted query failed", logger.Error(err))
		result = &TraceEvidenceResult{Status: EvidenceStatusError, Reason: "trace query failed"}
	}
	result = finalizeTraceEvidence(ctx, s.postgresStore, query, result, "", s.postgresPayloadMaxBytes)
	obs.Status = result.Status
	obs.Reason = result.Reason
	obs.EvidenceID = result.EvidenceID
	obs.Summary = fmt.Sprintf("调用链定点查询 %s：工作负载 %s 锚点窗口内命中 %d 条 db span", result.Status, scope.Label(), len(result.Spans))
	obs.Data = map[string]any{
		"status": result.Status, "reason": result.Reason, "evidence_id": result.EvidenceID,
		"schema_version": result.SchemaVersion, "resource_id": result.ResourceID, "instance_id": result.InstanceID,
		"window_start": result.WindowStart, "window_end": result.WindowEnd, "collected_at": result.CollectedAt,
		"spans": result.Spans, "limitations": result.Limitations, "truncated": result.Truncated,
		"matched_workload": scope.Label(),
	}
	s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
	if result.EvidenceID != "" {
		appendEvidenceEnvelope(data, EvidenceEnvelope{
			EvidenceID: result.EvidenceID, Type: "trace", Status: result.Status,
			Subject: result.ResourceID, WindowStart: result.WindowStart, WindowEnd: result.WindowEnd,
			CollectedAt: result.CollectedAt, Payload: result, Purpose: "trace_targeted_requery",
		})
	}
	return obs.Status == EvidenceStatusOK
}

// refreshLogsQueryObservation 实现 logs.query：
// 按工作负载锚定 + 场景白名单关键字 + 时间锚点检索应用日志。
func (s *ChatService) refreshLogsQueryObservation(ctx context.Context, userID string, session *domain.Session, data *chatContextData, raw map[string]any) bool {
	obs := s.checkTool(ctx, userID, chatToolLogsQuery)
	if !obs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if s.diagnosticAppLogs == nil {
		obs.Status = EvidenceStatusSkipped
		obs.Reason = "application log collector is not configured"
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
	params := chatLogsQueryParams{}
	if _, err := decodeToolParams(raw, &params); err != nil {
		obs.Status = chatObservationStatusInvalidArgument
		obs.Reason = "invalid logs.query params"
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
	anchor := params.AnchorTime
	window := int64(params.WindowSeconds)
	if window <= 0 {
		window = 120
	}
	keywords := make([]string, 0, len(params.Keywords))
	for _, keyword := range params.Keywords {
		if trimmed := strings.TrimSpace(keyword); trimmed != "" {
			keywords = append(keywords, trimmed)
		}
	}
	minSeverity := params.MinSeverity
	if strings.TrimSpace(minSeverity) == "" {
		minSeverity = "WARN"
	}
	collectQuery := ApplicationLogCollectQuery{
		From: anchor - window, To: anchor + window,
		Anchors:             []ApplicationLogAnchor{{Unix: anchor, Label: "user_requested_anchor"}},
		AnchorWindowSeconds: int(window),
		Keywords:            keywords,
		MinSeverity:         minSeverity,
		WorkloadScopes:      []ApplicationLogWorkloadScope{scope},
	}
	result, err := s.diagnosticAppLogs.CollectApplicationLogs(ctx, userID, collectQuery)
	if err != nil {
		logger.From(ctx).Warn("application log targeted query failed", logger.Error(err))
		result = &ApplicationLogEvidenceResult{Status: EvidenceStatusError, Reason: "application log query failed"}
	}
	result = finalizeApplicationLogEvidence(ctx, s.postgresStore, query, result, s.postgresPayloadMaxBytes)
	obs.Status = result.Status
	obs.Reason = result.Reason
	obs.EvidenceID = result.EvidenceID
	obs.Summary = fmt.Sprintf("应用日志定点查询 %s：工作负载 %s 锚点窗口内 %d 条日志", result.Status, scope.Label(), len(result.Entries))
	obs.Data = map[string]any{
		"status": result.Status, "reason": result.Reason, "evidence_id": result.EvidenceID,
		"schema_version": result.SchemaVersion, "resource_id": result.ResourceID,
		"window_start": result.WindowStart, "window_end": result.WindowEnd, "collected_at": result.CollectedAt,
		"entries": result.Entries, "limitations": result.Limitations, "truncated": result.Truncated,
		"matched_workload": scope.Label(), "keywords": keywords, "min_severity": minSeverity,
	}
	s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
	if result.EvidenceID != "" {
		appendEvidenceEnvelope(data, EvidenceEnvelope{
			EvidenceID: result.EvidenceID, Type: "application_log", Status: result.Status,
			Subject: result.ResourceID, WindowStart: result.WindowStart, WindowEnd: result.WindowEnd,
			CollectedAt: result.CollectedAt, Payload: result, Purpose: "logs_targeted_requery",
		})
	}
	return obs.Status == EvidenceStatusOK
}

// refreshChangesQueryObservation 实现 changes.query：
// 锚点前 24h 窗口查询应用变更（应用维度；工作负载维度查询属 P1-6）。
// 变更记录是 CMDB 持久事实，采集不快照落库（与 W10a 同一取舍），
// 观测即工具结果；溯源参数（锚点/可选工作负载）已在桥接层校验。
func (s *ChatService) refreshChangesQueryObservation(ctx context.Context, userID string, session *domain.Session, data *chatContextData, raw map[string]any) bool {
	obs := s.checkTool(ctx, userID, chatToolChangesQuery)
	if !obs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if s.recentChanges == nil {
		obs.Status = EvidenceStatusSkipped
		obs.Reason = "recent changes port is not configured"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	applicationID := ""
	if data != nil && data.Alert != nil {
		applicationID = data.Alert.ApplicationID
	}
	if applicationID == "" {
		obs.Status = EvidenceStatusSkipped
		obs.Reason = "no application binding in alert context"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	params := chatChangesQueryParams{}
	if _, err := decodeToolParams(raw, &params); err != nil {
		obs.Status = chatObservationStatusInvalidArgument
		obs.Reason = "invalid changes.query params"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	anchor := params.AnchorTime
	result, err := s.recentChanges.CollectRecentChanges(ctx, userID, RecentChangesQuery{
		ApplicationID: applicationID,
		WindowStart:   anchor - recentChangesLookbackSeconds, WindowEnd: anchor,
		Limit: recentChangesLimit,
	})
	if err != nil {
		logger.From(ctx).Warn("changes targeted query failed", logger.Error(err))
		result = &RecentChangesResult{Status: EvidenceStatusError, Reason: "changes query failed"}
	}
	obs.Status = result.Status
	obs.Reason = result.Reason
	items := make([]map[string]any, 0, len(result.Items))
	for _, item := range result.Items {
		items = append(items, map[string]any{
			"change_id": item.ChangeID, "title": item.Title, "change_type": item.ChangeType,
			"risk_level": item.RiskLevel, "status": item.Status, "version": item.Version,
			"scheduled_at": item.ScheduledAt, "finished_at": item.FinishedAt,
		})
	}
	obs.Summary = fmt.Sprintf("变更定点查询 %s：锚点前 24h 窗口内该应用 %d 项变更", result.Status, len(result.Items))
	obs.Data = map[string]any{
		"status": result.Status, "reason": result.Reason,
		"application_id": applicationID, "window_start": anchor - recentChangesLookbackSeconds, "window_end": anchor,
		"items": items, "change_count": len(result.Items), "truncated": result.Truncated,
	}
	s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
	for _, env := range envelopesFromRecentChanges(result) {
		appendEvidenceEnvelope(data, env)
	}
	return obs.Status == EvidenceStatusOK
}
