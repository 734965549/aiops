package application

import "strings"

const PostgresLongTransactionProfileV1 = "postgres.long_transaction.v1"

const (
	EvidenceCoverageOK            = "ok"
	EvidenceCoverageMissing       = "missing"
	EvidenceCoverageFailed        = "failed"
	EvidenceCoveragePartial       = "partial"
	EvidenceCoverageOptional      = "optional_missing"
	EvidenceCoverageContext       = "context_only"
	EvidenceCoverageNotApplicable = "not_applicable"
)

type EvidenceCoverageItem struct {
	Evidence   string `json:"evidence"`
	Level      string `json:"level"`
	Status     string `json:"status"`
	Purpose    string `json:"purpose"`
	EvidenceID string `json:"evidence_id,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

type EvidenceCoverage struct {
	Profile         string                 `json:"profile"`
	Status          string                 `json:"status"`
	RequiredMissing []string               `json:"required_missing,omitempty"`
	Items           []EvidenceCoverageItem `json:"items"`
}

// evaluatePostgresLongTransactionProfile 是 design §5.5 的场景化覆盖度评估器。
// 它只评估本轮已送入诊断的证据，不因为可选证据缺失而阻断分类。
func evaluatePostgresLongTransactionProfile(data *chatContextData) *EvidenceCoverage {
	out := &EvidenceCoverage{Profile: PostgresLongTransactionProfileV1, Status: "ok", Items: []EvidenceCoverageItem{}}
	add := func(evidence, level, status, purpose, evidenceID, reason string) {
		item := EvidenceCoverageItem{Evidence: evidence, Level: level, Status: status, Purpose: purpose, EvidenceID: evidenceID, Reason: reason}
		out.Items = append(out.Items, item)
		if level == "required" && status != EvidenceCoverageOK && status != EvidenceCoverageContext {
			out.RequiredMissing = appendUniqueString(out.RequiredMissing, evidence)
		}
	}

	// 告警/规则目前仍是实时上下文，不是独立证据快照；明确标为 context_only，
	// 避免把未证据化伪装成已留证，同时不重复阻断已落地的分类规则。
	if data != nil && data.Alert != nil {
		add("alert_rule_snapshot", "required", EvidenceCoverageContext, "证明对象、阈值和事件时间；当前为实时告警上下文，告警证据化待 P1 后续补齐", "", "")
	} else {
		add("alert_rule_snapshot", "required", EvidenceCoverageMissing, "证明对象、阈值和事件时间", "", "alert context unavailable")
	}

	metric := (*MetricEvidenceResult)(nil)
	postgres := (*PostgresEvidenceResult)(nil)
	if data != nil {
		metric = data.Evidence
		postgres = postgresEvidencePayload(data)
	}
	if metric != nil && metric.Status == EvidenceStatusOK && len(evidenceIDs(metric)) > 0 {
		add("ces_metric_points", "required", EvidenceCoverageOK, "证明指标变化和恢复情况", evidenceIDs(metric)[0], "")
	} else {
		status, reason := EvidenceCoverageMissing, "metric evidence unavailable"
		if metric != nil {
			status, reason = EvidenceCoverageFailed, fallbackDiagnosisText(metric.Reason, metric.Status)
		}
		add("ces_metric_points", "required", status, "证明指标变化和恢复情况", "", reason)
	}

	resourceID, instanceID := "", ""
	if postgres != nil {
		resourceID, instanceID = postgres.ResourceID, postgres.InstanceID
	}
	if resourceID == "" && data != nil && data.Alert != nil {
		resourceID = data.Alert.ResourceID
	}
	if strings.TrimSpace(resourceID) != "" || strings.TrimSpace(instanceID) != "" {
		add("unique_resource_resolution", "required", EvidenceCoverageOK, "防止分析错实例", "", "")
	} else {
		add("unique_resource_resolution", "required", EvidenceCoverageMissing, "防止分析错实例", "", "no_rds_instance")
	}

	if postgres != nil && postgres.Status == EvidenceStatusOK && postgres.EvidenceID != "" {
		add("postgres_activity", "root_classification_required", EvidenceCoverageOK, "区分 idle / active / wait", postgres.EvidenceID, "")
	} else {
		status, reason := EvidenceCoverageMissing, "postgres activity unavailable"
		if postgres != nil {
			status, reason = EvidenceCoverageFailed, fallbackDiagnosisText(postgres.Reason, postgres.Status)
		}
		add("postgres_activity", "root_classification_required", status, "区分 idle / active / wait", "", reason)
	}

	if postgres != nil && postgres.LockEvidence != nil && postgres.LockEvidence.Status == EvidenceStatusOK && postgres.LockEvidence.EvidenceID != "" {
		add("postgres_lock", "lock_conclusion_required", EvidenceCoverageOK, "证明 blocked / blocking 关系", postgres.LockEvidence.EvidenceID, "")
	} else if postgres != nil && postgres.Status == EvidenceStatusOK && !postgres.LockWaitSignalPresent() {
		// 窗口内没有任何 Lock 等待信号时，锁阻塞证据本来就不适用；
		// 只有出现锁等待却抓不到 blocked/blocking 边，才是真实缺失。
		add("postgres_lock", "lock_conclusion_required", EvidenceCoverageNotApplicable, "证明 blocked / blocking 关系", "", "no lock wait in collected window")
	} else {
		reason := "no persisted blocked/blocking edge"
		add("postgres_lock", "lock_conclusion_required", EvidenceCoverageMissing, "证明 blocked / blocking 关系", "", reason)
	}

	dbLogStatus, dbLogEvidenceID, dbLogReason := postgresDBLogCoverage(postgres)
	add("postgres_db_logs", "optional", dbLogStatus, "证明慢 SQL 模式、死锁、连接异常等数据库日志信号", dbLogEvidenceID, dbLogReason)

	resourceStatus, resourceEvidenceID, resourceReason := resourceSaturationCoverage(data)
	add("resource_saturation_metrics", "optional", resourceStatus, "判断 CPU、内存、连接、IO 是否伴随资源瓶颈", resourceEvidenceID, resourceReason)
	sessionEndStatus, sessionEndEvidenceID, sessionEndReason := postgresSessionEndCoverage(postgres)
	add("session_end", "optional", sessionEndStatus, "证明 Top 会话/事务如何结束（按 pid 关联的数据库错误日志）", sessionEndEvidenceID, sessionEndReason)
	appLogStatus, appLogEvidenceID, appLogReason := applicationLogCoverage(postgres)
	add("application_logs", "optional", appLogStatus, "回答应用为何未提交/回滚事务、连接中断等应用侧信号", appLogEvidenceID, appLogReason)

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
