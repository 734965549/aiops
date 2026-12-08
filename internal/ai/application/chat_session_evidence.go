package application

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/pkg/logger"
)

// diagnosisSubjectChanged 判定诊断主体是否变化（adr 决策 5）。
// page/provider 只是呈现与模型选择，不参与主体判定；application_id 影响
// recent_changes 等应用维度证据，因此纳入主体。
func diagnosisSubjectChanged(before, after domain.SessionContext) bool {
	return strings.TrimSpace(before.AlertID) != strings.TrimSpace(after.AlertID) ||
		strings.TrimSpace(before.ResourceID) != strings.TrimSpace(after.ResourceID) ||
		strings.TrimSpace(before.ApplicationID) != strings.TrimSpace(after.ApplicationID) ||
		strings.TrimSpace(before.TimeRange) != strings.TrimSpace(after.TimeRange)
}

func routeChatIntent(conversationMode string, firstTurn bool, question string, subjectChanged bool) engine.Intent {
	if conversationMode == chatConversationModeCasual {
		return engine.IntentCasual
	}
	intent := engine.RouteIntent(engine.RouteInput{
		FirstTurn: firstTurn, SubjectChanged: subjectChanged, Question: question,
	})
	// ops/ai-contract §10.7 明确 casual 只适用于无告警/资源上下文的短闲聊。
	// 引擎的通用短句模式不能把告警上下文中的追问/致谢改标为 casual；
	// 这类消息按 reuse 处理，同样不触发全量预取。
	if conversationMode != chatConversationModeCasual && intent == engine.IntentCasual {
		return engine.IntentReuse
	}
	return intent
}

// gatherContextForIntent 是 W10d 的生产编排入口：意图先于预取。
// reuse 默认读回会话证据；读不到可用证据时安全降级为 refresh 全量预取。
func (s *ChatService) gatherContextForIntent(ctx context.Context, userID string, session *domain.Session, userMessageID string, conversationMode string, intent engine.Intent) chatContextData {
	if intent == engine.IntentReuse {
		data := chatContextData{ConversationMode: conversationMode, Intent: intent}
		if s.loadReusedSessionEvidence(ctx, userID, session, &data) {
			return data
		}
		fallback := "no_reusable_evidence"
		if s.sessionEvidence == nil {
			fallback = "evidence_reader_not_configured"
		}
		refresh := s.gatherContext(ctx, userID, session, userMessageID, conversationMode)
		refresh.Intent = engine.IntentRefresh
		refresh.EvidenceReuseFallback = fallback
		refresh.EvidenceReuseSkipped = data.EvidenceReuseSkipped
		return refresh
	}
	data := s.gatherContext(ctx, userID, session, userMessageID, conversationMode)
	data.Intent = intent
	return data
}

func (s *ChatService) loadReusedSessionEvidence(ctx context.Context, userID string, session *domain.Session, data *chatContextData) bool {
	if s.sessionEvidence == nil || session == nil || data == nil {
		return false
	}
	result, err := s.sessionEvidence.ListBySession(ctx, userID, session.SessionID, 32)
	if err != nil {
		logger.From(ctx).Warn("session evidence reuse load failed", logger.String("session_id", session.SessionID), logger.Error(err))
		return false
	}
	if result == nil {
		return false
	}
	data.EvidenceReuseSkipped = result.Skipped
	usable := false
	appliedMetrics := map[string]bool{}
	for _, env := range result.Envelopes {
		decision := engine.EvaluateEvidenceReuse(engine.ReusableEvidence{
			EvidenceID: env.EvidenceID, Type: env.Type, Status: env.Status,
			CollectedAt: timeUnix(env.CollectedAt),
		}, s.now())
		if !decision.Reusable {
			data.EvidenceReuseSkipped++
			continue
		}
		appendEvidenceEnvelope(data, env)
		if metric, ok := env.Payload.(*MetricEvidenceResult); ok && metric != nil {
			// 账本只持久化指标主证据行；序列级信封共享同一 typed payload，
			// 展开后只能应用一次，否则 observation/reference 会重复进 Prompt。
			if appliedMetrics[metric.EvidenceID] {
				continue
			}
			appliedMetrics[metric.EvidenceID] = true
		}
		applyReusedEvidencePayload(data, env)
		if env.Status == EvidenceStatusOK && env.Payload != nil {
			usable = true
		}
	}
	return usable
}

func applyReusedEvidencePayload(data *chatContextData, env EvidenceEnvelope) {
	if data == nil {
		return
	}
	switch ev := env.Payload.(type) {
	case *AlertSnapshotEvidenceResult:
		if ev == nil {
			return
		}
		if data.AlertSnapshot == nil || ev.CollectedAt >= data.AlertSnapshot.CollectedAt {
			data.AlertSnapshot = ev
			data.Alert = alertContextFromSnapshot(ev.Alert)
		}
		appendObservabilityEvidenceReference(data, ev.EvidenceID, "告警快照证据 "+ev.EvidenceID)
	case *MetricEvidenceResult:
		if ev == nil {
			return
		}
		if data.Evidence == nil {
			data.Evidence = ev
		}
		obs := buildMetricEvidenceObservation(metricQueryFromEvidence(ev), ev)
		markObservationReused(obs)
		data.Observations = append(data.Observations, *obs)
		appendMetricEvidenceReferences(data, ev)
	case *PostgresEvidenceResult:
		if ev == nil {
			return
		}
		data.Postgres = ev
		obs := buildPostgresEvidenceObservation(ev)
		markObservationReused(obs)
		data.Observations = append(data.Observations, *obs)
		appendPostgresEvidenceReference(data, ev)
	}
}

func timeUnix(seconds int64) time.Time {
	if seconds <= 0 {
		return time.Time{}
	}
	return time.Unix(seconds, 0)
}

func markObservationReused(obs *ChatObservation) {
	if obs == nil {
		return
	}
	obs.Summary = "复用会话证据：" + obs.Summary
	if obs.Data == nil {
		obs.Data = map[string]any{}
	}
	obs.Data["reused"] = true
}

func metricQueryFromEvidence(ev *MetricEvidenceResult) MetricEvidenceQuery {
	query := MetricEvidenceQuery{
		From: ev.WindowStart, To: ev.WindowEnd, Period: ev.Period,
		Aggregator: ev.Aggregator, ProjectID: ev.ProjectID,
		ResourceID: ev.ResourceID, CloudResourceID: ev.CloudResourceID,
	}
	if len(ev.Metrics) > 0 {
		query.Namespace = ev.Metrics[0].Namespace
		query.Metric = ev.Metrics[0].Metric
		query.Dimensions = ev.Metrics[0].Labels
	}
	return query
}

func alertContextFromSnapshot(snapshot map[string]any) *AlertContext {
	if len(snapshot) == 0 {
		return nil
	}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return nil
	}
	var alert AlertContext
	if err := json.Unmarshal(raw, &alert); err != nil {
		return nil
	}
	return &alert
}
