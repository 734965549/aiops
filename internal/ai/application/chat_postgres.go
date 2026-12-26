package application

import (
	"context"
	"fmt"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/pkg/logger"
)

func (s *ChatService) collectPostgresObservation(ctx context.Context, userID string, alert *AlertContext, metricEvidence *MetricEvidenceResult, windows ...AnalysisWindow) (*ChatObservation, *PostgresEvidenceResult) {
	if s.postgres == nil || !scenarioDeclaresEvidenceType(alert, "postgres_activity") {
		return nil, nil
	}
	query, skip := derivePostgresEvidenceQuery(alert, nil)
	if len(windows) > 0 && windows[0].Valid() {
		query.From, query.To = windows[0].From, windows[0].To
	}
	obs := s.checkTool(ctx, userID, chatToolPostgresActivity)
	if !obs.Allowed {
		return &obs, nil
	}
	if skip != "" {
		result := finalizePostgresEvidence(ctx, s.postgresStore, query, &PostgresEvidenceResult{
			Status: EvidenceStatusSkipped, Reason: skip,
		}, s.postgresPayloadMaxBytes)
		obs.Status = result.Status
		obs.Reason = result.Reason
		obs.EvidenceID = result.EvidenceID
		return &obs, result
	}
	metricObs, evidence := s.executePostgresObservation(ctx, userID, query, metricEvidence)
	if metricObs == nil {
		obs.Status = EvidenceStatusSkipped
		obs.Reason = "postgres evidence collector is not configured"
		return &obs, nil
	}
	metricObs.Mode = obs.Mode
	return metricObs, evidence
}

func (s *ChatService) executePostgresObservation(ctx context.Context, userID string, query PostgresEvidenceQuery, metricEvidence *MetricEvidenceResult) (*ChatObservation, *PostgresEvidenceResult) {
	if s.postgres == nil {
		return nil, nil
	}
	result, err := s.postgres.Collect(ctx, userID, query)
	if err != nil {
		logger.From(ctx).Warn("postgres evidence collection failed", logger.Error(err))
		result = &PostgresEvidenceResult{Status: EvidenceStatusError, Reason: "postgres evidence collector failed"}
	}
	result = finalizePostgresEvidenceWithMetric(ctx, s.postgresStore, query, result, s.postgresPayloadMaxBytes, metricEvidence)
	s.recordObservedNetworkDependencies(ctx, query, result)
	return buildPostgresEvidenceObservation(result), result
}

// buildPostgresEvidenceObservation 把定稿 PostgreSQL 证据转换成统一观测；
// 实时采集与会话级证据复用共用同一摘要/明细口径。
func buildPostgresEvidenceObservation(result *PostgresEvidenceResult) *ChatObservation {
	data := map[string]any{
		"status": result.Status, "reason": result.Reason,
		"evidence_id": result.EvidenceID, "schema_version": result.SchemaVersion,
		"provider": result.Provider, "trace_id": result.TraceID,
		"project_id": result.ProjectID, "resource_id": result.ResourceID,
		"instance_id": result.InstanceID, "collected_at": result.CollectedAt,
		"window_start": result.WindowStart, "window_end": result.WindowEnd,
		"original_count": result.OriginalCount, "retained_count": result.RetainedCount,
		"truncated":              result.Truncated,
		"session_total_count":    result.SessionTotalCount,
		"wait_event_total_count": result.WaitEventTotalCount,
		"top_sql_total_count":    result.TopSQLTotalCount,
		"missing_evidence":       result.MissingEvidence, "collection_errors": result.CollectionErrors,
		"limitations":                  result.Limitations,
		"sample_time_timezone":         result.SampleTimeTimezone,
		"lock_evidence":                result.LockEvidence,
		"db_log_evidence":              result.DBLogEvidence,
		"workload_resolution_evidence": result.WorkloadResolutionEvidence,
		"application_log_evidence":     result.ApplicationLogEvidence,
		"trace_evidence":               result.TraceEvidence,
		"k8s_workload_events_evidence": result.K8sWorkloadEventsEvidence,
		"top_sql_evidence":             result.TopSQLEvidence,
		"wait_event_evidence":          result.WaitEventEvidence,
		"session_lifecycles":           result.SessionLifecycles,
		"session_rounds":               result.SessionRounds,
		"source_session_sample_count":  result.SourceSessionSampleCount,
		"has_lock_wait_signal":         result.HasLockWaitSignal,
		"pull_limit":                   result.PullLimit,
		"covered_window_start":         result.CoveredWindowStart,
		"covered_window_end":           result.CoveredWindowEnd,
	}
	// v1 快照没有生命周期字段；复用/回放旧证据时仍要把原始采样行提供给模型。
	if len(result.Sessions) > 0 {
		data["sessions"] = result.Sessions
	}
	return &ChatObservation{
		ToolCode: chatToolPostgresActivity, Allowed: true,
		Status: result.Status, Reason: result.Reason, EvidenceID: result.EvidenceID,
		Summary: fmt.Sprintf("PostgreSQL 历史会话 %s（%d 会话生命周期 / %d 等待事件 / %d Top SQL）",
			result.Status, result.SessionCount(), len(result.WaitEventEntries()), len(result.TopSQLEntries())),
		Data: data,
	}
}

func (s *ChatService) refreshPostgresObservation(ctx context.Context, userID string, session *domain.Session, data *chatContextData, raw map[string]any) bool {
	obs := s.checkTool(ctx, userID, chatToolPostgresActivity)
	if !obs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	query, skip := derivePostgresEvidenceQuery(data.Alert, data.Resource)
	if skip == "" {
		if window := s.analysisWindowFor(session, data); window.Valid() {
			query.From, query.To = window.From, window.To
		}
		params := chatPostgresActivityParams{}
		if _, err := decodeToolParams(raw, &params); err != nil {
			skip = "invalid postgres.activity.query params"
		} else {
			if (params.From == nil) != (params.To == nil) {
				skip = "from and to must be provided together"
			} else if params.From != nil {
				query.From, query.To = *params.From, *params.To
			}
			if params.Limit < 0 {
				skip = "invalid limit"
			} else if params.Limit > 0 {
				query.Limit = params.Limit
			}
		}
	}
	if skip != "" {
		obs.Status = EvidenceStatusSkipped
		obs.Reason = skip
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	metricObs, evidence := s.executePostgresObservation(ctx, userID, query, alertMetricEvidence(data))
	if metricObs == nil {
		obs.Status = EvidenceStatusSkipped
		obs.Reason = "postgres evidence collector is not configured"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	metricObs.Mode = obs.Mode
	s.appendToolResult(ctx, userID, session.SessionID, "", data, *metricObs)
	if evidence == nil || metricObs.Status != EvidenceStatusOK {
		data.Postgres = evidence
		if evidence != nil {
			for _, env := range envelopesFromPostgresEvidence(evidence) {
				appendEvidenceEnvelope(data, env)
			}
		}
		return false
	}
	data.Postgres = evidence
	if evidence != nil {
		for _, env := range envelopesFromPostgresEvidence(evidence) {
			appendEvidenceEnvelope(data, env)
		}
	}
	appendPostgresEvidenceReference(data, evidence)
	return true
}

func appendPostgresEvidenceReference(data *chatContextData, evidence *PostgresEvidenceResult) {
	if data == nil || evidence == nil {
		return
	}
	for _, anchor := range postgresEvidenceAnchors(evidence) {
		if anchor.Status != EvidenceStatusOK {
			continue
		}
		label := "PostgreSQL 历史会话证据 " + anchor.ID
		if evidence.LockEvidence != nil && anchor.ID == evidence.LockEvidence.EvidenceID {
			label = "PostgreSQL 锁阻塞证据 " + anchor.ID
		}
		if evidence.TopSQLEvidence != nil && anchor.ID == evidence.TopSQLEvidence.EvidenceID {
			label = "PostgreSQL Top SQL 证据 " + anchor.ID
		}
		if evidence.WaitEventEvidence != nil && anchor.ID == evidence.WaitEventEvidence.EvidenceID {
			label = "PostgreSQL 等待事件证据 " + anchor.ID
		}
		if evidence.DBLogEvidence != nil && anchor.ID == evidence.DBLogEvidence.EvidenceID {
			label = "PostgreSQL 慢日志/错误日志证据 " + anchor.ID
		}
		if evidence.ApplicationLogEvidence != nil && anchor.ID == evidence.ApplicationLogEvidence.EvidenceID {
			label = "应用日志证据 " + anchor.ID
		}
		if evidence.TraceEvidence != nil && anchor.ID == evidence.TraceEvidence.EvidenceID {
			label = "调用链证据 " + anchor.ID
		}
		if evidence.K8sWorkloadEventsEvidence != nil && anchor.ID == evidence.K8sWorkloadEventsEvidence.EvidenceID {
			label = "K8s 工作负载事件证据 " + anchor.ID
		}
		appendObservabilityEvidenceReference(data, anchor.ID, label)
	}
}

func (s *ChatService) recordObservedNetworkDependencies(ctx context.Context, query PostgresEvidenceQuery, result *PostgresEvidenceResult) {
	if s == nil {
		return
	}
	recordObservedNetworkDependencies(ctx, s.networkDeps, query, result)
}

// recordObservedNetworkDependencies 证据落库后上报 IP 精确匹配观测（adr 决策 4/6）。
// best-effort：任何失败只记日志，绝不影响证据链路；只在 status=ok 且 evidence_id 存在时上报。
// chat 与 analyze 两条证据路径共用。
func recordObservedNetworkDependencies(ctx context.Context, recorder NetworkDependencyRecorder, query PostgresEvidenceQuery, result *PostgresEvidenceResult) {
	if recorder == nil || result == nil {
		return
	}
	if result.Status != EvidenceStatusOK || result.EvidenceID == "" || len(result.SessionResourceMatches) == 0 {
		return
	}
	for _, match := range result.SessionResourceMatches {
		if match.ResourceID == "" {
			continue
		}
		observedAt := match.MatchedAt
		if observedAt <= 0 {
			observedAt = result.CollectedAt
		}
		if err := recorder.RecordObservedNetworkDependency(ctx, ObservedNetworkDependencyInput{
			SourceResourceID:      match.ResourceID,
			TargetCloudResourceID: query.InstanceID,
			AccountID:             query.AccountID,
			Region:                query.Region,
			EvidenceID:            result.EvidenceID,
			ObservedAt:            observedAt,
			SessionCount:          match.SessionCount,
		}); err != nil {
			logger.From(ctx).Warn("record observed network dependency failed", logger.String("resource_id", match.ResourceID), logger.Error(err))
		}
	}
}
