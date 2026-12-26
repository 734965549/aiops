package application

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/toolgateway"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
)

// chatContextData 是对话上下文与只读观测的聚合结果。
type chatContextData struct {
	ConversationMode string
	Intent           engine.Intent
	// EvidenceReuseSkipped / EvidenceReuseFallback 记录会话级证据复用元数据。
	EvidenceReuseSkipped  int
	EvidenceReuseFallback string
	Alert                 *AlertContext
	// AlertSnapshot 是告警快照证据化结果（批次 W1f）；nil 表示未证据化，
	// 事实链按无 evidence_id 降级（pre-W1f 语义）。
	AlertSnapshot *AlertSnapshotEvidenceResult
	Resource      *AssetContext
	Evidence      *MetricEvidenceResult
	// ResourceEvidence 是 postgres 长事务伴随 CPU/内存/连接/IO 的聚合视图；
	// 仅包含 status=ok 的序列，逐项失败/降级状态见 Observations。
	ResourceEvidence *MetricEvidenceResult
	Postgres         *PostgresEvidenceResult
	// EvidenceItems 是统一证据信封集合（adr 决策 2）：校验/回放/证据抽屉只认信封；
	// 场景专用字段在消费方迁移完成后移除。
	EvidenceItems []EvidenceEnvelope
	Observations  []ChatObservation
	ToolCalls     []domain.ToolCall
	References    []domain.Reference
	// AlertDenied 表示告警上下文因数据范围被拒绝；此时不展示告警引用与跳转入口。
	AlertDenied bool
	// Memories 是命中并注入 Prompt 的历史案例；MemoryStatus 记录检索引擎状态。
	Memories     []domain.MemoryCase
	MemoryStatus string
	// KnowledgeItems 是命中并注入的知识条目；Appendix 进 system prompt，Status 记审计。
	KnowledgeItems    []domain.KnowledgeItem
	KnowledgeAppendix string
	KnowledgeStatus   string
	// KnowledgeDocAppendix 是知识库人工文档摘要注入段（批次 N4d）；
	// KnowledgeDocsUsed 为注入条数（审计 knowledge_docs_used）。
	KnowledgeDocAppendix string
	KnowledgeDocsUsed    int
	// LoopRounds 是回合内追加只读取数的轮数（阶段 3 审计字段）。
	LoopRounds int
	// PromptTokenEstimate / PromptTokenBudget 是最近一轮 prompt 的估算 token 与输入预算。
	PromptTokenEstimate int
	PromptTokenBudget   int
	// PromptOutputTokens 是最近一轮下发的 max_tokens 输出上限。
	PromptOutputTokens int
	// PromptTrims 是最近一轮发生的裁剪动作（dropped_history / stripped_metric_points 等）。
	PromptTrims []string
	// Timezone 是本轮统一证据时区（来自 app.timezone）；无指标证据时事实时间也按它展示。
	Timezone string
	// AnalysisWindow 是本轮统一分析窗口（问题/页面/时间范围/告警/默认值优先级解析）。
	AnalysisWindow AnalysisWindow
	// SubjectResolution 是步骤 8 从问题中识别资源的确定性结果（唯一/多资源/模糊/未命中/冲突）。
	SubjectResolution *SubjectResolution
	// LogsNotSelected 是步骤 9 告警分析弹窗用户取消“包含日志”的标记：日志/链路不按缺失处理。
	LogsNotSelected bool
}

// gatherContext 按会话页面上下文执行只读工具权限校验与取数（流程图 §16 的 J1/J4）。
// 任何工具失败都只记录观测状态，不阻断对话。
//
// 顺序：先校验 alarm.analyze 的 RBAC 与工具权限（不读对象），再由告警读取端口按
// 对象数据范围守卫；对象级数据范围只在读取端口收口，避免两处口径分叉，也避免
// 无权用户通过拒绝原因探测告警是否存在。
func (s *ChatService) gatherContext(ctx context.Context, userID string, session *domain.Session, userMessageID string, conversationMode string) chatContextData {
	return s.gatherContextWithQuestion(ctx, userID, session, userMessageID, "", conversationMode)
}

func (s *ChatService) gatherContextWithQuestion(ctx context.Context, userID string, session *domain.Session, userMessageID, question, conversationMode string) chatContextData {
	data := chatContextData{ConversationMode: conversationMode, Timezone: s.timezone}
	// 普通闲聊不预取账号，避免“你好”被包装成带账号证据的诊断报告。
	// 诊断模式下账号发现不依赖页面上下文：无告警/资源时也执行，让模型第 0 轮就能拿到可见 account_id 清单。
	if conversationMode != chatConversationModeCasual {
		s.gatherAccounts(ctx, userID, session, userMessageID, &data)
	}
	alertID := strings.TrimSpace(session.Context.AlertID)
	if alertID == "" || s.alerts == nil {
		// 无告警上下文时：问题里识别到资源优先于页面资源上下文；识别不到时再回退页面资源。
		// 命中资源后自动执行与告警同源的证据预采（指标/CMDB/调用拓扑/日志/变更）。
		data.AnalysisWindow = resolveAnalysisWindowFor(session.Context, question, nil, s.now(), s.timezone)
		if conversationMode == chatConversationModeCasual {
			s.gatherResourceContext(ctx, userID, session, userMessageID, &data)
			return data
		}
		if s.gatherQuestionSubject(ctx, userID, session, userMessageID, question, &data) {
			if data.Resource != nil {
				s.appendFreeQuestionEvidence(ctx, userID, session, userMessageID, &data)
			}
			return data
		}
		if s.gatherResourceContext(ctx, userID, session, userMessageID, &data) {
			s.appendFreeQuestionEvidence(ctx, userID, session, userMessageID, &data)
		}
		return data
	}
	alertObs := s.checkTool(ctx, userID, chatToolAlarmAnalyze)
	if !alertObs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, userMessageID, &data, alertObs)
		return data
	}
	alert, err := s.alerts.GetForAnalysis(ctx, userID, alertID)
	if err != nil {
		s.appendAlertLoadFailure(ctx, userID, session.SessionID, userMessageID, &data, alertID, err)
		return data
	}
	data.Alert = alert
	data.AnalysisWindow = resolveAnalysisWindowFor(session.Context, question, alert, s.now(), s.timezone)
	// 批次 W1f：告警快照证据化（best-effort）——落库成功即登记信封，
	// 校验/回放/关联自动生效；失败降级为无证据事实，不阻断诊断主链路。
	data.AlertSnapshot = evidenceAlertSnapshot(ctx, s.alertSnapshotStore, alert, s.evidencePayloadMaxBytes)
	for _, env := range envelopesFromAlertSnapshot(data.AlertSnapshot) {
		appendEvidenceEnvelope(&data, env)
	}
	alertObs.Status = "ok"
	alertObs.Summary = fmt.Sprintf("已读取告警 %s（%s）", alert.Name, alert.Severity)
	alertObs.Data = map[string]any{
		"alert_id": alert.ID, "name": alert.Name, "severity": alert.Severity,
		"status": alert.Status, "application_name": alert.ApplicationName,
		"resource_name": alert.ResourceName, "occurrence_count": alert.OccurrenceCount,
	}
	s.appendToolResult(ctx, userID, session.SessionID, userMessageID, &data, alertObs)
	data.References = append(data.References, domain.Reference{
		Type: "alert", ID: alert.ID, Label: alert.Name,
		URL: "/alerts?alert_id=" + url.QueryEscape(alert.ID),
	})

	// 确定性取证链独立预算（证据完备性 P1-5，design §7.2）：指标/资源/postgres 链/变更
	// 共享 chainCtx 总预算；超时由各采集器既有 ctx 取消语义如实降级为 limitation，
	// 观测与审计追加仍在父 ctx——链超时不丢审计、不侵蚀 Agent Loop 的 turnBudget。
	chainCtx, chainCancel := context.WithTimeout(ctx, s.evidenceChainBudgetValue())
	defer chainCancel()
	metricObs, evidence := s.collectMetricObservation(chainCtx, userID, alert, data.AnalysisWindow)
	if metricObs != nil {
		s.appendToolResult(ctx, userID, session.SessionID, userMessageID, &data, *metricObs)
	}
	data.Evidence = evidence
	if data.Evidence != nil {
		for _, env := range envelopesFromMetricEvidence(data.Evidence, EvidencePurposeAlertMetric) {
			appendEvidenceEnvelope(&data, env)
		}
		appendMetricEvidenceReferences(&data, data.Evidence)
	}
	if metricObs != nil && metricObs.Allowed {
		// 批次 3.7b：伴随资源采集由场景 EvidencePlan 驱动（替代 postgres 硬编码门）——
		// ECS 主机饱和（hostsat）与 RDS 长事务（pglongtx）统一接入。
		resourceObservations, resourceEvidence := collectResourceSaturation(chainCtx, s.evidence, s.evidenceSnapshots, userID, alert, scenarioCompanionSpecs(alert), evidenceSnapshotOptions{
			MaxPointsPerSeries: chatMetricPromptMaxPoints,
			MaxBytes:           s.evidencePayloadMaxBytes,
			Timezone:           s.timezone,
		}, data.AnalysisWindow)
		if s.processMetricsEnabled {
			// 批次 X6 W10b：进程级证据与伴随饱和度并列采集（语义边界见 analyze_service 同位注释）。
			processObservations, processEvidence := collectProcessMetrics(chainCtx, s.processDiscovery, s.evidence, s.evidenceSnapshots, userID, alert, evidenceSnapshotOptions{
				MaxPointsPerSeries: chatMetricPromptMaxPoints,
				MaxBytes:           s.evidencePayloadMaxBytes,
				Timezone:           s.timezone,
			}, data.AnalysisWindow)
			resourceObservations = append(resourceObservations, processObservations...)
			if processEvidence != nil && len(processEvidence.Metrics) > 0 {
				if resourceEvidence == nil {
					resourceEvidence = processEvidence
				} else {
					mergeResourceSaturationResult(resourceEvidence, processEvidence)
					if recapped, capErr := capMetricEvidenceBytes(resourceEvidence, s.evidencePayloadMaxBytes); capErr == nil {
						resourceEvidence = recapped
					}
				}
			}
		}
		for _, obs := range resourceObservations {
			s.appendToolResult(ctx, userID, session.SessionID, userMessageID, &data, obs)
		}
		data.ResourceEvidence = resourceEvidence
		if data.ResourceEvidence != nil {
			for _, env := range envelopesFromMetricEvidence(data.ResourceEvidence, EvidencePurposeResourceSaturation) {
				appendEvidenceEnvelope(&data, env)
			}
		}
		appendMetricEvidenceReferences(&data, data.ResourceEvidence)
	}
	postgresObs, activity := s.collectPostgresObservation(chainCtx, userID, alert, alertMetricEvidence(&data), data.AnalysisWindow)
	if postgresObs != nil {
		s.appendToolResult(ctx, userID, session.SessionID, userMessageID, &data, *postgresObs)
	}
	data.Postgres = activity
	if activity != nil {
		for _, env := range envelopesFromPostgresEvidence(activity) {
			appendEvidenceEnvelope(&data, env)
		}
	}
	appendPostgresEvidenceReference(&data, activity)
	// P2-2：只读直连证据回流——读取告警触发链已落库的持锁/xid/语句统计现场；
	// 功能未启用时什么都不追加，覆盖度如实 optional_missing。
	appendPostgresHeldLocksContext(chainCtx, s.postgresDirectLoader, userID, alert, &data)
	if postgresHeldLocksEnvelopePresent(&data) {
		if obs := buildPostgresHeldLocksObservation(&data); obs != nil {
			s.appendToolResult(ctx, userID, session.SessionID, userMessageID, &data, *obs)
		}
	}
	// 批次 W10a：变更源证据（EvidencePlan 驱动，诊断时同步读取 CMDB 持久事实）。
	appendRecentChangesEvidence(chainCtx, s.recentChanges, userID, alert, &data, func(obs ChatObservation) {
		s.appendToolResult(ctx, userID, session.SessionID, userMessageID, &data, obs)
	}, data.AnalysisWindow)
	// 周期画像长窗查询（证据完备性 P1-6 L10）：同指标 14 天 hourly 证据，
	// breach_by_hour/breach_days 回答“是否周期性发生”；计划驱动且主指标成功才发起。
	s.appendMetricPeriodicityEvidence(chainCtx, userID, alert, &data, func(obs ChatObservation) {
		s.appendToolResult(ctx, userID, session.SessionID, userMessageID, &data, obs)
	})
	// 场景化自动预采（EvidencePlan 驱动）：应用日志/调用链/拓扑 + RDS 参数/应用指标。
	s.appendScenarioObservabilityEvidence(chainCtx, userID, session.SessionID, userMessageID, alert, &data)
	s.appendScenarioParameterEvidence(chainCtx, userID, session.SessionID, userMessageID, alert, &data)
	s.appendScenarioCMDBTopologyEvidence(chainCtx, userID, session.SessionID, userMessageID, alert, &data)
	s.appendScenarioELBBackendHealthEvidence(chainCtx, userID, session.SessionID, userMessageID, alert, &data)
	return data
}

// gatherAccounts 执行 accounts.list 工具并把可见账号写入观测；返回是否真正执行。
// 清单为空也是合法结果：模型据此提示用户到云账号接入页确认。
func (s *ChatService) gatherAccounts(ctx context.Context, userID string, session *domain.Session, userMessageID string, data *chatContextData) bool {
	if s.accounts == nil {
		return false
	}
	obs := s.checkTool(ctx, userID, chatToolAccountsList)
	if !obs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, userMessageID, data, obs)
		return false
	}
	return s.loadAccountObservation(ctx, userID, session, userMessageID, data, obs)
}

// loadAccountObservation 在工具权限已通过后执行账号发现并写入观测。
func (s *ChatService) loadAccountObservation(ctx context.Context, userID string, session *domain.Session, userMessageID string, data *chatContextData, obs ChatObservation) bool {
	result, err := s.accounts.List(ctx, userID)
	if err != nil {
		logger.From(ctx).Warn("ai chat account discovery failed", logger.Error(err))
		obs.Status = EvidenceStatusError
		obs.Reason = "account list failed"
		s.appendToolResult(ctx, userID, session.SessionID, userMessageID, data, obs)
		return false
	}
	if result == nil {
		obs.Status = EvidenceStatusError
		obs.Reason = "empty account list result"
		s.appendToolResult(ctx, userID, session.SessionID, userMessageID, data, obs)
		return false
	}
	obs.Status = result.Status
	if obs.Status == "" {
		obs.Status = EvidenceStatusOK
	}
	obs.Reason = result.Reason
	if obs.Status != EvidenceStatusOK {
		obs.Summary = "账号发现 " + obs.Status
		s.appendToolResult(ctx, userID, session.SessionID, userMessageID, data, obs)
		return false
	}
	obs.Summary = fmt.Sprintf("可见集成账号 %d 个（共 %d 个）", len(result.Accounts), result.Total)
	obs.Data = map[string]any{"accounts": result.Accounts, "total": result.Total}
	s.appendToolResult(ctx, userID, session.SessionID, userMessageID, data, obs)
	return true
}

// gatherResourceContext 读取会话资源上下文并注入账号/区域/命名空间/维度推导结果。
// 仅在没有告警上下文时执行；读取失败按 denied/error 观测降级，不阻断对话。
func (s *ChatService) gatherResourceContext(ctx context.Context, userID string, session *domain.Session, userMessageID string, data *chatContextData) bool {
	resourceID := strings.TrimSpace(session.Context.ResourceID)
	if resourceID == "" || s.assets == nil {
		return false
	}
	obs := s.checkTool(ctx, userID, chatToolResourceAnalyze)
	if !obs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, userMessageID, data, obs)
		return false
	}
	return s.loadResourceObservation(ctx, userID, session, userMessageID, data, resourceID, obs)
}

// loadResourceObservation 在工具权限已通过后读取资源并写入观测。
func (s *ChatService) loadResourceObservation(ctx context.Context, userID string, session *domain.Session, userMessageID string, data *chatContextData, resourceID string, obs ChatObservation) bool {
	resource, err := s.assets.GetForAnalysis(ctx, userID, resourceID)
	if err != nil {
		obs.Status, obs.Reason = resourceLoadFailure(err)
		logger.From(ctx).Warn("ai chat resource context load failed",
			logger.String("resource_id", resourceID),
			logger.String("status", obs.Status),
			logger.String("reason", obs.Reason),
			logger.Error(err))
		s.appendToolResult(ctx, userID, session.SessionID, userMessageID, data, obs)
		return false
	}
	if resource == nil {
		obs.Status = "error"
		obs.Reason = "empty resource context"
		s.appendToolResult(ctx, userID, session.SessionID, userMessageID, data, obs)
		return false
	}
	data.Resource = resource
	selector := deriveResourceCloudSelector(resource)
	obs.Status = EvidenceStatusOK
	obs.Summary = fmt.Sprintf("已读取资源 %s（%s）",
		firstNonEmptyValue(resource.Name, resource.CloudResourceID, resource.ResourceID),
		firstNonEmptyValue(resource.CloudResourceType, resource.ResourceType))
	obs.Data = map[string]any{
		"resource_id": resource.ResourceID, "name": resource.Name,
		"application_id":      resource.ApplicationID,
		"resource_type":       resource.ResourceType,
		"cloud_resource_type": resource.CloudResourceType,
		"cloud_resource_id":   resource.CloudResourceID,
		"account_id":          resource.AccountID, "region": resource.Region,
		"namespace": selector.Namespace,
	}
	if resource.Source != "" {
		obs.Data["source"] = resource.Source
	}
	obs.Data["verified"] = resource.Verified
	if resource.Source == "identity_registration" && !resource.Verified {
		// 身份登记产物未验证时显式标注：模型引用该名称必须附带来源说明，不得当作已确认事实。
		obs.Data["trust_note"] = "该资源来自服务身份登记，名称源自数据库客户端自报（application_name），尚未被 SigNoz/云资源等独立证据验证；回答中引用时必须标注“未验证的身份登记”，不得当作已确认的应用归属。"
	}
	if selector.DimensionName != "" && selector.DimensionValue != "" {
		obs.Data["dimensions"] = map[string]string{selector.DimensionName: selector.DimensionValue}
	}
	s.appendToolResult(ctx, userID, session.SessionID, userMessageID, data, obs)
	return true
}

// resourceLoadFailure 把 AssetReader 读取失败映射为稳定的观测状态与原因。
// 权限拒绝不返回任何资源信息；其余错误只暴露稳定原因码。
func resourceLoadFailure(err error) (string, string) {
	switch apperr.CodeOf(err) {
	case apperr.CodePermissionDenied:
		return "denied", "data_scope_denied"
	case apperr.CodeNotFound:
		return "error", "resource_not_found"
	case apperr.CodeFailedPrecondition:
		return "error", "resource_not_cloud_linked"
	default:
		return "error", "resource_load_failed"
	}
}

// appendAlertLoadFailure 把告警读取失败降级为一次工具观测：数据范围拒绝标记 denied，
// 其它错误标记 error；两种情况都不返回告警内容与引用。
func (s *ChatService) appendAlertLoadFailure(ctx context.Context, userID, sessionID, messageID string, data *chatContextData, alertID string, err error) {
	obs := ChatObservation{ToolCode: chatToolAlarmAnalyze, Status: "error", Reason: "alert_load_failed"}
	switch code := apperr.CodeOf(err); code {
	case apperr.CodePermissionDenied:
		obs.Status = "denied"
		obs.Reason = "data_scope_denied"
		data.AlertDenied = true
	case apperr.CodeNotFound:
		obs.Reason = "alert_not_found"
	}
	logger.From(ctx).Warn("ai chat alert context load failed",
		logger.String("alert_id", alertID),
		logger.String("status", obs.Status),
		logger.String("reason", obs.Reason),
		logger.Error(err))
	s.appendToolResult(ctx, userID, sessionID, messageID, data, obs)
}

// collectMetricObservation 按告警推导参数采集指标证据（首轮常规取数）。
// 传入统一分析窗口时，用窗口覆盖告警推导时段并按窗口长度调整指标粒度。
func (s *ChatService) collectMetricObservation(ctx context.Context, userID string, alert *AlertContext, windows ...AnalysisWindow) (*ChatObservation, *MetricEvidenceResult) {
	if s.evidence == nil || alert == nil {
		return nil, nil
	}
	query, skip := deriveMetricEvidenceQuery(alert)
	if skip != "" {
		return nil, nil
	}
	if len(windows) > 0 && windows[0].Valid() {
		window := windows[0]
		query.From, query.To = window.From, window.To
		query.Period = fitMetricPeriodForWindow(query.Period, query.From, query.To)
	}
	obs := s.checkTool(ctx, userID, chatToolMetricsQuery)
	if !obs.Allowed {
		return &obs, nil
	}
	metricObs, evidence := s.executeMetricObservation(ctx, userID, query)
	if metricObs == nil {
		obs.Status = "skipped"
		obs.Reason = "metric evidence collector is not configured"
		return &obs, nil
	}
	metricObs.Mode = obs.Mode
	return metricObs, evidence
}

// executeMetricObservation 在工具权限已通过后调用证据端口并组装观测。
func (s *ChatService) executeMetricObservation(ctx context.Context, userID string, query MetricEvidenceQuery) (*ChatObservation, *MetricEvidenceResult) {
	if s.evidence == nil {
		return nil, nil
	}
	result, err := s.evidence.Collect(ctx, userID, query)
	if err != nil {
		logger.From(ctx).Warn("ai chat metric evidence failed", logger.Error(err))
		result = &MetricEvidenceResult{Status: EvidenceStatusError, Reason: "evidence_collect_failed"}
	}
	if result != nil && result.Purpose == "" {
		result.Purpose = EvidencePurposeAlertMetric
	}
	result = finalizeMetricEvidence(ctx, s.evidenceSnapshots, query, result, evidenceSnapshotOptions{
		MaxPointsPerSeries: chatMetricPromptMaxPoints,
		MaxBytes:           s.evidencePayloadMaxBytes,
		Timezone:           s.timezone,
	})
	return buildMetricEvidenceObservation(query, result), result
}

// buildMetricEvidenceObservation 把定稿指标证据转换成统一观测；首轮采集、Agent Loop
// 与伴随资源证据共用同一摘要和证据锚点语义，避免前端/Prompt 出现多套口径。
func buildMetricEvidenceObservation(query MetricEvidenceQuery, result *MetricEvidenceResult) *ChatObservation {
	pointCount := result.OriginalCount
	status := result.Status
	if status == "" {
		status = EvidenceStatusOK
	}
	ids := evidenceIDs(result)
	display := chatMetricDisplay(query.Metric)
	summary := "指标证据 " + status + "（" + display + "）"
	if status == EvidenceStatusOK {
		if pointCount == 0 {
			summary = "指标证据 ok（" + display + "，无数据点）"
		} else {
			summary = fmt.Sprintf("指标证据 ok（%s，%d 点）", display, pointCount)
		}
	}
	obs := &ChatObservation{
		ToolCode: chatToolMetricsQuery, Allowed: true,
		Status: status, Reason: result.Reason,
		Summary: summary,
		Data: map[string]any{
			"status": status, "reason": result.Reason,
			"metric": query.Metric, "metric_label": chatMetricLabel(query.Metric),
			"metric_count": len(result.Metrics), "point_count": pointCount,
			"retained_point_count": result.RetainedCount, "truncated": result.Truncated,
			"evidence_ids": ids, "schema_version": result.SchemaVersion,
			"provider": result.Provider, "trace_id": result.TraceID,
			"project_id": result.ProjectID, "resource_id": result.ResourceID,
			"cloud_resource_id": result.CloudResourceID, "collected_at": result.CollectedAt,
			"window_start": result.WindowStart, "window_end": result.WindowEnd,
			"aggregator": result.Aggregator, "sampling": result.Sampling,
			"timezone": result.Timezone,
			"from":     query.From, "to": query.To, "period": result.Period,
			"time_label": formatAnalysisWindowLabel(query.From, query.To, result.Timezone),
			"dimensions": query.Dimensions,
		},
	}
	if len(result.Metrics) > 0 {
		// 持久化快照与 Prompt 共用同一份定稿序列，禁止再次独立降采样。
		obs.Data["metrics"] = result.Metrics
	}
	if len(ids) > 0 {
		obs.EvidenceID = ids[0]
		obs.Data["evidence_id"] = ids[0]
	}
	return obs
}

// appendMetricEvidenceReferences 追加指标证据引用（按 evidence_id 去重）。
func appendMetricEvidenceReferences(data *chatContextData, evidence *MetricEvidenceResult) {
	if data == nil {
		return
	}
	if evidence == nil || evidence.Status != EvidenceStatusOK {
		return
	}
	for _, id := range evidenceIDs(evidence) {
		appendObservabilityEvidenceReference(data, id, "指标证据 "+id)
	}
}

// appendRuleEvidenceReference 追加告警规则证据引用。
func appendRuleEvidenceReference(data *chatContextData, evidenceID string) {
	appendObservabilityEvidenceReference(data, evidenceID, "告警规则证据")
}

func appendObservabilityEvidenceReference(data *chatContextData, evidenceID, label string) {
	if data == nil {
		return
	}
	evidenceID = strings.TrimSpace(evidenceID)
	if evidenceID == "" {
		return
	}
	for _, ref := range data.References {
		if ref.Type == "observability_evidence" && ref.ID == evidenceID {
			return
		}
	}
	data.References = append(data.References, domain.Reference{
		Type: "observability_evidence", ID: evidenceID, Label: label, URL: "/observability",
	})
}

// checkTool 校验工具 RBAC 与工具权限。
//
// 语义：
//   - 指标取数：数据范围由 MetricEvidencePort 按账号二次校验；
//   - 规则体检：数据范围由 RuleHealthPort 在账号解析后二次校验；
//   - 告警快照：RBAC/工具权限在此校验，对象级数据范围由 AlertReader 读取端口统一收口
//     （读取发生在权限校验之后，避免无权用户探测告警是否存在）；
//   - 无对象上下文的调用（如 execution.tasks.propose）跳过数据范围，避免被误判为缺少对象上下文。
func (s *ChatService) checkTool(ctx context.Context, userID, toolCode string) ChatObservation {
	return s.checkToolWithPermission(ctx, userID, toolCode, chatPermission)
}

// checkToolWithPermission 与 checkTool 同语义，但 RBAC 要求替换为指定权限码。
// 批次 L5h：runbooks.list / execution.tasks.propose 除对话权限外还需要被代理资源的
// 业务权限（app:runbooks:read / app:executions:create）——工具继承当前用户身份，
// 不因"AI 发起"而获得用户本不具备的写入口。
func (s *ChatService) checkToolWithPermission(ctx context.Context, userID, toolCode, requiredPermission string) ChatObservation {
	obs := ChatObservation{ToolCode: toolCode}
	if s.tools == nil {
		obs.Status = "denied"
		obs.Reason = "tool gateway is not configured"
		return obs
	}
	resp, err := s.tools.Validate(ctx, toolgateway.ToolRequest{
		UserID: userID, ToolCode: toolCode, RequiredPermission: requiredPermission, SkipDataScope: true,
	})
	if err != nil {
		obs.Status = "denied"
		obs.Reason = "authorization failed"
		if ae := apperr.FromError(err); ae != nil && strings.TrimSpace(ae.Message) != "" {
			obs.Reason = ae.Message
		}
		return obs
	}
	if resp == nil || !resp.Allowed {
		obs.Status = "denied"
		obs.Reason = "tool permission denied"
		if resp != nil {
			obs.Mode = resp.Mode
			if strings.TrimSpace(resp.Reason) != "" {
				obs.Reason = resp.Reason
			}
		}
		return obs
	}
	obs.Allowed = true
	obs.Mode = resp.Mode
	obs.Status = "ok"
	return obs
}

func firstNonEmptyValue(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func (s *ChatService) appendToolResult(ctx context.Context, userID, sessionID, messageID string, data *chatContextData, obs ChatObservation) {
	if strings.TrimSpace(obs.Status) == "" {
		obs.Status = "ok"
	}
	data.Observations = append(data.Observations, obs)
	// adr 决策 2：凡产出证据的观测同步登记信封（无 payload 的元数据信封；
	// metrics/postgres 由生产点合并升级为完整信封），证据校验/回放/抽屉只认信封。
	if obs.EvidenceID != "" {
		envType := observationEvidenceType(obs.ToolCode)
		subject, _ := obs.Data["resource_id"].(string)
		purpose, _ := obs.Data["purpose"].(string)
		appendEvidenceEnvelope(data, EvidenceEnvelope{
			EvidenceID: obs.EvidenceID, Type: envType, Status: obs.Status, Subject: subject, Purpose: purpose,
		})
	}
	// 流式通道存在时同步推送工具事件；推送失败不阻断主链路。
	_ = emitChatEvent(ctx, toolEventFromObservation(obs))
	data.ToolCalls = append(data.ToolCalls, domain.ToolCall{
		ToolCode: obs.ToolCode, Allowed: obs.Allowed, Mode: obs.Mode,
		Reason: obs.Reason, Status: obs.Status, Summary: obs.Summary,
		// 循环轮次经 context 贯穿（engine.WithLoopRound）；非循环路径自然为 0。
		Round: engine.LoopRoundFrom(ctx),
	})
	s.recordAudit(ctx, userID, "ai", sessionID, AuditToolInvoke, map[string]any{
		"session_id":  sessionID,
		"message_id":  messageID,
		"tool_code":   obs.ToolCode,
		"allowed":     obs.Allowed,
		"mode":        obs.Mode,
		"status":      obs.Status,
		"reason":      obs.Reason,
		"evidence_id": obs.EvidenceID,
		"result":      toolAuditResult(obs),
		"query":       metricAuditQuery(obs),
	})
}

// metricAuditQuery 提取指标查询参数供审计排查（不含凭据）；非指标工具返回 nil。
func metricAuditQuery(obs ChatObservation) map[string]any {
	if obs.ToolCode != chatToolMetricsQuery || obs.Data == nil {
		return nil
	}
	return map[string]any{
		"metric": obs.Data["metric"], "dimensions": obs.Data["dimensions"],
		"from": obs.Data["from"], "to": obs.Data["to"], "period": obs.Data["period"],
		"point_count": obs.Data["point_count"],
	}
}
