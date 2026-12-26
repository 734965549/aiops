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
		strings.TrimSpace(before.TimeRange) != strings.TrimSpace(after.TimeRange) ||
		before.From != after.From || before.To != after.To
}

// chatQuestionRequiresRefresh 判定追问中是否出现新的时间表达、资源候选词或切换资源意图；
// 这些追问不能复用上一轮证据，必须重新取证（问题时间由统一窗口解析，资源由 subject resolver 识别）。
func chatQuestionRequiresRefresh(question string) bool {
	question = strings.TrimSpace(question)
	if question == "" {
		return false
	}
	if _, ok := parseQuestionAnalysisWindow(question, time.Date(2020, 1, 15, 12, 0, 0, 0, time.UTC), time.UTC); ok {
		return true
	}
	if len(extractSubjectCandidateTerms(question)) > 0 {
		return true
	}
	for _, keyword := range []string{
		"换成", "换一个", "换个", "换另一个", "另一台", "另一个实例", "另一个资源",
		"别的实例", "别的资源", "其他实例", "其他资源", "其它实例", "其它资源",
	} {
		if strings.Contains(question, keyword) {
			return true
		}
	}
	return false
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
func (s *ChatService) gatherContextForIntent(ctx context.Context, userID string, session *domain.Session, userMessageID, question, conversationMode string, intent engine.Intent) chatContextData {
	if intent == engine.IntentReuse {
		data := chatContextData{ConversationMode: conversationMode, Intent: intent, Timezone: s.timezone}
		if s.loadReusedSessionEvidence(ctx, userID, session, &data) {
			if data.Evidence != nil && data.Evidence.WindowStart > 0 && data.Evidence.WindowEnd > data.Evidence.WindowStart {
				tz := strings.TrimSpace(data.Evidence.Timezone)
				if tz == "" {
					tz = s.timezone
				}
				data.AnalysisWindow = AnalysisWindow{
					From: data.Evidence.WindowStart, To: data.Evidence.WindowEnd,
					Source: analysisWindowSourceReused, Timezone: EvidenceLocation(tz).String(),
				}
			} else {
				data.AnalysisWindow = resolveAnalysisWindowFor(session.Context, question, data.Alert, s.now(), s.timezone)
			}
			return data
		}
		fallback := "no_reusable_evidence"
		if s.sessionEvidence == nil {
			fallback = "evidence_reader_not_configured"
		}
		refresh := s.gatherContextWithQuestion(ctx, userID, session, userMessageID, question, conversationMode)
		refresh.Intent = engine.IntentRefresh
		refresh.EvidenceReuseFallback = fallback
		refresh.EvidenceReuseSkipped = data.EvidenceReuseSkipped
		return refresh
	}
	data := s.gatherContextWithQuestion(ctx, userID, session, userMessageID, question, conversationMode)
	data.Intent = intent
	return data
}

// sessionEvidenceReuseReadLimit 需要覆盖一次长事务采集产生的 activity、锁、Top SQL、等待事件、
// 数据库/应用日志及伴随指标快照；独立维度证据落地后仍按最新关联优先读取。
const sessionEvidenceReuseReadLimit = 64

func (s *ChatService) loadReusedSessionEvidence(ctx context.Context, userID string, session *domain.Session, data *chatContextData) bool {
	if s.sessionEvidence == nil || session == nil || data == nil {
		return false
	}
	result, err := s.sessionEvidence.ListBySession(ctx, userID, session.SessionID, sessionEvidenceReuseReadLimit)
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
	reusableEnvelopes := make([]EvidenceEnvelope, 0, len(result.Envelopes))
	for _, env := range result.Envelopes {
		decision := engine.EvaluateEvidenceReuse(engine.ReusableEvidence{
			EvidenceID: env.EvidenceID, Type: env.Type, Status: env.Status,
			CollectedAt: timeUnix(env.CollectedAt),
		}, s.now())
		if !decision.Reusable {
			data.EvidenceReuseSkipped++
			continue
		}
		reusableEnvelopes = append(reusableEnvelopes, env)
	}
	attachReusedPostgresEvidence(reusableEnvelopes)
	preferredActivityID := newestReusablePostgresActivityID(reusableEnvelopes)
	for _, env := range reusableEnvelopes {
		appendEvidenceEnvelope(data, env)
		if metric, ok := env.Payload.(*MetricEvidenceResult); ok && metric != nil {
			// 账本只持久化指标主证据行；序列级信封共享同一 typed payload，
			// 展开后只能应用一次，否则 observation/reference 会重复进 Prompt。
			if appliedMetrics[metric.EvidenceID] {
				continue
			}
			appliedMetrics[metric.EvidenceID] = true
		}
		applyReusedEvidencePayload(data, env, preferredActivityID)
		if env.Status == EvidenceStatusOK && env.Payload != nil {
			usable = true
		}
	}
	return usable
}

// attachReusedPostgresEvidence 把独立落库的 PostgreSQL 维度证据重新挂回源 activity。
// activity payload 不嵌入这些对象（json "-"），会话复用读路必须先按 source_evidence_id/trace
// 重组运行时视图，否则重新生成的 observation 会丢失 Top SQL、等待事件与锁/日志细节。
func attachReusedPostgresEvidence(envelopes []EvidenceEnvelope) {
	activities := map[string]*PostgresEvidenceResult{}
	activitiesByTrace := map[string][]*PostgresEvidenceResult{}
	for _, env := range envelopes {
		activity, ok := env.Payload.(*PostgresEvidenceResult)
		if !ok || activity == nil {
			continue
		}
		id := firstNonEmptyString(activity.EvidenceID, env.EvidenceID)
		if id != "" {
			activities[id] = activity
		}
		if activity.TraceID != "" {
			activitiesByTrace[activity.TraceID] = append(activitiesByTrace[activity.TraceID], activity)
		}
	}
	if len(activities) == 0 {
		return
	}
	for _, env := range envelopes {
		switch ev := env.Payload.(type) {
		case *PostgresTopSQLEvidenceResult:
			if ev == nil {
				continue
			}
			if parent := activities[ev.SourceEvidenceID]; parent != nil && (parent.TopSQLEvidence == nil || ev.CollectedAt >= parent.TopSQLEvidence.CollectedAt) {
				parent.TopSQLEvidence = ev
			}
		case *PostgresWaitEventEvidenceResult:
			if ev == nil {
				continue
			}
			if parent := activities[ev.SourceEvidenceID]; parent != nil && (parent.WaitEventEvidence == nil || ev.CollectedAt >= parent.WaitEventEvidence.CollectedAt) {
				parent.WaitEventEvidence = ev
			}
		case *PostgresLockEvidenceResult:
			if ev == nil {
				continue
			}
			if parent := activities[ev.SourceEvidenceID]; parent != nil && (parent.LockEvidence == nil || ev.CollectedAt >= parent.LockEvidence.CollectedAt) {
				parent.LockEvidence = ev
			}
		case *WorkloadResolutionEvidenceResult:
			if ev == nil {
				continue
			}
			if parent := activities[ev.SourceEvidenceID]; parent != nil && (parent.WorkloadResolutionEvidence == nil || ev.CollectedAt >= parent.WorkloadResolutionEvidence.CollectedAt) {
				parent.WorkloadResolutionEvidence = ev
			}
		case *PostgresDBLogEvidenceResult:
			if ev == nil {
				continue
			}
			if parent := singlePostgresActivityForTrace(activitiesByTrace, ev.TraceID); parent != nil && (parent.DBLogEvidence == nil || ev.CollectedAt >= parent.DBLogEvidence.CollectedAt) {
				parent.DBLogEvidence = ev
			}
		case *ApplicationLogEvidenceResult:
			if ev == nil {
				continue
			}
			if parent := singlePostgresActivityForTrace(activitiesByTrace, ev.TraceID); parent != nil && (parent.ApplicationLogEvidence == nil || ev.CollectedAt >= parent.ApplicationLogEvidence.CollectedAt) {
				parent.ApplicationLogEvidence = ev
			}
		case *K8sWorkloadEventsResult:
			if ev == nil {
				continue
			}
			// k8s_workload_events 与 trace 同一挂回口径：finalizer 写入 source_evidence_id，精确挂回源 activity。
			if parent := activities[ev.SourceEvidenceID]; parent != nil && (parent.K8sWorkloadEventsEvidence == nil || ev.CollectedAt >= parent.K8sWorkloadEventsEvidence.CollectedAt) {
				parent.K8sWorkloadEventsEvidence = ev
			}
		case *TraceEvidenceResult:
			if ev == nil {
				continue
			}
			// trace 与 workload_resolution 同一挂回口径：finalizer 写入 source_evidence_id，
			// 优先精确挂回源 activity；老旧快照缺 source 时退化为同 trace 唯一 activity。
			if parent := activities[ev.SourceEvidenceID]; parent != nil && (parent.TraceEvidence == nil || ev.CollectedAt >= parent.TraceEvidence.CollectedAt) {
				parent.TraceEvidence = ev
				continue
			}
			if parent := singlePostgresActivityForTrace(activitiesByTrace, ev.TraceID); parent != nil && (parent.TraceEvidence == nil || ev.CollectedAt >= parent.TraceEvidence.CollectedAt) {
				parent.TraceEvidence = ev
			}
		}
	}
}

func singlePostgresActivityForTrace(activitiesByTrace map[string][]*PostgresEvidenceResult, traceID string) *PostgresEvidenceResult {
	if traceID == "" {
		return nil
	}
	unique := map[*PostgresEvidenceResult]bool{}
	for _, activity := range activitiesByTrace[traceID] {
		unique[activity] = true
	}
	if len(unique) != 1 {
		return nil
	}
	for activity := range unique {
		return activity
	}
	return nil
}

// newestReusablePostgresActivityID 以证据采集时间选择当前诊断观测，而不是依赖关联插入顺序。
// 同一会话可能经历多次补采；旧 activity 信封仍可引用，但只有最新现场进入 prompt。
func newestReusablePostgresActivityID(envelopes []EvidenceEnvelope) string {
	bestID := ""
	bestCollectedAt := int64(-1)
	for _, env := range envelopes {
		activity, ok := env.Payload.(*PostgresEvidenceResult)
		if !ok || activity == nil {
			continue
		}
		id := firstNonEmptyString(activity.EvidenceID, env.EvidenceID)
		collectedAt := activity.CollectedAt
		if collectedAt == 0 {
			collectedAt = env.CollectedAt
		}
		if bestID == "" || collectedAt > bestCollectedAt {
			bestID, bestCollectedAt = id, collectedAt
		}
	}
	return bestID
}

func applyReusedEvidencePayload(data *chatContextData, env EvidenceEnvelope, preferredPostgresActivityID string) {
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
		// 只把采集时间最新的 activity 作为当前诊断观测，避免旧补采反覆盖新现场；
		// 旧证据信封仍保留在 EvidenceItems 中供引用校验与审计追溯。
		if id := firstNonEmptyString(ev.EvidenceID, env.EvidenceID); preferredPostgresActivityID != "" && id != preferredPostgresActivityID {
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
