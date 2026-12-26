package application

import (
	"context"
	"fmt"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// P1-5 RDS 侧定点补查工具执行器（design §7.2）：
// postgres.session.lifecycle / postgres.db_log.query / workload.resolve。
// 参数已在桥接层通过溯源校验（chat_tool_provenance.go）——执行器消费的
// pid/锚点/窗口都是已验证的证据内值；这里的 decode 只处理类型塑形。
// 每次执行结果定稿落库为独立证据（fail-closed 语义与主链一致），
// 写关联与审计由 appendToolResult 统一承担。

// positiveDiagnosticPids 过滤非正 pid，保留已溯源校验的会话 id 顺序。
func positiveDiagnosticPids(pids []int32) []int32 {
	out := make([]int32, 0, len(pids))
	for _, pid := range pids {
		if pid > 0 {
			out = append(out, pid)
		}
	}
	return out
}

// refreshSessionLifecycleObservation 实现 postgres.session.lifecycle：
// 按告警推导的同一实例坐标重拉会话现场（不触发日志/调用链子链），
// 观测聚焦溯源校验过的 pid 集合的生命周期明细。
func (s *ChatService) refreshSessionLifecycleObservation(ctx context.Context, userID string, session *domain.Session, data *chatContextData, raw map[string]any) bool {
	obs := s.checkTool(ctx, userID, chatToolSessionLifecycle)
	if !obs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if s.diagnosticTargeted == nil {
		obs.Status = EvidenceStatusSkipped
		obs.Reason = "targeted query port is not configured"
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
	params := chatSessionLifecycleParams{}
	if _, err := decodeToolParams(raw, &params); err != nil {
		obs.Status = chatObservationStatusInvalidArgument
		obs.Reason = "invalid postgres.session.lifecycle params"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	pids := positiveDiagnosticPids(params.Pids)
	result, err := s.diagnosticTargeted.CollectSessionActivity(ctx, userID, query)
	if err != nil {
		logger.From(ctx).Warn("session lifecycle re-query failed", logger.Error(err))
		result = &PostgresEvidenceResult{Status: EvidenceStatusError, Reason: "session activity re-query failed"}
	}
	result = finalizePostgresEvidenceWithMetric(ctx, s.postgresStore, query, result, s.postgresPayloadMaxBytes, alertMetricEvidence(data))
	obs.Status = result.Status
	obs.Reason = result.Reason
	obs.EvidenceID = result.EvidenceID
	// 观测聚焦：只输出溯源 pid 的生命周期；完整证据已落库，聚焦只是模型视图裁剪。
	focused := make([]PostgresSessionLifecycle, 0, len(pids))
	for _, lc := range result.SessionLifecycles {
		for _, pid := range pids {
			if lc.SessionID == pid {
				focused = append(focused, lc)
			}
		}
	}
	matched := len(focused)
	obs.Summary = fmt.Sprintf("会话生命周期补查 %s：%d 个请求 pid 中 %d 个在新采集中仍有记录", result.Status, len(pids), matched)
	obs.Data = map[string]any{
		"status": result.Status, "reason": result.Reason, "evidence_id": result.EvidenceID,
		"schema_version": result.SchemaVersion, "resource_id": result.ResourceID, "instance_id": result.InstanceID,
		"window_start": result.WindowStart, "window_end": result.WindowEnd, "collected_at": result.CollectedAt,
		"requested_pids": pids, "matched_pid_count": matched,
		"session_lifecycles": focused,
		"truncated":          result.Truncated,
	}
	if matched == 0 && result.Status == EvidenceStatusOK {
		obs.Summary = fmt.Sprintf("会话生命周期补查：请求 pid 在新采集窗口内已无记录（会话可能已结束；结束方式见 db_log 证据）")
		obs.Data["limitation"] = "pids_absent_in_refresh_window"
	}
	s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
	for _, env := range envelopesFromPostgresEvidence(result) {
		if env.EvidenceID == result.EvidenceID {
			env.Purpose = "session_lifecycle_requery"
		}
		appendEvidenceEnvelope(data, env)
	}
	return obs.Status == EvidenceStatusOK
}

// refreshDBLogQueryObservation 实现 postgres.db_log.query：
// 时间锚点 ±窗口（≤10 分钟，溯源校验已卡上限）窄窗口重查慢/错误日志。
func (s *ChatService) refreshDBLogQueryObservation(ctx context.Context, userID string, session *domain.Session, data *chatContextData, raw map[string]any) bool {
	obs := s.checkTool(ctx, userID, chatToolDBLogQuery)
	if !obs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if s.diagnosticTargeted == nil {
		obs.Status = EvidenceStatusSkipped
		obs.Reason = "targeted query port is not configured"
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
	params := chatDBLogQueryParams{}
	if _, err := decodeToolParams(raw, &params); err != nil {
		obs.Status = chatObservationStatusInvalidArgument
		obs.Reason = "invalid postgres.db_log.query params"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	anchor := params.AnchorTime
	window := int64(params.WindowSeconds)
	if window <= 0 {
		window = 120
	}
	if window > dbLogQueryMaxWindowSeconds {
		window = dbLogQueryMaxWindowSeconds
	}
	query.From = anchor - window
	query.To = anchor + window
	result, err := s.diagnosticTargeted.CollectDBLogsTargeted(ctx, userID, query)
	if err != nil {
		logger.From(ctx).Warn("db log targeted re-query failed", logger.Error(err))
		result = &PostgresDBLogEvidenceResult{Status: EvidenceStatusError, Reason: "db log re-query failed"}
	}
	result = finalizePostgresDBLogEvidence(ctx, s.postgresStore, query, result, s.postgresPayloadMaxBytes)
	obs.Status = result.Status
	obs.Reason = result.Reason
	obs.EvidenceID = result.EvidenceID
	obs.Summary = fmt.Sprintf("数据库日志定点查询 %s：锚点 %+d 秒窗口内慢日志 %d 条 / 错误日志 %d 条",
		result.Status, window, len(result.SlowLogs), len(result.ErrorLogs))
	obs.Data = map[string]any{
		"status": result.Status, "reason": result.Reason, "evidence_id": result.EvidenceID,
		"schema_version": result.SchemaVersion, "resource_id": result.ResourceID, "instance_id": result.InstanceID,
		"window_start": result.WindowStart, "window_end": result.WindowEnd, "collected_at": result.CollectedAt,
		"slow_logs": result.SlowLogs, "error_logs": result.ErrorLogs,
		"session_end_events": result.SessionEndEvents,
		"truncated":          result.Truncated, "limitations": result.Limitations,
	}
	s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
	if result.EvidenceID != "" {
		appendEvidenceEnvelope(data, EvidenceEnvelope{
			EvidenceID: result.EvidenceID, Type: "postgres_db_log", Status: result.Status,
			Subject: result.ResourceID, WindowStart: result.WindowStart, WindowEnd: result.WindowEnd,
			CollectedAt: result.CollectedAt, Payload: result, Purpose: "db_log_targeted_requery",
		})
	}
	return obs.Status == EvidenceStatusOK
}

// refreshWorkloadResolveObservation 实现 workload.resolve：
// 服务端重拉会话，在内存中为溯源 pid 完成完整 IP→工作负载匹配（IP 不落库）。
func (s *ChatService) refreshWorkloadResolveObservation(ctx context.Context, userID string, session *domain.Session, data *chatContextData, raw map[string]any) bool {
	obs := s.checkTool(ctx, userID, chatToolWorkloadResolve)
	if !obs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if s.diagnosticTargeted == nil {
		obs.Status = EvidenceStatusSkipped
		obs.Reason = "targeted query port is not configured"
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
	params := chatWorkloadResolveParams{}
	if _, err := decodeToolParams(raw, &params); err != nil {
		obs.Status = chatObservationStatusInvalidArgument
		obs.Reason = "invalid workload.resolve params"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	pids := positiveDiagnosticPids(params.Pids)
	result, err := s.diagnosticTargeted.ResolveSessionWorkloads(ctx, userID, query, pids)
	if err != nil {
		logger.From(ctx).Warn("workload resolve re-query failed", logger.Error(err))
		result = &WorkloadResolutionEvidenceResult{Status: EvidenceStatusError, Reason: "workload resolve failed"}
	}
	result = finalizeWorkloadResolutionEvidence(ctx, s.postgresStore, query, result, "", s.postgresPayloadMaxBytes)
	obs.Status = result.Status
	obs.Reason = result.Reason
	obs.EvidenceID = result.EvidenceID
	resolved := 0
	for _, item := range result.Resolutions {
		if item.Granularity == "workload" && !item.Ambiguous {
			resolved++
		}
	}
	obs.Summary = fmt.Sprintf("工作负载解析补查 %s：%d 个 pid 中 %d 个解析到工作负载级", result.Status, len(result.Resolutions), resolved)
	obs.Data = map[string]any{
		"status": result.Status, "reason": result.Reason, "evidence_id": result.EvidenceID,
		"schema_version": result.SchemaVersion, "resource_id": result.ResourceID, "instance_id": result.InstanceID,
		"window_start": result.WindowStart, "window_end": result.WindowEnd, "collected_at": result.CollectedAt,
		"resolutions": result.Resolutions, "limitations": result.Limitations,
	}
	s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
	if result.EvidenceID != "" {
		appendEvidenceEnvelope(data, EvidenceEnvelope{
			EvidenceID: result.EvidenceID, Type: "workload_resolution", Status: result.Status,
			Subject: result.ResourceID, WindowStart: result.WindowStart, WindowEnd: result.WindowEnd,
			CollectedAt: result.CollectedAt, Payload: result, Purpose: "workload_resolve_requery",
		})
	}
	return obs.Status == EvidenceStatusOK
}
