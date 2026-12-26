// Package application 实现 AI 告警分析用例（Alert §9.2 POST /api/ai/analyze-alert）。
package application

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/internal/ai/toolgateway"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/google/uuid"
)

// AnalyzeAlertInput 分析请求（ops/alert-contract.md §9.2）。
type AnalyzeAlertInput struct {
	AlertID        string
	TimeRange      string
	IncludeLogs    bool
	IncludeMetrics bool
	IncludeChanges bool
}

// AnalyzeAlertResult 分析响应（技术架构设计 §6.3.1）。
type AnalyzeAlertResult struct {
	ConversationID  string   `json:"conversation_id"`
	Summary         string   `json:"summary"`
	RiskLevel       string   `json:"risk_level"`
	Recommendations []string `json:"recommendations"`
	// RecommendationItems 是 recommendations 的逐条来源标注（platform/evidence/knowledge/general_practice）。
	RecommendationItems []RecommendationItem `json:"recommendation_items,omitempty"`
	References          []string             `json:"references"`
	Diagnosis           *ChatDiagnosis       `json:"diagnosis,omitempty"`
	Inferences          []ChatInference      `json:"-"`
	Analysis            *ChatAnalysisMeta    `json:"analysis,omitempty"`
	// EvidenceNotes 说明用户主动关闭的取证项（如 include_logs=false → 用户未选择日志）。
	EvidenceNotes []string `json:"evidence_notes,omitempty"`
	// AnalysisWindow 回显本轮实际使用的统一分析时段（步骤 7/9）。
	AnalysisWindow *AnalyzeWindowMeta `json:"analysis_window,omitempty"`
}

// ToolInvoker AI 工具网关调用 port。
type ToolInvoker interface {
	Invoke(ctx context.Context, providerID string, req toolgateway.ToolRequest) (*toolgateway.ToolResponse, error)
}

// AnalyzeService 告警 AI 分析服务。
type AnalyzeService struct {
	alerts            AlertReader
	tools             ToolInvoker
	providerID        string // 静态兜底 provider；空且无 resolver 时仅返回本地摘要
	resolver          AnalysisProviderResolver
	evidence          MetricEvidencePort
	evidenceSnapshots EvidenceSnapshotStore
	// processDiscovery/processMetricsEnabled 批次 X6 W10b 进程级证据（config 门控默认关闭）。
	processDiscovery        ProcessDiscoveryEvidencePort
	processMetricsEnabled   bool
	alertSnapshotStore      AlertSnapshotEvidenceStore
	evidencePayloadMaxBytes int
	postgres                PostgresEvidencePort
	postgresStore           PostgresEvidenceStore
	// recentChanges 为可选的变更源证据端口（批次 W10a）；nil 时 recent_changes 恒缺失。
	recentChanges RecentChangesPort
	// 场景化应用观测与参数证据端口（analyze-alert 一次性链路自动预采）。
	diagnosticAppLogs     ApplicationLogEvidencePort
	diagnosticTraces      TraceEvidencePort
	topologyGet           TopologyGetPort
	serviceResolver       ApplicationLogServiceResolver
	rdsParameters         RDSParametersPort
	diagnosticAppMetrics  ApplicationMetricsEvidencePort
	cmdbTopology          CMDBTopologyPort
	cmdbTopologyStore     CMDBTopologyEvidenceStore
	elbBackendHealth      ELBBackendHealthPort
	elbBackendHealthStore ELBBackendHealthEvidenceStore
	// postgresDirectLoader 为可选的直连证据回流端口（P2-2）；nil 表示功能未启用。
	postgresDirectLoader    PostgresDirectEvidenceLoader
	networkDeps             NetworkDependencyRecorder
	evidenceLinks           EvidenceLinkPort
	postgresPayloadMaxBytes int
	audit                   AuditRecorder
	// memory 为可选的相似案例记忆能力；nil 表示关闭。
	memory MemoryCaseStore
	// analysisOutputs 是每次分析原始输出/最终回答独立留存；nil 表示关闭。
	analysisOutputs *AnalysisOutputService
	// timezone 是证据本地时间与越限小时分布的统计时区；空值回退 UTC。
	timezone string
	// evidenceChainBudget 是确定性取证链总预算（与 ChatService 同一口径）；<=0 时默认 90s。
	evidenceChainBudget time.Duration
	// now 是当前时间（测试可注入）。
	now func() time.Time
}

// NewAnalyzeService 构造分析服务；providerID 为空时跳过工具网关调用。
func NewAnalyzeService(alerts AlertReader, tools ToolInvoker, providerID string, audit AuditRecorder) *AnalyzeService {
	if audit == nil {
		audit = NoopAuditRecorder{}
	}
	return &AnalyzeService{alerts: alerts, tools: tools, providerID: strings.TrimSpace(providerID), audit: audit, now: time.Now}
}

// SetProviderResolver 注入动态 provider 解析器；设置后每次分析实时解析，
// 前端启停或更换模型无需重启。
func (s *AnalyzeService) SetProviderResolver(resolver AnalysisProviderResolver) {
	if s == nil {
		return
	}
	s.resolver = resolver
}

func (s *AnalyzeService) analysisProviderID() string {
	if s != nil && s.resolver != nil {
		if id, ok := s.resolver.AnalysisProviderID(); ok && strings.TrimSpace(id) != "" {
			return strings.TrimSpace(id)
		}
	}
	if s == nil {
		return ""
	}
	return s.providerID
}

// SetMetricEvidence 注入只读指标证据端口；nil 表示关闭指标证据（灰度开关）。
func (s *AnalyzeService) SetMetricEvidence(port MetricEvidencePort) {
	if s == nil {
		return
	}
	s.evidence = port
}

// SetEvidenceLinks 注入证据-主体关联端口；未注入时跳过关联写入。
func (s *AnalyzeService) SetEvidenceLinks(port EvidenceLinkPort) {
	s.evidenceLinks = port
}

// SetPostgresDirectEvidenceLoader 注入直连证据回流端口（P2-2）；nil 表示功能关闭。
func (s *AnalyzeService) SetPostgresDirectEvidenceLoader(loader PostgresDirectEvidenceLoader) {
	if s != nil {
		s.postgresDirectLoader = loader
	}
}

func (s *AnalyzeService) SetPostgresEvidence(port PostgresEvidencePort, store PostgresEvidenceStore, maxBytes int) {
	if s == nil {
		return
	}
	s.postgres = port
	s.postgresStore = store
	s.postgresPayloadMaxBytes = maxBytes
	if cmdbStore, ok := store.(CMDBTopologyEvidenceStore); ok {
		s.cmdbTopologyStore = cmdbStore
	}
	if elbStore, ok := store.(ELBBackendHealthEvidenceStore); ok {
		s.elbBackendHealthStore = elbStore
	}
}

// SetNetworkDependencyRecorder 注入依赖候选上报端口（可选；adr 决策 4）。
func (s *AnalyzeService) SetNetworkDependencyRecorder(recorder NetworkDependencyRecorder) {
	s.networkDeps = recorder
}

// SetProcessMetricsEvidence 注入进程级证据采集（批次 X6 W10b）；enabled=false 时完全不采集。
func (s *AnalyzeService) SetProcessMetricsEvidence(port ProcessDiscoveryEvidencePort, enabled bool) {
	s.processDiscovery = port
	s.processMetricsEnabled = enabled
}

func (s *AnalyzeService) SetEvidenceSnapshots(store EvidenceSnapshotStore, maxBytes int) {
	if s == nil {
		return
	}
	s.evidenceSnapshots = store
	s.evidencePayloadMaxBytes = maxBytes
	// 批次 W1f：同一存储实例通常同时实现告警快照证据端口；不支持时保持未证据化降级。
	if alertStore, ok := store.(AlertSnapshotEvidenceStore); ok {
		s.alertSnapshotStore = alertStore
	}
	if cmdbStore, ok := store.(CMDBTopologyEvidenceStore); ok {
		s.cmdbTopologyStore = cmdbStore
	}
	if elbStore, ok := store.(ELBBackendHealthEvidenceStore); ok {
		s.elbBackendHealthStore = elbStore
	}
}

// SetRecentChanges 注入变更源证据端口（批次 W10a）；未注入时 recent_changes 证据缺失。
func (s *AnalyzeService) SetRecentChanges(port RecentChangesPort) {
	if s == nil {
		return
	}
	s.recentChanges = port
}

// SetTimezone 设置证据统计时区（应用配置 app.timezone）；空值回退 UTC。
func (s *AnalyzeService) SetTimezone(timezone string) {
	if s == nil {
		return
	}
	s.timezone = strings.TrimSpace(timezone)
}

// SetMemory 注入相似案例记忆能力；nil 表示关闭（payload 不含 similar_cases）。
func (s *AnalyzeService) SetMemory(memory MemoryCaseStore) {
	if s == nil {
		return
	}
	s.memory = memory
}

// SetAnalysisOutputs 注入分析输出独立留存；nil 表示关闭。
func (s *AnalyzeService) SetAnalysisOutputs(service *AnalysisOutputService) {
	if s == nil {
		return
	}
	s.analysisOutputs = service
}

// AnalyzeAlert 加载告警上下文并尝试经 toolgateway 调用 alarm.analyze；失败时回落本地摘要。
func (s *AnalyzeService) AnalyzeAlert(ctx context.Context, userID string, in AnalyzeAlertInput) (*AnalyzeAlertResult, error) {
	if s == nil || s.alerts == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "ai analyze service is not enabled")
	}
	alertID := strings.TrimSpace(in.AlertID)
	if alertID == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "alert_id is required")
	}
	// 告警读取端口按当前用户数据范围过滤；拒绝时不返回任何分析结果。
	alert, err := s.alerts.GetForAnalysis(ctx, userID, alertID)
	if err != nil {
		s.recordScopeDeniedAudit(ctx, alertID, userID, err)
		return nil, err
	}
	// 批次 W1f：告警快照证据化——读取落库后再进 payload，
	// 回放者打开证据抽屉看到的就是模型当时看到的快照。
	alertSnapshotEv := evidenceAlertSnapshot(ctx, s.alertSnapshotStore, alert, s.evidencePayloadMaxBytes)
	timeRange := strings.TrimSpace(in.TimeRange)
	window := resolveAnalyzeWindow(timeRange, alert, s.currentTime(), s.timezone)
	logsNotSelected := !in.IncludeLogs
	evidenceNotes := []string{}
	if logsNotSelected {
		evidenceNotes = append(evidenceNotes, userLogsNotSelectedNote)
	}
	convID := uuid.NewString()
	result := &AnalyzeAlertResult{
		ConversationID:  convID,
		Summary:         buildLocalSummary(alert),
		RiskLevel:       severityToRisk(alert.Severity),
		Recommendations: []string{},
		References:      []string{},
		EvidenceNotes:   evidenceNotes,
		AnalysisWindow:  newAnalyzeWindowMeta(window),
	}
	baseResult := *result
	toolFailed := false
	var toolError string
	var evidence *MetricEvidenceResult
	var resourceEvidence *MetricEvidenceResult
	var resourceObservations []ChatObservation
	var periodicityEvidence *MetricEvidenceResult
	var periodicityObs *ChatObservation
	var postgresEvidence *PostgresEvidenceResult
	// 批次 W10a：变更源证据（include_changes 显式门控，证据链激活该既有标志）。
	var recentChangesEvidence *RecentChangesResult
	var appObservability scenarioObservabilityResult
	var scenarioParams scenarioParameterResult
	var cmdbTopology scenarioCMDBTopologyResult
	var elbBackendHealth scenarioELBBackendHealthResult
	var rawOutput json.RawMessage
	validationRetried := false
	validationRetryOutcome := ""
	var validationRetryPayload map[string]any
	var validationData *chatContextData
	memoryStatus := MemoryStatusSkipped
	var similarCases []chatMemoryCase
	providerID := s.analysisProviderID()
	runData := func() *chatContextData {
		observations := append([]ChatObservation(nil), resourceObservations...)
		if periodicityObs != nil {
			observations = append(observations, *periodicityObs)
		}
		if elbBackendHealth.Observation != nil {
			observations = append(observations, *elbBackendHealth.Observation)
		}
		data := &chatContextData{
			Alert: alert, AlertSnapshot: alertSnapshotEv, Evidence: evidence, ResourceEvidence: resourceEvidence,
			Postgres: postgresEvidence, Observations: observations, Timezone: s.timezone,
			AnalysisWindow: window, LogsNotSelected: logsNotSelected,
		}
		// adr 决策 2：同步证据信封，校验/审计/关联只认信封。
		for _, env := range envelopesFromAlertSnapshot(data.AlertSnapshot) {
			appendEvidenceEnvelope(data, env)
		}
		for _, env := range envelopesFromMetricEvidence(data.Evidence, EvidencePurposeAlertMetric) {
			appendEvidenceEnvelope(data, env)
		}
		for _, env := range envelopesFromMetricEvidence(data.ResourceEvidence, EvidencePurposeResourceSaturation) {
			appendEvidenceEnvelope(data, env)
		}
		for _, env := range envelopesFromMetricEvidence(periodicityEvidence, EvidencePurposeMetricPeriodicity) {
			appendEvidenceEnvelope(data, env)
		}
		for _, env := range envelopesFromPostgresEvidence(data.Postgres) {
			appendEvidenceEnvelope(data, env)
		}
		// P2-2：直连证据回流（告警触发链落库现场）；功能未启用时不追加。
		appendPostgresHeldLocksContext(ctx, s.postgresDirectLoader, userID, alert, data)
		for _, env := range envelopesFromRecentChanges(recentChangesEvidence) {
			appendEvidenceEnvelope(data, env)
		}
		for _, env := range appObservability.Envelopes {
			appendEvidenceEnvelope(data, env)
		}
		for _, env := range scenarioParams.Envelopes {
			appendEvidenceEnvelope(data, env)
		}
		if cmdbTopology.Envelope != nil {
			appendEvidenceEnvelope(data, *cmdbTopology.Envelope)
		}
		if elbBackendHealth.Envelope != nil {
			appendEvidenceEnvelope(data, *elbBackendHealth.Envelope)
		}
		for _, obs := range data.Observations {
			if obs.EvidenceID == "" {
				continue
			}
			subject, _ := obs.Data["resource_id"].(string)
			envType := observationEvidenceType(obs.ToolCode)
			purpose, _ := obs.Data["purpose"].(string)
			appendEvidenceEnvelope(data, EvidenceEnvelope{EvidenceID: obs.EvidenceID, Type: envType, Status: obs.Status, Subject: subject, Purpose: purpose})
		}
		return data
	}
	if s.tools != nil && providerID != "" {
		snapshot := alertSnapshot(alert)
		if alertSnapshotEv != nil {
			// 模型可 cite 的前提是它看得见 evidence_id；注入与落库快照保持逐字节一致。
			snapshot["evidence_id"] = alertSnapshotEv.EvidenceID
		}
		obj := AlertObjectContextOf(alert)
		// 确定性取证链独立总预算（与 ChatService 同口径）：超时由各采集器按既有 ctx
		// 取消语义降级为缺口/失败证据，不阻塞模型分析，也不侵蚀后续模型调用。
		chainCtx, chainCancel := context.WithTimeout(ctx, s.evidenceChainBudgetValue())
		defer chainCancel()
		if in.IncludeMetrics {
			evidence = s.collectMetricEvidence(chainCtx, userID, alert, window)
			resourceObservations, resourceEvidence = collectResourceSaturation(chainCtx, s.evidence, s.evidenceSnapshots, userID, alert, scenarioCompanionSpecs(alert), evidenceSnapshotOptions{
				MaxPointsPerSeries: chatMetricPromptMaxPoints,
				MaxBytes:           s.evidencePayloadMaxBytes,
				Timezone:           s.timezone,
			}, window)
			if s.processMetricsEnabled {
				// 批次 X6 W10b：进程级证据与伴随饱和度并列——同窗口、同实例，
				// 进程序列解释"哪个进程驱动了饱和"（agent 16 进程上限语义见 §10.25.1）。
				processObservations, processEvidence := collectProcessMetrics(chainCtx, s.processDiscovery, s.evidence, s.evidenceSnapshots, userID, alert, evidenceSnapshotOptions{
					MaxPointsPerSeries: chatMetricPromptMaxPoints,
					MaxBytes:           s.evidencePayloadMaxBytes,
					Timezone:           s.timezone,
				}, window)
				resourceObservations = append(resourceObservations, processObservations...)
				if processEvidence != nil && len(processEvidence.Metrics) > 0 {
					if resourceEvidence == nil {
						resourceEvidence = processEvidence
					} else {
						// 合并后可能超过单聚合上限——进程序列与饱和序列共享一份模型输入预算，
						// 合并后再裁剪（裁剪语义不变：先丢 points 保留统计）。
						mergeResourceSaturationResult(resourceEvidence, processEvidence)
						if recapped, capErr := capMetricEvidenceBytes(resourceEvidence, s.evidencePayloadMaxBytes); capErr == nil {
							resourceEvidence = recapped
						}
					}
				}
			}
			periodicityEvidence, periodicityObs = collectMetricPeriodicityEvidence(chainCtx, s.evidence, s.evidenceSnapshots, userID, alert, evidence, evidenceSnapshotOptions{
				MaxPointsPerSeries: chatMetricPromptMaxPoints,
				MaxBytes:           s.evidencePayloadMaxBytes,
				Timezone:           s.timezone,
			})
			postgresEvidence = s.collectPostgresEvidence(chainCtx, userID, alert, evidence, logsNotSelected, window)
		}
		// 相似案例记忆（阶段 1）：命中则与 evidence 平级注入，失败降级不中断分析。
		similarCases, memoryStatus = s.searchSimilarCases(chainCtx, userID, alert, evidence)
		resourceCollection := resourceSaturationStatusEntries(resourceObservations)
		payload := map[string]any{
			"alert_id":        alertID,
			"time_range":      timeRange,
			"analysis_window": window.PromptData(),
			"include_logs":    in.IncludeLogs,
			"include_metrics": in.IncludeMetrics,
			"include_changes": in.IncludeChanges,
			// alert 为完整告警快照（含 description/annotations/状态/时间/来源）；
			// 其余平铺字段保留给既有 provider 兼容。
			"alert":            snapshot,
			"alert_name":       alert.Name,
			"alert_summary":    alert.Summary,
			"alert_severity":   alert.Severity,
			"application_name": alert.ApplicationName,
			"resource_name":    alert.ResourceName,
			"labels":           alert.Labels,
		}
		if len(evidenceNotes) > 0 {
			payload["evidence_notes"] = evidenceNotes
		}
		if evidence != nil {
			payload["evidence"] = evidence
		}
		if resourceEvidence != nil {
			payload["resource_saturation"] = resourceEvidence
		}
		if periodicityEvidence != nil {
			payload["metric_periodicity"] = periodicityEvidence
		}
		if len(resourceCollection) > 0 {
			payload["resource_saturation_collection"] = resourceCollection
		}
		// 批次 W10a：变更源证据（诊断时同步读取 CMDB 持久事实，EvidencePlan 驱动）。
		if in.IncludeChanges && s.recentChanges != nil {
			_, recentChangesEvidence = collectRecentChanges(chainCtx, s.recentChanges, userID, alert, window)
		}
		if recentChangesEvidence != nil {
			payload["recent_changes"] = recentChangesEvidence
		}
		// 场景化应用观测/参数证据自动预采（按 EvidencePlan 声明；端口未配置或无候选时保持缺失）。
		skipLog, skipTrace := false, false
		if postgresEvidence != nil {
			skipLog = postgresEvidence.ApplicationLogEvidence != nil
			skipTrace = postgresEvidence.TraceEvidence != nil
		}
		appObservability = collectScenarioObservabilityEvidence(chainCtx, userID, alert, scenarioObservabilityInputs{
			AppLogs: s.diagnosticAppLogs, Traces: s.diagnosticTraces, Topology: s.topologyGet,
			ServiceResolver: s.serviceResolver, Store: s.postgresStore, MaxBytes: s.postgresPayloadMaxBytes,
			WorkloadScopes:  scenarioWorkloadScopesFromPostgres(postgresEvidence),
			SkipAppLog:      skipLog,
			SkipTrace:       skipTrace,
			LogsNotSelected: logsNotSelected,
			From:            window.From, To: window.To, Timezone: s.timezone,
			AuthorizeTool: func(ctx context.Context, toolCode string) (bool, string, string) {
				return s.authorizeAnalysisTool(ctx, userID, toolCode)
			},
		})
		scenarioParams = collectScenarioParameterEvidence(chainCtx, userID, alert, postgresEvidence, scenarioParameterInputs{
			RDSParameters: s.rdsParameters, AppMetrics: s.diagnosticAppMetrics,
			Store: s.postgresStore, MaxBytes: s.postgresPayloadMaxBytes, Timezone: s.timezone,
			From: window.From, To: window.To,
			AuthorizeTool: func(ctx context.Context, toolCode string) (bool, string, string) {
				return s.authorizeAnalysisTool(ctx, userID, toolCode)
			},
		})
		cmdbTopology = collectScenarioCMDBTopologyEvidence(chainCtx, userID, alert, scenarioCMDBTopologyInputs{
			Port: s.cmdbTopology, Store: s.cmdbTopologyStore, MaxBytes: s.evidencePayloadMaxBytes,
		})
		elbBackendHealth = collectScenarioELBBackendHealthEvidence(chainCtx, userID, alert, scenarioELBBackendHealthInputs{
			Port: s.elbBackendHealth, Store: s.elbBackendHealthStore, MaxBytes: s.evidencePayloadMaxBytes,
		})
		if appObservability.AppLog != nil {
			payload["application_log"] = appObservability.AppLog
		}
		if appObservability.Trace != nil {
			payload["trace"] = appObservability.Trace
		}
		if appObservability.Topology != nil {
			payload["topology"] = appObservability.Topology
		}
		if scenarioParams.RDSParameters != nil {
			payload["rds_parameters"] = scenarioParams.RDSParameters
		}
		if len(scenarioParams.AppMetrics) > 0 {
			payload["application_metrics"] = scenarioParams.AppMetrics
		}
		if cmdbTopology.Topology != nil {
			payload[EvidenceTypeCMDBTopology] = cmdbTopology.Topology
		}
		if elbBackendHealth.Health != nil {
			payload[EvidenceTypeELBBackendHealth] = elbBackendHealth.Health
		}
		if postgresEvidence != nil {
			payload["postgres_activity"] = postgresEvidence
			if postgresEvidence.LockEvidence != nil {
				payload["postgres_lock"] = postgresEvidence.LockEvidence
			}
			if postgresEvidence.TopSQLEvidence != nil {
				payload["postgres_top_sql"] = postgresEvidence.TopSQLEvidence
			}
			if postgresEvidence.WaitEventEvidence != nil {
				payload["postgres_wait_events"] = postgresEvidence.WaitEventEvidence
			}
			if postgresEvidence.DBLogEvidence != nil {
				payload["postgres_db_log"] = postgresEvidence.DBLogEvidence
			}
			if postgresEvidence.WorkloadResolutionEvidence != nil {
				payload["workload_resolution"] = postgresEvidence.WorkloadResolutionEvidence
			}
			if postgresEvidence.ApplicationLogEvidence != nil {
				payload["application_log"] = postgresEvidence.ApplicationLogEvidence
			}
			if postgresEvidence.TraceEvidence != nil {
				payload["trace"] = postgresEvidence.TraceEvidence
			}
			if postgresEvidence.K8sWorkloadEventsEvidence != nil {
				payload["k8s_workload_events"] = postgresEvidence.K8sWorkloadEventsEvidence
			}
		}
		if len(similarCases) > 0 {
			payload["similar_cases"] = similarCases
		}
		invokeReq := toolgateway.ToolRequest{
			UserID:       userID,
			ToolCode:     "alarm.analyze",
			Resource:     "alerts",
			Action:       "analyze",
			Payload:      payload,
			SystemPrompt: analysisSystemPromptForAlert(alert),
			UserPrompt:   buildAnalysisUserPrompt(snapshot, evidence, resourceEvidence, periodicityEvidence, resourceCollection, postgresEvidence, recentChangesEvidence, similarCases, analysisPromptExtras(payload)),
			// 与 HTTP 入口 app:ai.analysis:analyze 保持一致，避免网关按 resource/action 拼出
			// 未种子的 app:alerts:analyze 导致静默拒绝。
			RequiredPermission: "app:ai.analysis:analyze",
			// 工具调用继承告警对象上下文，网关按同一套映射复核数据范围（纵深防御）。
			OwnerID: obj.Owner, Dept: obj.Dept, Team: obj.Team, Region: obj.Region, Tags: obj.Tags,
		}
		resp, invokeErr := s.tools.Invoke(ctx, providerID, invokeReq)
		if invokeErr != nil {
			toolFailed = true
			toolError = invokeErr.Error()
		} else if resp != nil && !resp.Allowed {
			toolFailed = true
			reason := strings.TrimSpace(resp.Reason)
			if reason == "" {
				reason = "tool authorization denied"
			}
			toolError = "authorization_denied: " + reason
			logger.From(ctx).Warn("ai analyze tool call denied", logger.String("reason", reason))
		} else if resp != nil && resp.Data != nil {
			if raw, marshalErr := json.Marshal(resp.Data); marshalErr == nil {
				rawOutput = raw
			}
			if degraded, _ := resp.Data["degraded"].(bool); degraded {
				toolFailed = true
				toolError = "provider_degraded"
			}
			mergeToolResponse(result, resp.Data)
			if !toolFailed {
				validationData = runData()
				var retryRaw json.RawMessage
				result, retryRaw, validationRetried, validationRetryOutcome, validationRetryPayload = s.retryAnalyzeValidation(ctx, providerID, invokeReq, &baseResult, result, validationData)
				if len(retryRaw) > 0 {
					rawOutput = retryRaw
				}
			}
		}
		result.References = filterAnalyzeEvidenceReferences(result.References, evidence, resourceEvidence, periodicityEvidence)
		if len(result.References) == 0 {
			if refs := evidenceReferences(evidence, resourceEvidence, periodicityEvidence); len(refs) > 0 {
				result.References = refs
			}
		}
	}
	for _, env := range append(append([]EvidenceEnvelope(nil), appObservability.Envelopes...), scenarioParams.Envelopes...) {
		if env.Status == EvidenceStatusOK && env.EvidenceID != "" {
			result.References = appendUniqueString(result.References, "observability evidence "+env.EvidenceID)
		}
	}
	if env := cmdbTopology.Envelope; env != nil && env.Status == EvidenceStatusOK && env.EvidenceID != "" {
		result.References = appendUniqueString(result.References, "observability evidence "+env.EvidenceID)
	}
	if env := elbBackendHealth.Envelope; env != nil && env.Status == EvidenceStatusOK && env.EvidenceID != "" {
		result.References = appendUniqueString(result.References, "observability evidence "+env.EvidenceID)
	}
	if diagnosis := buildDiagnosis(runData()); diagnosis != nil {
		diagnosis.Inferences = append(diagnosis.Inferences, result.Inferences...)
		result.Diagnosis = diagnosis
		result.Inferences = nil
		// postgres 长事务场景保留确定性分类与证据锚点；summary/recommendations 优先使用
		// 模型基于具体事实生成的内容，平台模板只在模型失败、字段缺失或文本无事实锚点时兜底。
		if diagnosis.scenario == DiagnosisScenarioPostgresLongTransaction {
			if toolFailed || strings.TrimSpace(result.Summary) == "" || result.Summary == baseResult.Summary || !postgresTextHasConcreteFacts(result.Summary, diagnosis) {
				result.Summary = postgresDiagnosisSummary(diagnosis)
			}
			if len(result.Recommendations) == 0 || !postgresTextHasConcreteFacts(strings.Join(result.Recommendations, " "), diagnosis) {
				result.Recommendations = postgresDiagnosisRecommendations(diagnosis)
				result.RecommendationItems = postgresRecommendationItems(result.Recommendations)
			}
			for _, reference := range evidenceReferences(evidence, resourceEvidence, periodicityEvidence) {
				result.References = appendUniqueString(result.References, reference)
			}
		}
		// postgres_activity 由场景 EvidencePlan 触发时，activity 与子证据锚点对所有
		// RDS 场景都是本轮支持性证据；不能只在长事务分支暴露，否则连接使用率
		// 场景的 analyze 引用会被 metrics-only 过滤链吞掉。
		if postgresEvidence != nil {
			for _, anchor := range postgresEvidenceAnchors(postgresEvidence) {
				if anchor.Status == EvidenceStatusOK {
					result.References = appendUniqueString(result.References, "observability evidence "+anchor.ID)
				}
			}
		}
		applyScenarioPlatformDiagnosisFallback(result, baseResult.Summary, diagnosis, toolFailed)
	}
	linkEvidenceBestEffort(ctx, s.evidenceLinks, runData(),
		evidenceSubject{Type: EvidenceSubjectAlert, ID: alert.ID},
		evidenceSubject{Type: EvidenceSubjectAnalysisRun, ID: convID},
	)
	// 服务端回答校验（design §5.4）：引用必须属于本次运行且 status=ok。
	validationTarget := &ChatAnswer{
		Summary: result.Summary, Evidence: result.References, Recommendations: result.Recommendations,
		Diagnosis: result.Diagnosis, Inferences: result.Inferences,
	}
	if validationData == nil {
		validationData = runData()
	}
	validation := validateAnswerReferences(validationTarget, validationData)
	validationPayload := validationAuditPayload(validation)
	validationPayload["status"] = "passed"
	if validationRetryOutcome != "" {
		validationPayload["validation_retried"] = validationRetried
		validationPayload["validation_retry"] = validationRetryOutcome
	}
	if validation.failed() {
		validationPayload["status"] = "failed"
		result.Summary = validationTarget.Summary
		result.References = validationTarget.Evidence
		result.Recommendations = validationTarget.Recommendations
		result.Diagnosis = validationTarget.Diagnosis
		result.Inferences = validationTarget.Inferences
		payload := validationAuditPayload(validation)
		payload["alert_id"] = alertID
		payload["conversation_id"] = convID
		if s.audit != nil {
			_ = s.audit.Record(ctx, AuditRecord{
				ResourceType: "ai", ResourceID: convID, Action: AuditAnswerValidation,
				UserID: userID, Payload: payload,
			})
		}
	}
	if validationRetryPayload != nil {
		payload := make(map[string]any, len(validationRetryPayload)+3)
		for key, value := range validationRetryPayload {
			payload[key] = value
		}
		payload["alert_id"] = alertID
		payload["conversation_id"] = convID
		payload["retry_outcome"] = validationRetryOutcome
		if s.audit != nil {
			_ = s.audit.Record(ctx, AuditRecord{
				ResourceType: "ai", ResourceID: convID, Action: AuditAnswerValidation,
				UserID: userID, Payload: payload,
			})
		}
	}
	result.RecommendationItems = annotateRecommendationItems(result.Recommendations, result.RecommendationItems, validationData)
	result.Analysis = &ChatAnalysisMeta{
		ProviderID: providerID, PromptVersion: analysisPromptVersion,
		AnalyzedAt: time.Now().Unix(), TraceID: httpx.TraceIDFromCtx(ctx),
	}
	s.recordAnalysisOutput(ctx, userID, alertID, convID, toolFailed, rawOutput, result, validationPayload, runData())
	s.recordAnalyzeAudit(ctx, alertID, userID, convID, toolFailed, toolError, result.RiskLevel, runData(), memoryStatus, len(similarCases))
	return result, nil
}

// recordAnalysisOutput 按 best-effort 留存本次分析的原始结构化输出与最终回答。
// 写入失败只记录日志，不阻断告警分析主链路。
func (s *AnalyzeService) recordAnalysisOutput(ctx context.Context, userID, alertID, convID string, toolFailed bool, raw json.RawMessage, result *AnalyzeAlertResult, validation map[string]any, runData *chatContextData) {
	if s == nil || s.analysisOutputs == nil || result == nil || runData == nil {
		return
	}
	evidence, resourceEvidence, postgresEvidence := runData.Evidence, runData.ResourceEvidence, runData.Postgres
	status := "success"
	if toolFailed {
		status = "partial"
	}
	var coverage any
	if result.Diagnosis != nil && result.Diagnosis.Coverage != nil {
		coverage = result.Diagnosis.Coverage
	}
	windowStart, windowEnd := int64(0), int64(0)
	if evidence != nil {
		windowStart, windowEnd = evidence.WindowStart, evidence.WindowEnd
	}
	if windowStart == 0 && resourceEvidence != nil {
		windowStart, windowEnd = resourceEvidence.WindowStart, resourceEvidence.WindowEnd
	}
	if windowStart == 0 && postgresEvidence != nil {
		windowStart, windowEnd = postgresEvidence.WindowStart, postgresEvidence.WindowEnd
	}
	providerName, model := "", ""
	if catalog, ok := s.resolver.(toolgateway.ChatModelCatalog); ok {
		if provider, found := catalog.ChatProviderByID(providerIDOf(result.Analysis)); found {
			providerName, model = provider.Name, provider.Model
		}
	}
	input := AnalysisOutputInput{
		RunType: domain.AnalysisOutputRunAnalyzeAlert, RunID: convID, UserID: userID, AlertID: alertID,
		TraceID: httpx.TraceIDFromCtx(ctx), ProviderID: providerIDOf(result.Analysis),
		ProviderName: providerName, Model: model, PromptVersion: analysisPromptVersion,
		Status: status, WindowStart: windowStart, WindowEnd: windowEnd,
		RawOutput: raw, FinalAnswer: result, Validation: validation,
		EvidenceRefs: evidenceAuditEntries(runData), Coverage: coverage,
	}
	if err := s.analysisOutputs.Record(ctx, input); err != nil {
		logger.From(ctx).Warn("ai analysis output persist failed", logger.String("conversation_id", convID), logger.Error(err))
	}
}

func providerIDOf(meta *ChatAnalysisMeta) string {
	if meta == nil {
		return ""
	}
	return meta.ProviderID
}

func (s *AnalyzeService) recordAnalyzeAudit(ctx context.Context, alertID, userID, convID string, toolFailed bool, toolError, riskLevel string, runData *chatContextData, memoryStatus string, memoryUsed int) {
	if s == nil || s.audit == nil || runData == nil {
		return
	}
	evidence, postgresEvidence := runData.Evidence, runData.Postgres
	result := "success"
	payload := map[string]any{
		"alert_id": alertID, "conversation_id": convID,
		"evidence":   evidenceAuditEntries(runData),
		"risk_level": riskLevel, "result": result,
		"memory_status": memoryStatus, "memory_used": memoryUsed,
	}
	if toolFailed {
		payload["result"] = "partial"
		payload["tool_error"] = toolError
	}
	if evidence != nil {
		payload["evidence_status"] = evidence.Status
		if ids := evidenceIDs(evidence); len(ids) > 0 {
			payload["evidence_ids"] = ids
		}
	}
	if postgresEvidence != nil {
		payload["postgres_status"] = postgresEvidence.Status
		if postgresEvidence.EvidenceID != "" {
			payload["postgres_evidence_id"] = postgresEvidence.EvidenceID
		}
		if postgresEvidence.LockEvidence != nil {
			payload["postgres_lock_status"] = postgresEvidence.LockEvidence.Status
			if postgresEvidence.LockEvidence.EvidenceID != "" {
				payload["postgres_lock_evidence_id"] = postgresEvidence.LockEvidence.EvidenceID
			}
		}
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "ai",
		ResourceID:   convID,
		Action:       AuditAnalyzeAlert,
		UserID:       userID,
		Payload:      payload,
	})
}

// recordScopeDeniedAudit 记录按数据范围被拒绝的分析请求，便于审计追溯越权尝试。
// 仅在权限不足时写审计；其它错误（不存在、内部错误）由调用方按原语义返回。
func (s *AnalyzeService) recordScopeDeniedAudit(ctx context.Context, alertID, userID string, err error) {
	if s == nil || s.audit == nil || err == nil {
		return
	}
	appErr := apperr.FromError(err)
	if appErr == nil || appErr.Code != apperr.CodePermissionDenied {
		return
	}
	reason := strings.TrimSpace(appErr.Message)
	if reason == "" {
		reason = "data scope denied"
	}
	logger.From(ctx).Warn("ai alert analysis denied by data scope",
		logger.String("alert_id", alertID), logger.String("user_id", userID))
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "ai",
		ResourceID:   alertID,
		Action:       AuditAnalyzeAlert,
		UserID:       userID,
		Payload: map[string]any{
			"alert_id": alertID, "result": "denied", "scope_denied": true, "reason": reason,
		},
	})
}
