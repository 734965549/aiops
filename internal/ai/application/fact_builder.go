package application

import (
	"fmt"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/ai/engine"
)

// 通用 Fact Builder（P0-3，design §5.3）：事实由平台按证据类型和固定模板
// 确定性生成，不依赖模型表达。同一证据快照重复分析必须产生相同事实，
// 因此模板不引入随机顺序（不迭代无序 map）与请求时间。

// evidenceTZLabel 输出 "GMT+8" 风格时区标签；loc 为空按 UTC。
func evidenceTZLabel(loc *time.Location, ts int64) string {
	if loc == nil {
		loc = time.UTC
	}
	if ts <= 0 {
		ts = time.Now().Unix()
	}
	_, zone := time.Unix(ts, 0).In(loc).Zone()
	sign := "+"
	if zone < 0 {
		sign = "-"
		zone = -zone
	}
	hours := zone / 3600
	if zone%3600 == 0 {
		return fmt.Sprintf("GMT%s%d", sign, hours)
	}
	return fmt.Sprintf("GMT%s%d:%02d", sign, hours, (zone%3600)/60)
}

// buildAlertFacts 告警快照事实。批次 W1f 起告警读取证据化（ai.alert_snapshot.v1）：
// evidenceID 非空时事实携带证据锚点（pointer /alert 指向快照内告警对象）；
// 证据化未装配或落库失败时 evidenceID 为空，事实退化为无锚点（pre-W1f 语义）。
func buildAlertFacts(alert *AlertContext, loc *time.Location, evidenceID string) []ChatDiagnosisFact {
	if alert == nil {
		return nil
	}
	facts := []ChatDiagnosisFact{}
	parts := []string{fmt.Sprintf("告警「%s」级别 %s，状态 %s",
		fallbackDiagnosisText(alert.Name, "未命名"),
		fallbackDiagnosisText(alert.Severity, "未知"),
		fallbackDiagnosisText(alert.Status, "未知"))}
	if alert.FirstSeenAt > 0 {
		parts = append(parts, "首次发生 "+EvidenceLocalTime(alert.FirstSeenAt, loc)+"（"+evidenceTZLabel(loc, alert.FirstSeenAt)+"）")
	}
	if alert.LastSeenAt > 0 && alert.LastSeenAt != alert.FirstSeenAt {
		parts = append(parts, "最近发生 "+EvidenceLocalTime(alert.LastSeenAt, loc))
	}
	if alert.OccurrenceCount > 1 {
		parts = append(parts, fmt.Sprintf("累计发生 %d 次", alert.OccurrenceCount))
	}
	if alert.RecoveredAt > 0 {
		parts = append(parts, "恢复于 "+EvidenceLocalTime(alert.RecoveredAt, loc))
	}
	anchor := func(fact ChatDiagnosisFact) ChatDiagnosisFact {
		if evidenceID != "" {
			fact.EvidenceID = evidenceID
			fact.Pointer = "/alert"
		}
		return fact
	}
	facts = append(facts, anchor(ChatDiagnosisFact{Statement: strings.Join(parts, "，")}))
	if alert.RuleName != "" {
		facts = append(facts, anchor(ChatDiagnosisFact{
			Statement: "触发规则「" + alert.RuleName + "」；规则阈值口径以指标证据中的阈值/操作符为准",
		}))
	}
	if alert.ApplicationName != "" || alert.ResourceName != "" {
		facts = append(facts, anchor(ChatDiagnosisFact{Statement: fmt.Sprintf("告警对象为应用 %s / 资源 %s（%s）",
			fallbackDiagnosisText(alert.ApplicationName, "未关联"),
			fallbackDiagnosisText(alert.ResourceName, "未关联"),
			fallbackDiagnosisText(alert.ResourceType, "类型未知"))}))
	}
	return facts
}

// buildMetricFacts 通用指标事实（design §5.3  canonical 形式）：
// 有阈值时给出"超过/未超过规则阈值"的确定性比较与峰值时刻；
// 无阈值时退化为统计摘要。替代旧 buildMetricDiagnosisFacts。
func buildMetricFacts(evidence *MetricEvidenceResult) []ChatDiagnosisFact {
	if evidence == nil || evidence.Status != EvidenceStatusOK {
		return []ChatDiagnosisFact{}
	}
	loc := EvidenceLocation(evidence.Timezone)
	facts := make([]ChatDiagnosisFact, 0, len(evidence.Metrics))
	metricIndexByEvidence := map[string]int{}
	for _, metric := range evidence.Metrics {
		if len(metric.Points) == 0 && metric.First == nil && metric.Peak == nil && metric.Last == nil {
			// 查询成功但无样本的序列不构成可陈述事实；裁剪后的视图虽无 points，
			// 仍保留 first/peak/last 统计，因此不会被这里误跳过。
			continue
		}
		evidenceID := metricFactEvidenceID(metric, evidence)
		// pointer 必须指向实际持久化快照内的位置。伴随资源等聚合视图会把多个
		// 独立快照的序列合并展示；同一 evidence_id 的第 N 条序列才是 /metrics/N。
		metricIndex := metricIndexByEvidence[evidenceID]
		metricIndexByEvidence[evidenceID]++
		facts = append(facts, ChatDiagnosisFact{
			Statement:  metricFactStatement(metric, evidence, loc),
			EvidenceID: evidenceID,
			Pointer:    fmt.Sprintf("/metrics/%d", metricIndex),
		})
	}
	return facts
}

// metricFactEvidenceID 优先逐指标证据 ID（Agent Loop 逐指标采集），
// 缺失时回退结果级 ID，保证 pointer 始终能跳到实际快照。
func metricFactEvidenceID(metric MetricEvidence, evidence *MetricEvidenceResult) string {
	if id := strings.TrimSpace(metric.EvidenceID); id != "" {
		return id
	}
	return evidence.EvidenceID
}

func metricFactStatement(metric MetricEvidence, evidence *MetricEvidenceResult, loc *time.Location) string {
	unit := metric.Unit
	if metric.Threshold != nil && metric.Operator != "" && metric.Peak != nil {
		return metricThresholdFactStatement(metric, evidence, loc, unit)
	}
	unitText := displayEvidenceUnit(unit)
	parts := []string{fmt.Sprintf("指标 %s：first=%s%s，peak=%s%s，last=%s%s",
		metric.Metric,
		formatDiagnosisFloat(metric.First), unitText,
		formatDiagnosisFloat(metric.Peak), unitText,
		formatDiagnosisFloat(metric.Last), unitText)}
	if metric.PeakAtLocal != "" {
		parts = append(parts, "峰值时刻 "+metric.PeakAtLocal+"（"+evidenceTZLabel(loc, valueOrZero(metric.PeakAt))+"）")
	}
	parts = append(parts, fmt.Sprintf("快照保留点 %d", len(metric.Points)))
	return strings.Join(parts, "，")
}

// metricThresholdFactStatement 阈值比较事实：时间 + 峰值 + 阈值方向 + 越限规模。
// 措辞只陈述可判定内容；破限统计是 period 粒度推算，不等同原始采样窗口。
// 高水位规则的峰值可代表越限极值；低水位/等值规则的峰值不是越限极值，
// 因此后者只陈述“窗口内出现/未出现满足条件的点”，不把峰值误写成破限值。
func metricThresholdFactStatement(metric MetricEvidence, evidence *MetricEvidenceResult, loc *time.Location, unit string) string {
	tz := evidenceTZLabel(loc, valueOrZero(metric.PeakAt))
	peak := formatDiagnosisFloat(metric.Peak)
	threshold := formatDiagnosisFloat(metric.Threshold)
	unitText := displayEvidenceUnit(unit)
	operator := strings.TrimSpace(metric.Operator)
	if !supportedThresholdOperator(operator) {
		// isBreachValue 对未识别 operator 恒返回 false；把这种情况写成“未出现越限”
		// 会把平台不支持误判成阴性证据。保留阈值/统计上下文，但明确未做比较。
		return fmt.Sprintf("指标 %s 规则阈值 %s%s（%s）未纳入平台确定性比较；first=%s%s，peak=%s%s，last=%s%s",
			metric.Metric, threshold, unitText, operator,
			formatDiagnosisFloat(metric.First), unitText,
			formatDiagnosisFloat(metric.Peak), unitText,
			formatDiagnosisFloat(metric.Last), unitText)
	}
	breachPhrase, peakIsBreachExtreme := thresholdBreachPhrase(operator)
	timePart := ""
	if peakIsBreachExtreme && metric.PeakAtLocal != "" {
		timePart = metric.PeakAtLocal + "（" + tz + "），"
	}
	if metric.BreachPoints > 0 {
		first := ""
		if peakIsBreachExtreme {
			first = fmt.Sprintf("%s指标 %s 峰值 %s%s，%s %s%s（%s）",
				timePart, metric.Metric, peak, unitText, breachPhrase, threshold, unitText, operator)
		} else {
			first = fmt.Sprintf("指标 %s 窗口内出现%s %s%s（%s）的点",
				metric.Metric, breachPhrase, threshold, unitText, operator)
		}
		parts := []string{first}
		breach := fmt.Sprintf("破限点 %d", metric.BreachPoints)
		if metric.BreachFirstAtLocal != "" {
			breach += "，首个越限 " + metric.BreachFirstAtLocal
		}
		if metric.BreachDays > 1 {
			breach += fmt.Sprintf("，跨 %d 个自然日", metric.BreachDays)
		}
		if metric.BreachTopHours != "" {
			breach += "，越限集中于 " + metric.BreachTopHours
		}
		parts = append(parts, breach)
		if metric.Last != nil {
			parts = append(parts, "窗口末值 "+formatDiagnosisFloat(metric.Last)+unitText)
		}
		return strings.Join(parts, "；")
	}
	if peakIsBreachExtreme {
		return fmt.Sprintf("%s指标 %s 峰值 %s%s，%s %s%s（%s）；窗口末值 %s%s",
			timePart, metric.Metric, peak, unitText, thresholdNoBreachPhrase(operator), threshold, unitText, operator,
			formatDiagnosisFloat(metric.Last), unitText)
	}
	return fmt.Sprintf("指标 %s 窗口内未出现%s %s%s（%s）的点；窗口末值 %s%s",
		metric.Metric, breachPhrase, threshold, unitText, operator,
		formatDiagnosisFloat(metric.Last), unitText)
}

func supportedThresholdOperator(operator string) bool {
	switch operator {
	case ">", ">=", "<", "<=", "=", "==", "!=":
		return true
	default:
		return false
	}
}

func thresholdBreachPhrase(operator string) (string, bool) {
	switch operator {
	case ">":
		return "超过规则阈值", true
	case ">=":
		return "达到或超过规则阈值", true
	case "<":
		return "低于规则阈值", false
	case "<=":
		return "低于或等于规则阈值", false
	case "=", "==":
		return "等于规则阈值", false
	case "!=":
		return "不等于规则阈值", false
	default:
		return "满足规则阈值条件", false
	}
}

func thresholdNoBreachPhrase(operator string) string {
	if operator == ">=" {
		return "未达到或超过规则阈值"
	}
	return "未超过规则阈值"
}

func displayEvidenceUnit(unit string) string {
	switch {
	case strings.EqualFold(strings.TrimSpace(unit), "percent") || strings.TrimSpace(unit) == "%":
		return "%"
	case strings.EqualFold(strings.TrimSpace(unit), "count"):
		return " 个"
	case strings.TrimSpace(unit) == "":
		return ""
	default:
		return " " + strings.TrimSpace(unit)
	}
}

func valueOrZero(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}

// buildPlatformFacts 汇总各证据类型的平台事实：告警快照 + 指标 + PostgreSQL 现场。
// 顺序固定（告警 -> 指标 -> 会话 -> Top SQL），保证同一快照重复分析事实一致。
// evidenceTimezoneOf 选择事实展示时区：优先指标证据的统计时区，缺失时回退
// 本轮服务配置的业务时区（app.timezone），避免无指标证据时告警时间退化为 GMT+0。
func evidenceTimezoneOf(data *chatContextData) string {
	if data == nil {
		return ""
	}
	if data.Evidence != nil && strings.TrimSpace(data.Evidence.Timezone) != "" {
		return data.Evidence.Timezone
	}
	if data.ResourceEvidence != nil && strings.TrimSpace(data.ResourceEvidence.Timezone) != "" {
		return data.ResourceEvidence.Timezone
	}
	return data.Timezone
}

func buildPlatformFacts(data *chatContextData) []ChatDiagnosisFact {
	if data == nil {
		return []ChatDiagnosisFact{}
	}
	loc := EvidenceLocation(evidenceTimezoneOf(data))
	facts := buildAlertFacts(data.Alert, loc, alertSnapshotEvidenceID(data))
	facts = append(facts, buildMetricFacts(data.Evidence)...)
	facts = append(facts, buildMetricFacts(data.ResourceEvidence)...)
	facts = append(facts, buildReleaseHealthFacts(data, loc)...)
	return facts
}

// buildScenarioEngineDiagnosis 用已迁移场景包的确定性事实/分类组装诊断。
// pglongtx 仍保留覆盖度、推断与假设较完整的专用旧装配；generic 的场景事实
// 比通用平台事实薄，暂不替换。其余专项场景（hostsat/rdsconn/elb/evs/dms/dcs）在此接入，
// analyze-alert 与 chat 降级兜底共用同一场景推导。
func buildScenarioEngineDiagnosis(data *chatContextData) *ChatDiagnosis {
	if data == nil || data.Alert == nil {
		return nil
	}
	subject := diagnosisSubjectFromAlert(data.Alert)
	scenario := engine.SelectScenario(subject)
	if scenario == nil {
		return nil
	}
	switch scenario.Code() {
	case "generic", "pglongtx":
		return nil
	}
	items := engineEvidenceFromContext(data)
	if len(items) == 0 {
		return nil
	}
	facts := scenario.DeriveFacts(items)
	rootCause := scenario.Classify(facts, items)
	// 场景一旦匹配，诊断附件就应由场景语义承载：即便本轮未确认饱和/连接越限，
	// 也不能退化成“暂无平台确定性诊断规则”的 generic 文案；缺失证据链同样
	// 依赖场景装配显式呈现。事实为空时告警快照事实仍会在下方补齐。
	diagnosis := diagnosisFromEngineOutput(facts, rootCause, scenario.Code())
	// 告警身份/状态/发生时间是所有场景共同的基础事实；专项场景只负责
	// 指标与会话证据，不应重复实现告警快照事实。
	loc := EvidenceLocation(evidenceTimezoneOf(data))
	baseFacts := append(buildAlertFacts(data.Alert, loc, alertSnapshotEvidenceID(data)), buildGenericResourceHealthFacts(data)...)
	baseFacts = append(baseFacts, buildReleaseHealthFacts(data, loc)...)
	diagnosis.Facts = append(baseFacts, diagnosis.Facts...)
	diagnosis.platformRecommendations = scenario.Recommendations(facts, rootCause, items)
	fillHostsatShapingState(diagnosis, data)
	fillRDSConnShapingState(diagnosis, data)
	fillELBShapingState(diagnosis, data)
	fillEVSShapingState(diagnosis, data)
	fillDMSShapingState(diagnosis, data)
	fillDCSShapingState(diagnosis, data)
	fillRDSInstShapingState(diagnosis, data)
	fillECSProcShapingState(diagnosis, data)
	fillOBSShapingState(diagnosis, data)
	return diagnosis
}

// buildDiagnosis 通用诊断组装入口（P0-3）：
//   - postgres 长事务场景沿用专用分类（confirmed/suspected/undetermined + 假设）；
//   - 其余场景只要有平台事实，即产出 facts + undetermined 根因占位的诊断，
//     事实不再依赖模型表达；根因分类留待场景诊断规则扩展。
//   - 完全没有可用证据时返回 nil，保持既无事实可陈述的语义。
func buildDiagnosis(data *chatContextData) *ChatDiagnosis {
	if data == nil {
		return nil
	}
	var diagnosis *ChatDiagnosis
	if isPostgresLongTransactionAlert(data.Alert) || hasPostgresLongTransactionMetric(data.Evidence) {
		diagnosis = buildPostgresDiagnosis(data)
		if diagnosis != nil {
			diagnosis.Facts = append(diagnosis.Facts, buildGenericResourceHealthFacts(data)...)
			diagnosis.Facts = append(diagnosis.Facts, buildReleaseHealthFacts(data, EvidenceLocation(evidenceTimezoneOf(data)))...)
		}
	} else if scenarioDiagnosis := buildScenarioEngineDiagnosis(data); scenarioDiagnosis != nil {
		diagnosis = scenarioDiagnosis
	} else {
		facts := append(buildPlatformFacts(data), buildGenericResourceHealthFacts(data)...)
		if len(facts) == 0 {
			return nil
		}
		diagnosis = &ChatDiagnosis{
			Facts:      facts,
			Hypotheses: []ChatHypothesis{},
			RootCause: ChatRootCause{
				Status:      "undetermined",
				Code:        "undetermined",
				Statement:   "根因未定：该场景暂无平台确定性诊断规则，回答中的推断请对照上述事实核验",
				EvidenceIDs: []string{},
			},
			MissingEvidence: []string{},
			scenario:        DiagnosisScenarioGeneric,
		}
	}
	applyUserSkippedLogsDiagnosis(diagnosis, data)
	return diagnosis
}

// alertSnapshotEvidenceID 提取告警快照证据 ID（批次 W1f）；未证据化返回空串。
func alertSnapshotEvidenceID(data *chatContextData) string {
	if data == nil || data.AlertSnapshot == nil {
		return ""
	}
	return data.AlertSnapshot.EvidenceID
}
