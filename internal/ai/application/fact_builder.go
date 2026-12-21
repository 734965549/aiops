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
	parts := []string{fmt.Sprintf("指标 %s：first=%s%s，peak=%s%s，last=%s%s",
		metric.Metric,
		formatDiagnosisFloat(metric.First), unit,
		formatDiagnosisFloat(metric.Peak), unit,
		formatDiagnosisFloat(metric.Last), unit)}
	if metric.PeakAtLocal != "" {
		parts = append(parts, "峰值时刻 "+metric.PeakAtLocal+"（"+evidenceTZLabel(loc, valueOrZero(metric.PeakAt))+"）")
	}
	parts = append(parts, fmt.Sprintf("快照保留点 %d", len(metric.Points)))
	return strings.Join(parts, "，")
}

// metricThresholdFactStatement 阈值比较事实：时间 + 峰值 + 超过/未超过 + 越限规模。
// 措辞只陈述可判定内容；破限统计是 period 粒度推算，不等同原始采样窗口。
func metricThresholdFactStatement(metric MetricEvidence, evidence *MetricEvidenceResult, loc *time.Location, unit string) string {
	tz := evidenceTZLabel(loc, valueOrZero(metric.PeakAt))
	peak := formatDiagnosisFloat(metric.Peak)
	threshold := formatDiagnosisFloat(metric.Threshold)
	timePart := ""
	if metric.PeakAtLocal != "" {
		timePart = metric.PeakAtLocal + "（" + tz + "），"
	}
	if metric.BreachPoints > 0 {
		parts := []string{fmt.Sprintf("%s指标 %s 峰值 %s%s，超过规则阈值 %s%s（%s）",
			timePart, metric.Metric, peak, unit, threshold, unit, metric.Operator)}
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
			parts = append(parts, "窗口末值 "+formatDiagnosisFloat(metric.Last)+unit)
		}
		return strings.Join(parts, "；")
	}
	return fmt.Sprintf("%s指标 %s 峰值 %s%s，未超过规则阈值 %s%s（%s）；窗口末值 %s%s",
		timePart, metric.Metric, peak, unit, threshold, unit, metric.Operator,
		formatDiagnosisFloat(metric.Last), unit)
}

func valueOrZero(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}

// buildPlatformFacts 汇总各证据类型的平台事实：告警快照 + 指标 + PostgreSQL 现场。
// 顺序固定（告警 -> 指标 -> 会话 -> Top SQL），保证同一快照重复分析事实一致。
func buildPlatformFacts(data *chatContextData) []ChatDiagnosisFact {
	if data == nil {
		return []ChatDiagnosisFact{}
	}
	loc := EvidenceLocation("")
	if data.Evidence != nil {
		loc = EvidenceLocation(data.Evidence.Timezone)
	}
	facts := buildAlertFacts(data.Alert, loc, alertSnapshotEvidenceID(data))
	facts = append(facts, buildMetricFacts(data.Evidence)...)
	facts = append(facts, buildMetricFacts(data.ResourceEvidence)...)
	return facts
}

// buildScenarioEngineDiagnosis 用已迁移场景包的确定性事实/分类组装诊断。
// pglongtx 仍保留覆盖度、推断与假设较完整的专用旧装配；generic 的场景事实
// 比通用平台事实薄，暂不替换。其余专项场景（hostsat/rdsconn）在此接入，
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
	if len(facts) == 0 && rootCause == nil {
		return nil
	}
	diagnosis := diagnosisFromEngineOutput(facts, rootCause, scenario.Code())
	// 告警身份/状态/发生时间是所有场景共同的基础事实；专项场景只负责
	// 指标与会话证据，不应重复实现告警快照事实。
	loc := EvidenceLocation("")
	if data.Evidence != nil {
		loc = EvidenceLocation(data.Evidence.Timezone)
	}
	diagnosis.Facts = append(buildAlertFacts(data.Alert, loc, alertSnapshotEvidenceID(data)), diagnosis.Facts...)
	diagnosis.platformRecommendations = scenario.Recommendations(facts, rootCause, items)
	fillHostsatShapingState(diagnosis, data)
	fillRDSConnShapingState(diagnosis, data)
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
	if isPostgresLongTransactionAlert(data.Alert) || hasPostgresLongTransactionMetric(data.Evidence) {
		return buildPostgresDiagnosis(data)
	}
	if diagnosis := buildScenarioEngineDiagnosis(data); diagnosis != nil {
		return diagnosis
	}
	facts := buildPlatformFacts(data)
	if len(facts) == 0 {
		return nil
	}
	return &ChatDiagnosis{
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

// alertSnapshotEvidenceID 提取告警快照证据 ID（批次 W1f）；未证据化返回空串。
func alertSnapshotEvidenceID(data *chatContextData) string {
	if data == nil || data.AlertSnapshot == nil {
		return ""
	}
	return data.AlertSnapshot.EvidenceID
}
