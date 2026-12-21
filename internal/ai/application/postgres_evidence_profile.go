package application

import (
	"strings"

	aievidence "github.com/734965549/aiops/internal/ai/evidence"
	"github.com/734965549/aiops/internal/ai/scenario/pglongtx"
)

const (
	// PostgresLongTransactionProfileV1 是历史答案里保存的 profile 名；评估器现在只产出 v2。
	PostgresLongTransactionProfileV1 = "postgres.long_transaction.v1"
	// PostgresLongTransactionProfileV2 在 v1 基础上新增“应用原因必需”证据组与缺口码
	// （证据完备性 design §6.5）。
	PostgresLongTransactionProfileV2 = "postgres.long_transaction.v2"
)

const (
	EvidenceCoverageOK            = "ok"
	EvidenceCoverageMissing       = "missing"
	EvidenceCoverageFailed        = "failed"
	EvidenceCoveragePartial       = "partial"
	EvidenceCoverageOptional      = "optional_missing"
	EvidenceCoverageContext       = "context_only"
	EvidenceCoverageNotApplicable = "not_applicable"
)

// EvidenceLevelApplicationCause 是 v2 新增的证据级别：只有该组满足，应用侧原因才可能由
// 假设进入推断；它不影响根因分类（分类仍只由 root_classification_required 决定）。
const EvidenceLevelApplicationCause = "application_cause_required"

type EvidenceCoverageItem struct {
	Evidence   string `json:"evidence"`
	Level      string `json:"level"`
	Status     string `json:"status"`
	Purpose    string `json:"purpose"`
	EvidenceID string `json:"evidence_id,omitempty"`
	Reason     string `json:"reason,omitempty"`
	// GapCode 是非 ok 项的结构化缺口码（evidence.Gap*），供跨告警聚合；ok/context_only/not_applicable 项为空。
	GapCode string `json:"gap_code,omitempty"`
	// GapTool 是该缺口可在 Agent 循环内补查的登记只读工具代码
	//（证据完备性 P1-5 计划 v2 缺口→工具映射，事实层直出不由模型转述）；
	// 仅缺口状态（missing/failed/partial/optional_missing）且场景计划声明映射时非空。
	GapTool string `json:"gap_tool,omitempty"`
}

// ApplicationCauseCoverage 汇总“应用原因必需”证据组是否满足：
// 事务结束方式 + 客户端工作负载解析 + （调用链 trace 或应用日志 二选一）。
type ApplicationCauseCoverage struct {
	Satisfied bool     `json:"satisfied"`
	Missing   []string `json:"missing,omitempty"`
}

type EvidenceCoverage struct {
	Profile          string                    `json:"profile"`
	Status           string                    `json:"status"`
	RequiredMissing  []string                  `json:"required_missing,omitempty"`
	Items            []EvidenceCoverageItem    `json:"items"`
	ApplicationCause *ApplicationCauseCoverage `json:"application_cause,omitempty"`
}

// evaluatePostgresLongTransactionProfile 是 design §5.5/§6.5 的场景化覆盖度评估器（v2）。
// 它只评估本轮已送入诊断的证据，不因为可选证据缺失而阻断分类。
func evaluatePostgresLongTransactionProfile(data *chatContextData) *EvidenceCoverage {
	out := &EvidenceCoverage{Profile: PostgresLongTransactionProfileV2, Status: "ok", Items: []EvidenceCoverageItem{}}
	add := func(evidence, level, status, purpose, evidenceID, reason, gap string) {
		if status == EvidenceCoverageOK || status == EvidenceCoverageContext || status == EvidenceCoverageNotApplicable {
			gap = ""
		}
		gapTool := ""
		if gap != "" || status == EvidenceCoverageMissing || status == EvidenceCoverageFailed || status == EvidenceCoveragePartial || status == EvidenceCoverageOptional {
			// P1-5：缺口项附补查工具提示（场景计划 v2 声明的缺口→工具映射）；
			// 无映射时为空——提示是事实层元数据，不由模型转述。
			gapTool = pglongtx.GapToolForCoverageItem(evidence)
		}
		out.Items = append(out.Items, EvidenceCoverageItem{Evidence: evidence, Level: level, Status: status, Purpose: purpose, EvidenceID: evidenceID, Reason: reason, GapCode: gap, GapTool: gapTool})
		if level == "required" && status != EvidenceCoverageOK && status != EvidenceCoverageContext {
			out.RequiredMissing = appendUniqueString(out.RequiredMissing, evidence)
		}
	}

	// 告警/规则目前仍是实时上下文，不是独立证据快照；明确标为 context_only，
	// 避免把未证据化伪装成已留证，同时不重复阻断已落地的分类规则。
	if data != nil && data.Alert != nil {
		add("alert_rule_snapshot", "required", EvidenceCoverageContext, "证明对象、阈值和事件时间；当前为实时告警上下文，告警证据化待 P1 后续补齐", "", "", "")
	} else {
		add("alert_rule_snapshot", "required", EvidenceCoverageMissing, "证明对象、阈值和事件时间", "", "alert context unavailable", aievidence.GapAlertContextUnavailable)
	}

	metric := (*MetricEvidenceResult)(nil)
	postgres := (*PostgresEvidenceResult)(nil)
	if data != nil {
		metric = data.Evidence
		postgres = postgresEvidencePayload(data)
	}
	if metric != nil && metric.Status == EvidenceStatusOK && len(evidenceIDs(metric)) > 0 {
		add("ces_metric_points", "required", EvidenceCoverageOK, "证明指标变化和恢复情况", evidenceIDs(metric)[0], "", "")
	} else {
		status, reason, gap := EvidenceCoverageMissing, "metric evidence unavailable", aievidence.GapMetricEvidenceUnavail
		if metric != nil {
			status, reason = EvidenceCoverageFailed, fallbackDiagnosisText(metric.Reason, metric.Status)
			gap = collectorGapCode(metric.Status, reason)
		}
		add("ces_metric_points", "required", status, "证明指标变化和恢复情况", "", reason, gap)
	}

	resourceID, instanceID := "", ""
	if postgres != nil {
		resourceID, instanceID = postgres.ResourceID, postgres.InstanceID
	}
	if resourceID == "" && data != nil && data.Alert != nil {
		resourceID = data.Alert.ResourceID
	}
	if strings.TrimSpace(resourceID) != "" || strings.TrimSpace(instanceID) != "" {
		add("unique_resource_resolution", "required", EvidenceCoverageOK, "防止分析错实例", "", "", "")
	} else {
		add("unique_resource_resolution", "required", EvidenceCoverageMissing, "防止分析错实例", "", "no_rds_instance", aievidence.GapNoRDSInstance)
	}

	if postgres != nil && postgres.Status == EvidenceStatusOK && postgres.EvidenceID != "" {
		add("postgres_activity", "root_classification_required", EvidenceCoverageOK, "区分 idle / active / wait", postgres.EvidenceID, "", "")
	} else {
		status, reason, gap := EvidenceCoverageMissing, "postgres activity unavailable", aievidence.GapPostgresActivityUnavail
		if postgres != nil {
			status, reason = EvidenceCoverageFailed, fallbackDiagnosisText(postgres.Reason, postgres.Status)
			gap = collectorGapCode(postgres.Status, reason)
		}
		add("postgres_activity", "root_classification_required", status, "区分 idle / active / wait", "", reason, gap)
	}

	if postgres != nil && postgres.LockEvidence != nil && postgres.LockEvidence.Status == EvidenceStatusOK && postgres.LockEvidence.EvidenceID != "" {
		add("postgres_lock", "lock_conclusion_required", EvidenceCoverageOK, "证明 blocked / blocking 关系", postgres.LockEvidence.EvidenceID, "", "")
	} else if postgres != nil && postgres.Status == EvidenceStatusOK && !postgres.LockWaitSignalPresent() {
		// 窗口内没有任何 Lock 等待信号时，锁阻塞证据本来就不适用；
		// 只有出现锁等待却抓不到 blocked/blocking 边，才是真实缺失。
		add("postgres_lock", "lock_conclusion_required", EvidenceCoverageNotApplicable, "证明 blocked / blocking 关系", "", "no lock wait in collected window", "")
	} else {
		add("postgres_lock", "lock_conclusion_required", EvidenceCoverageMissing, "证明 blocked / blocking 关系", "", "no persisted blocked/blocking edge", aievidence.GapLockEdgeMissing)
	}

	dbLogStatus, dbLogEvidenceID, dbLogReason := postgresDBLogCoverage(postgres)
	add("postgres_db_logs", "optional", dbLogStatus, "证明慢 SQL 模式、死锁、连接异常等数据库日志信号", dbLogEvidenceID, dbLogReason, postgresDBLogGapCode(postgres))

	resourceStatus, resourceEvidenceID, resourceReason := resourceSaturationCoverage(data)
	add("resource_saturation_metrics", "optional", resourceStatus, "判断 CPU、内存、连接、IO 是否伴随资源瓶颈", resourceEvidenceID, resourceReason, resourceSaturationGapCode(resourceStatus, resourceReason))

	// 应用原因必需组（v2）：只透明展示与汇总，不改变根因分类；P0 阶段工作负载解析与调用链
	// 尚无采集能力，如实标缺并带缺口码，P1 接入后由对应证据驱动。
	sessionEndStatus, sessionEndEvidenceID, sessionEndReason := postgresSessionEndCoverage(postgres)
	add("session_end", EvidenceLevelApplicationCause, sessionEndStatus, "证明 Top 会话/事务如何结束（按 pid 关联的数据库错误日志）", sessionEndEvidenceID, sessionEndReason, postgresSessionEndGapCode(postgres, sessionEndStatus))
	workloadStatus, workloadEvidenceID, workloadReason, workloadGap := clientWorkloadResolutionCoverage(postgres)
	add("client_workload_resolution", EvidenceLevelApplicationCause, workloadStatus, "把连接来源解析到集群/命名空间/工作负载（基础设施事实，非自报名）", workloadEvidenceID, workloadReason, workloadGap)
	traceStatus, traceEvidenceID, traceReason, traceGap := callChainTraceCoverage(postgres)
	add("call_chain_trace", EvidenceLevelApplicationCause, traceStatus, "证明事务开启时刻该工作负载的入口与下游调用链", traceEvidenceID, traceReason, traceGap)
	appLogStatus, appLogEvidenceID, appLogReason := applicationLogCoverage(postgres)
	add("application_logs", EvidenceLevelApplicationCause, appLogStatus, "回答应用为何未提交/回滚事务、连接中断等应用侧信号", appLogEvidenceID, appLogReason, applicationLogGapCode(postgres, appLogStatus))

	// recent_changes（P1-5 声明补全）：采集链对全部诊断路径按应用维度执行，
	// 覆盖度如实反映采集结果；工作负载维度查询属 P1-6。
	changeStatus, changeEvidenceID, changeReason := recentChangesCoverage(data)
	add("recent_changes", "optional", changeStatus, "告警前 24 小时窗口内的应用变更（变更引入假设的一手证据）", changeEvidenceID, changeReason, recentChangesGapCode(changeStatus))

	// rds_parameters（P1-6）：实例参数真实值是判断会话断开/超时行为的一手证据；
	// 按需补查工具，未采集不阻断，缺口附 gap_tool 提示循环内补查。
	paramStatus, paramEvidenceID, paramReason := rdsParametersCoverage(data)
	add("rds_parameters", "optional", paramStatus, "实例 log_disconnections/超时参数真实值（判断会话断开与超时行为）", paramEvidenceID, paramReason, rdsParametersGapCode(paramStatus))

	// application_metrics（P1-6 L8）：连接池/线程状态是应用侧原因的直接佐证；
	// 按需补查工具，未采集不阻断，缺口附 gap_tool 提示循环内补查。
	appMetricStatus, appMetricEvidenceID, appMetricReason := applicationMetricsCoverage(data)
	add("application_metrics", "optional", appMetricStatus, "连接池/JVM 线程等工作负载级指标（判断应用是否被池/线程打满）", appMetricEvidenceID, appMetricReason, applicationMetricsGapCode(appMetricStatus))

	// metric_periodicity（P1-6 L10）：同指标长窗画像回答是否周期性发生；
	// 确定性链采集（计划驱动），未采集/失败如实呈现。
	periodicityStatus, periodicityEvidenceID, periodicityReason := metricPeriodicityCoverage(data)
	add("metric_periodicity", "optional", periodicityStatus, "同指标 14 天 hourly 画像（判断告警是否周期性发生）", periodicityEvidenceID, periodicityReason, metricPeriodicityGapCode(periodicityStatus))

	// k8s_workload_events（change_events K8s 侧切片）：工作负载重启/崩溃/发布/回滚是
	// 变更引入假设的编排层一手证据；optional 级，未采集/失败如实呈现，RBAC 拒绝带配置类缺口码。
	k8sEventsStatus, k8sEventsEvidenceID, k8sEventsReason, k8sEventsGap := k8sWorkloadEventsCoverage(data)
	add("k8s_workload_events", "optional", k8sEventsStatus, "告警前 24h 内工作负载的 K8s 事件与 rollout 时间线（重启/OOM/发布/回滚）", k8sEventsEvidenceID, k8sEventsReason, k8sEventsGap)

	// postgres_held_locks（P2-2）：告警触发链只读直连采集的实例内持锁/xid/语句统计现场；
	// 由真实证据驱动——功能未启用/未采集/凭据未登记都是 optional_missing，缺口码如实区分。
	heldLocksStatus, heldLocksEvidenceID, heldLocksReason, heldLocksGap := postgresHeldLocksCoverage(data)
	add("postgres_held_locks", "optional", heldLocksStatus, "告警时刻空闲事务持有锁/xid 分配/按账号语句统计（直连固定模板）", heldLocksEvidenceID, heldLocksReason, heldLocksGap)
	out.ApplicationCause = summarizeApplicationCauseCoverage(out.Items)

	if len(out.RequiredMissing) > 0 {
		out.Status = "required_missing"
	} else {
		for _, item := range out.Items {
			if item.Level == "root_classification_required" && item.Status != EvidenceCoverageOK && item.Status != EvidenceCoverageNotApplicable {
				out.Status = "root_evidence_missing"
				break
			}
		}
	}
	return out
}

// postgresDBLogCoverage 评估数据库慢日志/错误日志证据覆盖度。
// db log 是可选证据：采集缺失或失败只降级该条目，不影响 required 判定。
func applicationLogCoverage(postgres *PostgresEvidenceResult) (status, evidenceID, reason string) {
	if postgres == nil || postgres.ApplicationLogEvidence == nil {
		return EvidenceCoverageOptional, "", "application log evidence not collected"
	}
	appLog := postgres.ApplicationLogEvidence
	if appLog.Status == EvidenceStatusOK && appLog.EvidenceID != "" {
		if len(appLog.Entries) > 0 {
			return EvidenceCoverageOK, appLog.EvidenceID, ""
		}
		// 精确候选 0 命中不是可用应用日志事实；保留 evidence_id 供回放查询口径，
		// 但覆盖度按可选缺失展示，避免把“可能 service.name 不匹配”伪装成已覆盖。
		return EvidenceCoverageOptional, appLog.EvidenceID, applicationLogEmptyReason(appLog)
	}
	return EvidenceCoverageOptional, "", fallbackDiagnosisText(appLog.Reason, appLog.Status)
}

func applicationLogEmptyReason(appLog *ApplicationLogEvidenceResult) string {
	if appLog == nil {
		return "application log evidence not collected"
	}
	partial := false
	for _, limitation := range appLog.Limitations {
		if limitation == "some_service_queries_failed" {
			partial = true
			break
		}
	}
	if partial && len(appLog.CollectionErrors) > 0 {
		return "application log query incomplete: " + appLog.CollectionErrors[0]
	}
	candidates := []string{}
	if appLog.Query != nil {
		candidates = appLog.Query.ServiceCandidates
	}
	if len(candidates) == 0 {
		return "no entries for exact service candidates"
	}
	const maxCandidatesInReason = 4
	shown := append([]string(nil), candidates...)
	suffix := ""
	if len(shown) > maxCandidatesInReason {
		shown = shown[:maxCandidatesInReason]
		suffix = " 等"
	}
	return "no entries for exact service candidates: " + strings.Join(shown, "、") + suffix
}

func postgresDBLogCoverage(postgres *PostgresEvidenceResult) (status, evidenceID, reason string) {
	if postgres == nil || postgres.DBLogEvidence == nil {
		return EvidenceCoverageOptional, "", "postgres db log evidence not collected"
	}
	dbLog := postgres.DBLogEvidence
	if dbLog.Status == EvidenceStatusOK && dbLog.EvidenceID != "" {
		return EvidenceCoverageOK, dbLog.EvidenceID, ""
	}
	return EvidenceCoverageOptional, "", fallbackDiagnosisText(dbLog.Reason, dbLog.Status)
}
