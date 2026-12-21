package application

import (
	"strings"

	aievidence "github.com/734965549/aiops/internal/ai/evidence"
)

// 覆盖度 v2 的缺口码映射（证据完备性 design §6.5/§9）。
// 缺口码按“证据状态 + 采集器稳定标识”确定性映射，不解析自由文本推断更多语义。

// collectorGapCode 把采集器失败状态映射到平台类缺口码：超时单列，能力缺席算未采集。
func collectorGapCode(status, reason string) string {
	lower := strings.ToLower(reason)
	switch {
	case strings.Contains(lower, "timeout") || strings.Contains(lower, "deadline"):
		return aievidence.GapCollectorTimeout
	case status == EvidenceStatusUnsupported || status == EvidenceStatusSkipped:
		return aievidence.GapEvidenceNotCollect
	default:
		return aievidence.GapCollectorFailed
	}
}

func hasLimitation(limitations []string, want string) bool {
	for _, limitation := range limitations {
		if limitation == want {
			return true
		}
	}
	return false
}

func postgresDBLogGapCode(postgres *PostgresEvidenceResult) string {
	if postgres == nil || postgres.DBLogEvidence == nil {
		return aievidence.GapEvidenceNotCollect
	}
	dbLog := postgres.DBLogEvidence
	if dbLog.Status == EvidenceStatusOK && dbLog.EvidenceID != "" {
		return ""
	}
	return collectorGapCode(dbLog.Status, dbLog.Reason)
}

func resourceSaturationGapCode(status, reason string) string {
	switch status {
	case EvidenceCoveragePartial:
		return aievidence.GapResourceMetricsPartial
	case EvidenceCoverageFailed:
		return collectorGapCode(EvidenceStatusError, reason)
	case EvidenceCoverageOptional:
		return aievidence.GapEvidenceNotCollect
	}
	return ""
}

// postgresSessionEndGapCode 在 postgresSessionEndCoverage 的状态基础上选出缺口码；
// 与日志可用性、pid 可解析性、截断三种原因一一对应。
func postgresSessionEndGapCode(postgres *PostgresEvidenceResult, status string) string {
	if status == EvidenceCoverageOK {
		return ""
	}
	if postgres == nil || postgres.DBLogEvidence == nil {
		return aievidence.GapEvidenceNotCollect
	}
	dbLog := postgres.DBLogEvidence
	switch {
	case dbLog.Status != EvidenceStatusOK || dbLog.EvidenceID == "":
		return collectorGapCode(dbLog.Status, dbLog.Reason)
	case dbLog.ErrorLogPIDUnparsed > 0 && dbLog.ErrorLogPIDParsed == 0:
		return aievidence.GapErrorLogPIDUnparsed
	case dbLog.Truncated:
		return aievidence.GapEvidenceTruncated
	default:
		return aievidence.GapSessionEndLogAbsent
	}
}

// clientWorkloadResolutionCoverage 评估“客户端 → 工作负载”身份链证据（P1-2）：
//   - 解析到无歧义的工作负载 → ok（T3，网络/编排层事实，不是应用自报名）；
//   - 只解析到节点/非容器 ECS → partial：能说明来自哪台机器，但不能说明是哪个服务；
//   - 无解析、歧义、证据失败或解析器未配置 → missing/failed，缺口码取最具体的原因。
func clientWorkloadResolutionCoverage(postgres *PostgresEvidenceResult) (status, evidenceID, reason, gap string) {
	if postgres == nil || postgres.WorkloadResolutionEvidence == nil {
		return EvidenceCoverageMissing, "", "client workload resolution was not collected", aievidence.GapWorkloadResolutionUnavail
	}
	resolution := postgres.WorkloadResolutionEvidence
	switch resolution.Status {
	case EvidenceStatusOK:
	case EvidenceStatusSkipped:
		return EvidenceCoverageMissing, "", fallbackDiagnosisText(resolution.Reason, resolution.Status), aievidence.GapWorkloadResolutionUnavail
	default:
		return EvidenceCoverageFailed, "", fallbackDiagnosisText(resolution.Reason, resolution.Status), collectorGapCode(resolution.Status, resolution.Reason)
	}
	if resolution.EvidenceID == "" {
		return EvidenceCoverageMissing, "", "workload resolution evidence was not persisted", aievidence.GapWorkloadResolutionUnavail
	}
	best, ok := resolution.BestResolution()
	switch {
	case ok && best.Granularity == aievidence.WorkloadGranularityWorkload:
		return EvidenceCoverageOK, resolution.EvidenceID, "", ""
	case ok && best.Granularity == aievidence.WorkloadGranularityNode:
		return EvidenceCoveragePartial, resolution.EvidenceID, "client resolved to a CCE node only; the workload behind it is not identifiable", firstNonEmptyString(best.GapCode, aievidence.GapWorkloadResolutionUnavail)
	case ok:
		return EvidenceCoveragePartial, resolution.EvidenceID, "client resolved to a non-container resource only; no workload identity", aievidence.GapWorkloadResolutionUnavail
	}
	return EvidenceCoverageMissing, resolution.EvidenceID, "client could not be resolved to any resource or workload", unresolvedWorkloadGapCode(resolution)
}

// unresolvedWorkloadGapCode 在没有任何可归属解析时，按优先级选出最能指导整改的缺口码：
// 歧义 > RBAC 拒绝 > 清单空档 > 同步模式缺私网 IP > 集群元数据缺失 > 未分类。
func unresolvedWorkloadGapCode(resolution *WorkloadResolutionEvidenceResult) string {
	priority := []string{
		aievidence.GapPodIPAmbiguous, aievidence.GapCCERBACDenied, aievidence.GapPodInventoryGap,
		aievidence.GapSyncModeCESNoPrivateIP, aievidence.GapCCENetworkMetadataMissing, aievidence.GapClientIPUnclassified,
	}
	present := map[string]bool{}
	for _, item := range resolution.Resolutions {
		if item.GapCode != "" {
			present[item.GapCode] = true
		}
	}
	for _, limitation := range resolution.Limitations {
		present[limitation] = true
	}
	for _, code := range priority {
		if present[code] {
			return code
		}
	}
	return aievidence.GapWorkloadResolutionUnavail
}

// callChainTraceCoverage 评估事务开启时刻的调用链证据（P1-4b）：
//   - ok 且至少命中一条 db span → ok（应用原因组可计入）；
//   - ok 但 0 命中 → optional_missing：窗口内无命中不等价于“已覆盖”，
//     缺口码按最具体原因（实例坐标缺失 > 无遥测命中）；
//   - skipped/unsupported/error → missing/failed，缺口码取采集状态对应原因。
func callChainTraceCoverage(postgres *PostgresEvidenceResult) (status, evidenceID, reason, gap string) {
	if postgres == nil || postgres.TraceEvidence == nil {
		return EvidenceCoverageMissing, "", "call chain trace evidence was not collected", aievidence.GapCallChainTraceUnavail
	}
	trace := postgres.TraceEvidence
	switch trace.Status {
	case EvidenceStatusOK:
	case EvidenceStatusSkipped:
		gap = aievidence.GapCallChainTraceUnavail
		if strings.Contains(trace.Reason, "no service candidates") {
			gap = aievidence.GapNoServiceCandidates
		}
		if hasLimitation(trace.Limitations, aievidence.LimitationTraceInstanceIPUnknown) {
			gap = aievidence.GapCallChainTraceUnavail
		}
		return EvidenceCoverageMissing, "", fallbackDiagnosisText(trace.Reason, trace.Status), gap
	default:
		return EvidenceCoverageFailed, "", fallbackDiagnosisText(trace.Reason, trace.Status), collectorGapCode(trace.Status, trace.Reason)
	}
	if trace.EvidenceID == "" {
		return EvidenceCoverageMissing, "", "trace evidence was not persisted", aievidence.GapCallChainTraceUnavail
	}
	if len(trace.Spans) > 0 {
		return EvidenceCoverageOK, trace.EvidenceID, "", ""
	}
	// 0 命中：已按工作负载/服务候选诚实检索但窗口内没有命中本实例的 db span——
	// 可能是服务无 OTel 埋点、server.address 为域名形式或窗口内确实无调用。
	gap = aievidence.GapServiceWithoutOTel
	if hasLimitation(trace.Limitations, aievidence.LimitationTraceInstanceIPUnknown) {
		gap = aievidence.GapCallChainTraceUnavail
	}
	return EvidenceCoverageOptional, trace.EvidenceID, "no db spans targeting this instance in the anchor windows", gap
}

func applicationLogGapCode(postgres *PostgresEvidenceResult, status string) string {
	if status == EvidenceCoverageOK {
		return ""
	}
	if postgres == nil || postgres.ApplicationLogEvidence == nil {
		return aievidence.GapEvidenceNotCollect
	}
	appLog := postgres.ApplicationLogEvidence
	// LTS 未配置只在没有任何后端给出结果时才是缺口原因：已有后端成功返回（即使 0 条）时，
	// 缺口应如实归因到“无条目”，而不是被另一个账号的配置缺失掩盖。
	if appLog.Status != EvidenceStatusOK && hasLimitation(appLog.Limitations, aievidence.LimitationLTSNotConfigured) {
		return aievidence.GapLTSNotConfigured
	}
	switch appLog.Status {
	case EvidenceStatusOK:
		if hasLimitation(appLog.Limitations, "some_service_queries_failed") && len(appLog.CollectionErrors) > 0 {
			return collectorGapCode(EvidenceStatusError, appLog.CollectionErrors[0])
		}
		return aievidence.GapApplicationLogNoEntries
	case EvidenceStatusSkipped:
		if strings.Contains(appLog.Reason, "no service candidates") {
			return aievidence.GapNoServiceCandidates
		}
		return aievidence.GapEvidenceNotCollect
	default:
		return collectorGapCode(appLog.Status, appLog.Reason)
	}
}

// summarizeApplicationCauseCoverage 计算“应用原因必需”组是否满足：
// 事务结束方式 + 客户端工作负载解析 + （调用链 trace 与应用日志至少一项）。
func summarizeApplicationCauseCoverage(items []EvidenceCoverageItem) *ApplicationCauseCoverage {
	ok := map[string]bool{}
	for _, item := range items {
		if item.Level == EvidenceLevelApplicationCause && item.Status == EvidenceCoverageOK {
			ok[item.Evidence] = true
		}
	}
	missing := []string{}
	if !ok["session_end"] {
		missing = append(missing, "session_end")
	}
	if !ok["client_workload_resolution"] {
		missing = append(missing, "client_workload_resolution")
	}
	if !ok["call_chain_trace"] && !ok["application_logs"] {
		missing = append(missing, "call_chain_trace_or_application_logs")
	}
	return &ApplicationCauseCoverage{Satisfied: len(missing) == 0, Missing: missing}
}

// recentChangesCoverage 评估变更源证据覆盖度（P1-5 声明补全）。
// 变更记录是 CMDB 持久事实、采集不快照（无 evidence_id），覆盖判定以信封状态为准：
// ok（含零命中——"窗口内无变更"是对变更引入假设的确定性否定回答）；
// 未采集/端口未装配如实 optional_missing。
func recentChangesCoverage(data *chatContextData) (status, evidenceID, reason string) {
	if data == nil {
		return EvidenceCoverageOptional, "", "recent changes evidence not collected"
	}
	for _, env := range data.EvidenceItems {
		if env.Type != "recent_changes" {
			continue
		}
		if env.Status == EvidenceStatusOK {
			return EvidenceCoverageOK, "", ""
		}
		if result, ok := env.Payload.(*RecentChangesResult); ok && result != nil {
			return EvidenceCoverageFailed, "", fallbackDiagnosisText(result.Reason, env.Status)
		}
		return EvidenceCoverageFailed, "", "recent changes evidence " + env.Status
	}
	return EvidenceCoverageOptional, "", "recent changes evidence not collected"
}

// recentChangesGapCode 变更证据缺口码：采集失败按平台类映射，未采集记 evidence_not_collected。
func recentChangesGapCode(status string) string {
	switch status {
	case EvidenceCoverageOK, EvidenceCoverageContext, EvidenceCoverageNotApplicable:
		return ""
	case EvidenceCoverageFailed:
		return aievidence.GapCollectorFailed
	default:
		return aievidence.GapEvidenceNotCollect
	}
}

// rdsParametersCoverage 实例参数证据覆盖度（P1-6）：按信封检测，
// 未采集记 optional_missing 并附 gap_tool（循环内可由 rds.parameters.query 补查）。
func rdsParametersCoverage(data *chatContextData) (status, evidenceID, reason string) {
	if data == nil {
		return EvidenceCoverageOptional, "", "rds parameters evidence not collected"
	}
	for _, env := range data.EvidenceItems {
		if env.Type != "rds_parameters" {
			continue
		}
		if env.Status == EvidenceStatusOK && env.EvidenceID != "" {
			return EvidenceCoverageOK, env.EvidenceID, ""
		}
		if result, ok := env.Payload.(*RDSParametersEvidenceResult); ok && result != nil {
			return EvidenceCoverageFailed, "", fallbackDiagnosisText(result.Reason, env.Status)
		}
		return EvidenceCoverageFailed, "", "rds parameters evidence " + env.Status
	}
	return EvidenceCoverageOptional, "", "rds parameters evidence not collected"
}

// rdsParametersGapCode 参数证据缺口码：与变更证据同一口径——
// 采集失败按平台类映射，未采集记 evidence_not_collected。
func rdsParametersGapCode(status string) string {
	switch status {
	case EvidenceCoverageOK, EvidenceCoverageContext, EvidenceCoverageNotApplicable:
		return ""
	case EvidenceCoverageFailed:
		return aievidence.GapCollectorFailed
	default:
		return aievidence.GapEvidenceNotCollect
	}
}

// applicationMetricsCoverage 应用指标证据覆盖度（P1-6 L8）：按信封检测，
// 未采集记 optional_missing 并附 gap_tool（循环内可由 app.metrics.query 补查）。
func applicationMetricsCoverage(data *chatContextData) (status, evidenceID, reason string) {
	if data == nil {
		return EvidenceCoverageOptional, "", "application metrics evidence not collected"
	}
	for _, env := range data.EvidenceItems {
		if env.Type != "application_metrics" {
			continue
		}
		if env.Status == EvidenceStatusOK && env.EvidenceID != "" {
			return EvidenceCoverageOK, env.EvidenceID, ""
		}
		if result, ok := env.Payload.(*ApplicationMetricsEvidenceResult); ok && result != nil {
			return EvidenceCoverageFailed, "", fallbackDiagnosisText(result.Reason, env.Status)
		}
		return EvidenceCoverageFailed, "", "application metrics evidence " + env.Status
	}
	return EvidenceCoverageOptional, "", "application metrics evidence not collected"
}

// applicationMetricsGapCode 应用指标证据缺口码：采集失败按平台类映射，未采集记 evidence_not_collected。
func applicationMetricsGapCode(status string) string {
	switch status {
	case EvidenceCoverageOK, EvidenceCoverageContext, EvidenceCoverageNotApplicable:
		return ""
	case EvidenceCoverageFailed:
		return aievidence.GapCollectorFailed
	default:
		return aievidence.GapEvidenceNotCollect
	}
}

// metricPeriodicityCoverage 周期画像证据覆盖度（P1-6 L10）：按信封 purpose 检测
// （与告警现场指标同为 metrics 类型，靠 purpose 区分）。
func metricPeriodicityCoverage(data *chatContextData) (status, evidenceID, reason string) {
	if data == nil {
		return EvidenceCoverageOptional, "", "metric periodicity evidence not collected"
	}
	for _, env := range data.EvidenceItems {
		if env.Type != "metrics" || env.Purpose != EvidencePurposeMetricPeriodicity {
			continue
		}
		if env.Status == EvidenceStatusOK && env.EvidenceID != "" {
			return EvidenceCoverageOK, env.EvidenceID, ""
		}
		if result, ok := env.Payload.(*MetricEvidenceResult); ok && result != nil {
			return EvidenceCoverageFailed, "", fallbackDiagnosisText(result.Reason, env.Status)
		}
		return EvidenceCoverageFailed, "", "metric periodicity evidence " + env.Status
	}
	return EvidenceCoverageOptional, "", "metric periodicity evidence not collected"
}

// metricPeriodicityGapCode 周期画像缺口码：采集失败按平台类映射，未采集记 evidence_not_collected。
func metricPeriodicityGapCode(status string) string {
	switch status {
	case EvidenceCoverageOK, EvidenceCoverageContext, EvidenceCoverageNotApplicable:
		return ""
	case EvidenceCoverageFailed:
		return aievidence.GapCollectorFailed
	default:
		return aievidence.GapEvidenceNotCollect
	}
}

// postgresHeldLocksCoverage 直连持锁证据覆盖度（P2-2）：按信封检测。
// 证据经告警触发链落库、诊断时回流；内存缺口信封（status=skipped 无 evidence_id）
// 区分凭据未登记（db_direct_credential_missing）与一般未采集——
// 前者驱动整改清单登记凭据，后者保持通用缺口码。
func postgresHeldLocksCoverage(data *chatContextData) (status, evidenceID, reason, gap string) {
	if data == nil {
		return EvidenceCoverageOptional, "", "postgres held locks evidence not collected", aievidence.GapEvidenceNotCollect
	}
	for _, env := range data.EvidenceItems {
		if env.Type != "postgres_held_locks" {
			continue
		}
		if env.Status == EvidenceStatusOK && env.EvidenceID != "" {
			return EvidenceCoverageOK, env.EvidenceID, "", ""
		}
		if result, ok := env.Payload.(*PostgresHeldLocksEvidenceResult); ok && result != nil {
			if hasLimitation(result.Limitations, aievidence.LimitationDirectCredentialNotConfigured) {
				return EvidenceCoverageOptional, "", result.Reason, aievidence.GapDBDirectCredentialMissing
			}
			return EvidenceCoverageOptional, "", fallbackDiagnosisText(result.Reason, env.Status), aievidence.GapEvidenceNotCollect
		}
		return EvidenceCoverageOptional, "", "postgres held locks evidence " + env.Status, aievidence.GapEvidenceNotCollect
	}
	return EvidenceCoverageOptional, "", "postgres held locks evidence not collected", aievidence.GapEvidenceNotCollect
}

// k8sWorkloadEventsCoverage 评估工作负载事件/rollout 证据覆盖度（change_events K8s 侧切片）。
// 与 held locks 同一可选证据语义：非 ok 不阻断、统一 optional_missing 呈现；
// 缺口码按最可操作原因优先——RBAC 拒绝（配置类，可整改）> 采集失败 > 未采集。
// 采集成功即 ok（含零命中）：窗口内无重启/发布是对变更引入假设的否定回答；
// 事件保留期限制随 payload limitations 表达，由模型在解释时如实呈现。
func k8sWorkloadEventsCoverage(data *chatContextData) (status, evidenceID, reason, gap string) {
	if data == nil {
		return EvidenceCoverageOptional, "", "k8s workload events evidence not collected", aievidence.GapEvidenceNotCollect
	}
	for _, env := range data.EvidenceItems {
		if env.Type != "k8s_workload_events" {
			continue
		}
		if env.Status == EvidenceStatusOK && env.EvidenceID != "" {
			return EvidenceCoverageOK, env.EvidenceID, "", ""
		}
		if result, ok := env.Payload.(*K8sWorkloadEventsResult); ok && result != nil {
			if hasLimitation(result.Limitations, aievidence.GapCCERBACDenied) {
				return EvidenceCoverageOptional, "", fallbackDiagnosisText(result.Reason, env.Status), aievidence.GapCCERBACDenied
			}
			if result.Status == EvidenceStatusError {
				return EvidenceCoverageOptional, "", fallbackDiagnosisText(result.Reason, env.Status), aievidence.GapCollectorFailed
			}
			return EvidenceCoverageOptional, "", fallbackDiagnosisText(result.Reason, env.Status), aievidence.GapEvidenceNotCollect
		}
		return EvidenceCoverageOptional, "", "k8s workload events evidence " + env.Status, aievidence.GapEvidenceNotCollect
	}
	return EvidenceCoverageOptional, "", "k8s workload events evidence not collected", aievidence.GapEvidenceNotCollect
}
