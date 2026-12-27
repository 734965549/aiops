package application

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// 无告警上下文的自由提问同源取证（P1-5）：
// 用户独立提问「分析一下这个资源 / 最近趋势 / 为什么慢」时，不再只靠模型
// 逐次调用工具，而是复用告警侧的同一证据来源自动预采：
//   - 近期指标曲线（按资源类型推导主指标）
//   - CMDB 资源关系拓扑（T1+）
//   - 应用近期变更、服务调用拓扑
//   - 应用日志与调用链（候选服务来自 CMDB 解析）
// 所有采集仍受工具权限与数据范围约束；失败只记观测，不阻断对话。

func (s *ChatService) appendFreeQuestionEvidence(ctx context.Context, userID string, session *domain.Session, messageID string, data *chatContextData) {
	if s == nil || session == nil || data == nil || data.Resource == nil {
		return
	}
	chainCtx, cancel := context.WithTimeout(ctx, s.evidenceChainBudgetValue())
	defer cancel()
	s.appendFreeQuestionAlertHistory(chainCtx, userID, session, messageID, data)
	s.appendFreeQuestionMetrics(chainCtx, userID, session, messageID, data)
	s.appendFreeQuestionContextTools(chainCtx, userID, session, data)
	s.appendFreeQuestionObservability(chainCtx, userID, session, messageID, data)
}

// appendFreeQuestionMetrics 按资源类型与统一分析窗口自动采集关键指标曲线（最多 2 条）。
func (s *ChatService) appendFreeQuestionMetrics(ctx context.Context, userID string, session *domain.Session, messageID string, data *chatContextData) {
	if s.evidence == nil || data.Resource == nil {
		return
	}
	window := s.analysisWindowFor(session, data)
	sessionCtx := domain.SessionContext{}
	if session != nil {
		sessionCtx = session.Context
	}
	queries := deriveFreeQuestionMetricQueriesForContext(data.Resource, sessionCtx, window, s.now().Unix())
	if len(queries) == 0 {
		return
	}
	obs := s.checkTool(ctx, userID, chatToolMetricsQuery)
	if !obs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, messageID, data, obs)
		return
	}
	for _, query := range queries {
		metricObs, result := s.executeMetricObservation(ctx, userID, query)
		if metricObs == nil {
			continue
		}
		metricObs.ToolCode = chatToolMetricsQuery
		metricObs.Mode = obs.Mode
		metricObs.Summary = "自由提问自动取证：" + metricObs.Summary
		s.appendToolResult(ctx, userID, session.SessionID, messageID, data, *metricObs)
		for _, env := range envelopesFromMetricEvidence(result, EvidencePurposeAlertMetric) {
			appendEvidenceEnvelope(data, env)
		}
		appendMetricEvidenceReferences(data, result)
	}
}

// deriveFreeQuestionMetricQueries 推导自由提问的指标查询（兼容旧调用：最近 24h）。
func deriveFreeQuestionMetricQueries(resource *AssetContext, now int64) []MetricEvidenceQuery {
	from := now - 24*3600
	if from <= 0 {
		from = now - 3600
	}
	return deriveFreeQuestionMetricQueriesForContext(resource, domain.SessionContext{}, AnalysisWindow{From: from, To: now, Source: analysisWindowSourceDefault}, now)
}

// deriveFreeQuestionMetricQueriesForWindow 按统一分析窗口推导代表性指标查询；
// 粒度随窗口长度自动调整，遵守 1440 点 / 7 天以上 ≥3600s / 最长 30 天限制。
func deriveFreeQuestionMetricQueriesForWindow(resource *AssetContext, window AnalysisWindow, now int64) []MetricEvidenceQuery {
	return deriveFreeQuestionMetricQueriesForContext(resource, domain.SessionContext{}, window, now)
}

// deriveFreeQuestionMetricQueriesForContext 推导自由提问/趋势分析的指标查询（步骤 10）：
// 页面上下文 context.metric 作为主指标（沿用 context.namespace，缺省按资源类型推导），
// 再从资源类型的默认指标目录补充至多 1 个伴随指标（总条数上限 2，精确去重）；
// 未提供 metric 时保持原有默认主+伴随行为。
func deriveFreeQuestionMetricQueriesForContext(resource *AssetContext, ctx domain.SessionContext, window AnalysisWindow, now int64) []MetricEvidenceQuery {
	if resource == nil {
		return nil
	}
	base, skip := deriveResourceMetricQuery(resource)
	if skip != "" {
		return nil
	}
	namespace := strings.ToUpper(strings.TrimSpace(ctx.Namespace))
	if namespace == "" {
		namespace = strings.ToUpper(strings.TrimSpace(base.Namespace))
	}
	cloudType := strings.ToLower(strings.TrimSpace(resource.CloudResourceType))
	if namespace == "" {
		namespace = chatResourceNamespaceByType[cloudType]
	}
	primary := strings.TrimSpace(ctx.Metric)
	if primary != "" {
		namespace, primary = normalizeECSMetricIdentity(namespace, primary)
		namespace = strings.ToUpper(strings.TrimSpace(namespace))
		primary = normalizeRDSMetricAlias(namespace, primary)
	}
	defaults := freeQuestionMetricsFor(namespace, cloudType)
	selected := make([]string, 0, 2)
	if primary != "" {
		selected = append(selected, primary)
	}
	for _, metric := range defaults {
		if len(selected) >= 2 {
			break
		}
		duplicate := false
		for _, existing := range selected {
			if strings.EqualFold(existing, metric) {
				duplicate = true
				break
			}
		}
		if duplicate {
			continue
		}
		selected = append(selected, metric)
	}
	if len(selected) == 0 {
		return nil
	}
	from, to := window.From, window.To
	if !window.Valid() {
		from = now - 24*3600
		if from <= 0 {
			from = now - 3600
		}
		to = now
	}
	period := chooseMetricPeriodForWindow(from, to)
	queries := make([]MetricEvidenceQuery, 0, len(selected))
	for _, metric := range selected {
		q := base
		q.Namespace = strings.TrimSpace(namespace)
		q.Metric = metric
		q.From, q.To, q.Period = from, to, period
		if q.Aggregator == "" {
			q.Aggregator = "average"
		}
		queries = append(queries, q)
	}
	return queries
}

func freeQuestionMetricsFor(namespace, cloudType string) []string {
	switch {
	case namespace == "AGT.ECS" || (cloudType == "ecs" && namespace != "SYS.ECS"):
		return []string{"cpu_usage", "mem_usedPercent"}
	case namespace == "SYS.ECS" || cloudType == "ecs":
		return []string{"cpu_util", "mem_util"}
	case namespace == "SYS.RDS" || cloudType == "rds":
		return []string{"rds001_cpu_util", "rds002_mem_util"}
	case namespace == "SYS.DCS" || cloudType == "dcs":
		return []string{"memory_usage", "cpu_usage"}
	case namespace == "SYS.EVS" || cloudType == "evs":
		return []string{"disk_device_write_await", "disk_device_read_await"}
	case namespace == "SYS.ELB" || cloudType == "elb":
		return []string{"l4_con_usage"}
	case namespace == "SYS.OBS" || cloudType == "obs":
		return nil
	default:
		return nil
	}
}

// appendFreeQuestionContextTools 自动执行 CMDB 拓扑、近期变更与服务调用拓扑工具。
// 工具执行器内部做权限校验与降级，重复权限拒绝只产生一次观测。
func (s *ChatService) appendFreeQuestionContextTools(ctx context.Context, userID string, session *domain.Session, data *chatContextData) {
	resource := data.Resource
	if resource == nil {
		return
	}
	window := s.analysisWindowFor(session, data)
	appID := strings.TrimSpace(resource.ApplicationID)
	if strings.HasPrefix(appID, "cloud-") {
		appID = ""
	}
	if spec, ok := lookupChatTool(chatToolCMDBTopologyGet); ok {
		spec.Execute(s, ctx, userID, session, data, nil)
	}
	if appID != "" {
		if spec, ok := lookupChatTool(chatToolChangesList); ok {
			changeWindow := analysisChangesWindow(window)
			spec.Execute(s, ctx, userID, session, data, map[string]any{
				"application_id": appID, "from": changeWindow.From, "to": changeWindow.To, "limit": 10,
			})
		}
		if accountID := strings.TrimSpace(resource.AccountID); accountID != "" {
			if spec, ok := lookupChatTool(chatToolTopologyGet); ok {
				spec.Execute(s, ctx, userID, session, data, map[string]any{
					"account_id": accountID, "application_id": appID,
					"from": window.From, "to": window.To,
				})
			}
		}
	}
}

// appendFreeQuestionObservability 复用告警侧同源日志/调用链采集：
// 经 CMDB 服务候选解析获得服务目标后检索最近 1 小时日志与慢/错误链路。
func (s *ChatService) appendFreeQuestionObservability(ctx context.Context, userID string, session *domain.Session, messageID string, data *chatContextData) {
	resource := data.Resource
	if resource == nil {
		return
	}
	wantLog := s.diagnosticAppLogs != nil
	wantTrace := s.diagnosticTraces != nil
	if !wantLog && !wantTrace {
		return
	}
	candidates, sources, trust, limitations := s.resolveFreeServiceCandidates(ctx, userID, resource)
	workloadScopes := []ApplicationLogWorkloadScope(nil)
	window := s.analysisWindowFor(session, data)
	from, now := window.From, window.To
	base := PostgresEvidenceQuery{
		AccountID: strings.TrimSpace(resource.AccountID), Region: strings.TrimSpace(resource.Region),
		ResourceID: strings.TrimSpace(resource.ResourceID), InstanceID: strings.TrimSpace(resource.CloudResourceID),
		From: from, To: now,
	}
	if wantLog {
		obs := s.checkTool(ctx, userID, chatToolLogsQuery)
		if !obs.Allowed {
			s.appendToolResult(ctx, userID, session.SessionID, messageID, data, obs)
			wantLog = false
		}
	}
	if wantTrace {
		obs := s.checkTool(ctx, userID, chatToolTraceQuery)
		if !obs.Allowed {
			s.appendToolResult(ctx, userID, session.SessionID, messageID, data, obs)
			wantTrace = false
		}
	}
	if len(candidates) == 0 && len(workloadScopes) == 0 {
		if wantLog || wantTrace {
			reason := "no_service_candidates_or_workload_scopes"
			if wantLog {
				o := ChatObservation{ToolCode: chatToolLogsQuery, Allowed: true, Status: EvidenceStatusSkipped,
					Reason: reason, Summary: "自由提问日志取证跳过：未解析到服务候选", Data: map[string]any{"limitations": limitations}}
				s.appendToolResult(ctx, userID, session.SessionID, messageID, data, o)
			}
			if wantTrace {
				o := ChatObservation{ToolCode: chatToolTraceQuery, Allowed: true, Status: EvidenceStatusSkipped,
					Reason: reason, Summary: "自由提问调用链取证跳过：未解析到服务候选", Data: map[string]any{"limitations": limitations}}
				s.appendToolResult(ctx, userID, session.SessionID, messageID, data, o)
			}
		}
		return
	}
	if wantLog {
		result, err := s.diagnosticAppLogs.CollectApplicationLogs(ctx, userID, ApplicationLogCollectQuery{
			ServiceCandidates: candidates, ServiceCandidateSources: sources,
			ServiceCandidateTrustLevels: trust, ResolutionLimitations: limitations,
			From: from, To: now, MinSeverity: "WARN", WorkloadScopes: workloadScopes,
		})
		if err != nil {
			logger.From(ctx).Warn("free question application log evidence failed", logger.Error(err))
			result = &ApplicationLogEvidenceResult{Status: EvidenceStatusError, Reason: "application log collector failed"}
		}
		result = finalizeApplicationLogEvidence(ctx, s.postgresStore, base, result, s.postgresPayloadMaxBytes)
		obs := buildScenarioApplicationLogObservation(result)
		obs.Summary = "自由提问自动取证：" + obs.Summary
		annotateObservationWindow(&obs, window)
		s.appendToolResult(ctx, userID, session.SessionID, messageID, data, obs)
		for _, env := range envelopesFromScenarioApplicationLog(result) {
			appendEvidenceEnvelope(data, env)
		}
		if result.EvidenceID != "" && result.Status == EvidenceStatusOK {
			appendObservabilityEvidenceReference(data, result.EvidenceID, "应用日志证据")
		}
	}
	if wantTrace {
		result, err := s.diagnosticTraces.CollectTraces(ctx, userID, TraceEvidenceCollectQuery{
			AccountID: base.AccountID, Region: base.Region,
			InstanceID: base.InstanceID, ResourceID: base.ResourceID,
			From: from, To: now,
			ServiceCandidates: candidates, ServiceCandidateSources: sources,
			WorkloadScopes: workloadScopes, ResolutionLimitations: limitations,
			ServiceScope: true,
		})
		if err != nil {
			logger.From(ctx).Warn("free question trace evidence failed", logger.Error(err))
			result = &TraceEvidenceResult{Status: EvidenceStatusError, Reason: "trace collector failed"}
		}
		result = finalizeTraceEvidence(ctx, s.postgresStore, base, result, "", s.postgresPayloadMaxBytes)
		obs := buildScenarioTraceObservation(result)
		obs.Summary = "自由提问自动取证：" + obs.Summary
		annotateObservationWindow(&obs, window)
		s.appendToolResult(ctx, userID, session.SessionID, messageID, data, obs)
		for _, env := range envelopesFromScenarioTrace(result) {
			appendEvidenceEnvelope(data, env)
		}
		if result.EvidenceID != "" && result.Status == EvidenceStatusOK {
			appendObservabilityEvidenceReference(data, result.EvidenceID, "调用链证据")
		}
	}
}

func (s *ChatService) resolveFreeServiceCandidates(ctx context.Context, userID string, resource *AssetContext) ([]string, map[string]string, map[string]string, []string) {
	sources := map[string]string{}
	trust := map[string]string{}
	limitations := []string{}
	if s.serviceResolver == nil || resource == nil {
		return nil, nil, nil, []string{"cmdb_service_resolution_unavailable"}
	}
	appID := strings.TrimSpace(resource.ApplicationID)
	if strings.HasPrefix(appID, "cloud-") {
		appID = ""
	}
	q := ApplicationLogServiceResolveQuery{
		CloudResourceID:   strings.TrimSpace(resource.CloudResourceID),
		AccountID:         strings.TrimSpace(resource.AccountID),
		Region:            strings.TrimSpace(resource.Region),
		CloudResourceType: strings.ToLower(strings.TrimSpace(resource.CloudResourceType)),
		ApplicationID:     appID,
	}
	if (q.CloudResourceID == "" || q.AccountID == "") && q.ApplicationID == "" {
		return nil, nil, nil, []string{"no_service_anchor"}
	}
	resolved, err := s.serviceResolver.ResolveServiceCandidates(ctx, userID, q)
	if err != nil {
		return nil, nil, nil, []string{"cmdb_service_resolution_failed"}
	}
	if resolved == nil {
		return nil, nil, nil, limitations
	}
	seen := map[string]bool{}
	merged := make([]string, 0, 8)
	for _, raw := range resolved.ServiceCandidates {
		name := strings.TrimSpace(raw)
		if name == "" || seen[name] {
			continue
		}
		if len(merged) >= 8 {
			limitations = append(limitations, "service_candidates_truncated")
			break
		}
		seen[name] = true
		merged = append(merged, name)
		if src, ok := resolved.CandidateSources[name]; ok {
			sources[name] = src
		}
		if lvl, ok := resolved.CandidateTrustLevels[name]; ok {
			trust[name] = lvl
		}
	}
	limitations = append(limitations, resolved.Limitations...)
	if len(merged) == 0 {
		return nil, nil, nil, limitations
	}
	return merged, sources, trust, limitations
}
