package elb

import (
	"fmt"
	"sort"
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

// ELB 事实推导：主指标只陈述告警窗口内测量值与规则条件命中情况；
// 事件型健康检查指标没有样本点时只陈述告警事件存在，不臆造曲线；
// 伴随指标只陈述测量峰值/最新值与时刻，不臆造阈值。

func metricPayload(payload any) *evidence.MetricEvidenceResult {
	switch typed := payload.(type) {
	case *evidence.MetricEvidenceResult:
		if typed != nil && typed.Status == evidence.EvidenceStatusOK {
			return typed
		}
	case evidence.MetricEvidenceResult:
		if typed.Status == evidence.EvidenceStatusOK {
			return &typed
		}
	}
	return nil
}

func (s *Scenario) DeriveFacts(items []engine.Evidence) []engine.Fact {
	facts := make([]engine.Fact, 0, 12)
	companions := make([]engine.Fact, 0, len(companionOrder))
	seen := map[string]struct{}{}
	for _, item := range items {
		if item.Status != "ok" {
			continue
		}
		if item.Type == "elb_backend_health" {
			if summary, _ := healthBackendSummary([]engine.Evidence{item}); summary != "" {
				facts = append(facts, engine.Fact{
					Kind:        "elb_backend_health",
					Statement:   summary,
					EvidenceIDs: evidenceIDs(item.EvidenceID),
				})
			}
			continue
		}
		result := metricPayload(item.Payload)
		if result == nil {
			continue
		}
		for i := range result.Metrics {
			series := &result.Metrics[i]
			key := seriesDedupeKey(item.Purpose, result, series, i)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			evidenceID := firstEvidenceID(series, result, item)
			pointer := fmt.Sprintf("/metrics/%d", i)
			switch item.Purpose {
			case "metric_periodicity":
				facts = append(facts, periodicityFact(series, evidenceID, pointer))
				continue
			case "resource_saturation":
				if fact, ok := companionFact(series, evidenceID, pointer); ok {
					companions = append(companions, fact)
				}
				continue
			}
			facts = append(facts, primaryMetricFacts(series, evidenceID, pointer)...)
		}
	}
	facts = append(facts, orderCompanionFacts(companions, 8)...)
	return facts
}

func primaryMetricFacts(series *evidence.MetricEvidence, evidenceID, pointer string) []engine.Fact {
	if isEventHealthMetric(series.Metric) {
		facts := []engine.Fact{eventHealthFact(series, evidenceID, pointer)}
		if fact, ok := alertMetricPatternFact(series, evidenceID, pointer); ok {
			facts = append(facts, fact)
		}
		return facts
	}
	if !hasMetricSamples(series) {
		return []engine.Fact{{
			Kind:        "elb_alert_metric_observation",
			Statement:   fmt.Sprintf("指标 %s 窗口内未返回可查询样本点；平台不臆造峰值或规则条件命中情况", series.Metric),
			EvidenceIDs: evidenceIDs(evidenceID),
			Pointer:     pointer,
		}}
	}
	facts := make([]engine.Fact, 0, 2)
	if fact, ok := alertMetricBreachFact(series, evidenceID, pointer); ok {
		facts = append(facts, fact)
	} else {
		facts = append(facts, alertMetricObservationFact(series, evidenceID, pointer))
	}
	if fact, ok := alertMetricPatternFact(series, evidenceID, pointer); ok {
		facts = append(facts, fact)
	}
	return facts
}

func eventHealthFact(series *evidence.MetricEvidence, evidenceID, pointer string) engine.Fact {
	lower := strings.ToLower(strings.TrimSpace(series.Metric))
	meaning := "ELB 健康检查事件"
	switch lower {
	case "healthcheckunhealthy":
		meaning = "ELB 健康检查异常告警"
	case "healthcheckrecovery":
		meaning = "ELB 健康检查恢复正常告警"
	}
	parts := []string{fmt.Sprintf("告警主指标 %s 为 CES 事件型健康检查指标（%s）", series.Metric, meaning)}
	if series.Threshold != nil && strings.TrimSpace(series.Operator) != "" {
		parts = append(parts, fmt.Sprintf("告警规则条件为 %s %g%s", strings.TrimSpace(series.Operator), *series.Threshold, displayUnit(series.Unit)))
	}
	if hasMetricSamples(series) {
		parts = append(parts, fmt.Sprintf("窗口内测得峰值 %s、末值 %s",
			formatOptionalMetricValue(series.Peak, series.Unit), formatOptionalMetricValue(series.Last, series.Unit)))
	} else {
		parts = append(parts, "窗口内未返回可查询样本点；告警事件由告警规则触发确认，平台不臆造计数曲线或持续时长")
	}
	parts = append(parts, "事件本身不证明具体驱动因（后端进程、端口监听、安全组/网络、健康检查配置或节点故障仍需后端证据确认）")
	return engine.Fact{
		Kind:        "elb_health_event_observation",
		Statement:   strings.Join(parts, "；"),
		EvidenceIDs: evidenceIDs(evidenceID),
		Pointer:     pointer,
	}
}

func alertMetricBreachFact(series *evidence.MetricEvidence, evidenceID, pointer string) (engine.Fact, bool) {
	hit, direction := ruleConditionHit(series)
	if !hit {
		return engine.Fact{}, false
	}
	unit := displayUnit(series.Unit)
	parts := []string{}
	if direction == "high" && series.Peak != nil && series.Threshold != nil {
		parts = append(parts, fmt.Sprintf("指标 %s 峰值 %g%s %s %g%s",
			series.Metric, *series.Peak, unit, highThresholdPhrase(series.Operator), *series.Threshold, unit))
		if series.PeakAtLocal != "" {
			parts = append(parts, "峰值时刻 "+series.PeakAtLocal)
		}
		if series.Last != nil {
			parts = append(parts, fmt.Sprintf("最新值 %g%s", *series.Last, unit))
		}
	} else {
		parts = append(parts, fmt.Sprintf("指标 %s 规则条件 %s %g%s 在窗口内命中 %d 个采样点",
			series.Metric, strings.TrimSpace(series.Operator), *series.Threshold, unit, series.BreachPoints))
		if series.BreachFirstAtLocal != "" {
			parts = append(parts, "首个命中 "+series.BreachFirstAtLocal)
		}
		if series.Last != nil {
			parts = append(parts, fmt.Sprintf("窗口末值 %g%s", *series.Last, unit))
		}
	}
	if series.BreachPoints > 0 {
		parts = append(parts, fmt.Sprintf("命中点 %d", series.BreachPoints))
	}
	if series.BreachDays > 1 {
		parts = append(parts, fmt.Sprintf("跨 %d 个自然日", series.BreachDays))
	}
	if series.BreachTopHours != "" {
		parts = append(parts, "命中集中时段 "+series.BreachTopHours)
	}
	return engine.Fact{
		Kind:        "elb_alert_metric_breach",
		Statement:   strings.Join(parts, "；"),
		EvidenceIDs: evidenceIDs(evidenceID),
		Pointer:     pointer,
	}, true
}

func alertMetricObservationFact(series *evidence.MetricEvidence, evidenceID, pointer string) engine.Fact {
	statement := fmt.Sprintf("指标 %s：first=%s，peak=%s，last=%s；未确认窗口内触发规则阈值条件",
		series.Metric, formatOptionalMetricValue(series.First, series.Unit),
		formatOptionalMetricValue(series.Peak, series.Unit), formatOptionalMetricValue(series.Last, series.Unit))
	if series.PeakAtLocal != "" && series.Peak != nil {
		statement += "；峰值时刻 " + series.PeakAtLocal
	}
	return engine.Fact{
		Kind:        "elb_alert_metric_observation",
		Statement:   statement,
		EvidenceIDs: evidenceIDs(evidenceID),
		Pointer:     pointer,
	}
}

func alertMetricPatternFact(series *evidence.MetricEvidence, evidenceID, pointer string) (engine.Fact, bool) {
	hit, _ := ruleConditionHit(series)
	if !hit || series.BreachDurationSeconds <= 0 {
		return engine.Fact{}, false
	}
	pattern, description := classifyPattern(series)
	parts := []string{fmt.Sprintf("指标 %s 规则条件命中模式为%s：累计命中 %d 秒", series.Metric, pattern, series.BreachDurationSeconds)}
	if series.LongestBreachSeconds > 0 {
		parts = append(parts, fmt.Sprintf("最长连续 %d 秒", series.LongestBreachSeconds))
	}
	if series.BreachEpisodes > 1 {
		parts = append(parts, fmt.Sprintf("共 %d 个命中片段", series.BreachEpisodes))
	}
	if description != "" {
		parts = append(parts, description)
	}
	return engine.Fact{
		Kind:        "elb_alert_metric_pattern",
		Statement:   strings.Join(parts, "；"),
		EvidenceIDs: evidenceIDs(evidenceID),
		Pointer:     pointer,
	}, true
}

func classifyPattern(series *evidence.MetricEvidence) (string, string) {
	if series.BreachEpisodes <= 1 && series.LongestBreachSeconds > 0 &&
		series.LongestBreachSeconds >= series.BreachDurationSeconds*4/5 {
		return "持续型", "规则条件在窗口内未回落到阈值之外"
	}
	if series.BreachEpisodes > 1 {
		return "阵发型", "规则条件间歇性命中后回落"
	}
	return "持续型", ""
}

func ruleConditionHit(series *evidence.MetricEvidence) (bool, string) {
	if series == nil || series.Threshold == nil {
		return false, ""
	}
	op := strings.TrimSpace(series.Operator)
	switch op {
	case ">":
		if series.Peak != nil && *series.Peak > *series.Threshold {
			return true, "high"
		}
	case ">=":
		if series.Peak != nil && *series.Peak >= *series.Threshold {
			return true, "high"
		}
	case "<", "<=", "=", "==", "!=":
		if series.BreachPoints > 0 {
			return true, "rule"
		}
	}
	return false, ""
}

func isHighWatermarkOperator(operator string) bool {
	switch strings.TrimSpace(operator) {
	case ">", ">=":
		return true
	default:
		return false
	}
}

func highThresholdPhrase(operator string) string {
	if strings.TrimSpace(operator) == ">=" {
		return "达到或超过阈值"
	}
	return "超过阈值"
}

func companionMetricLabel(metric string) string {
	switch strings.ToLower(strings.TrimSpace(metric)) {
	case "m9_abnormal_servers":
		return "异常后端服务器数"
	case "ma_normal_servers":
		return "正常后端服务器数"
	case "l4_in_bps_usage":
		return "4 层入带宽使用率"
	case "l4_out_bps_usage":
		return "4 层出带宽使用率"
	case "l4_con_usage":
		return "4 层并发连接使用率"
	case "l7_qps_usage":
		return "7 层 QPS 使用率"
	case "l7_con_usage":
		return "7 层并发连接使用率"
	default:
		return metric
	}
}

func companionFact(series *evidence.MetricEvidence, evidenceID, pointer string) (engine.Fact, bool) {
	if series == nil || series.Peak == nil {
		return engine.Fact{}, false
	}
	parts := []string{fmt.Sprintf("伴随指标 %s（%s）峰值 %s", series.Metric, companionMetricLabel(series.Metric), formatOptionalMetricValue(series.Peak, series.Unit))}
	if series.PeakAtLocal != "" {
		parts = append(parts, "峰值时刻 "+series.PeakAtLocal)
	}
	if series.Last != nil {
		parts = append(parts, "最新值 "+formatOptionalMetricValue(series.Last, series.Unit))
	}
	parts = append(parts, "伴随指标只反映测量值，不据此臆造容量阈值")
	return engine.Fact{
		Kind:        "elb_companion_metric",
		Statement:   strings.Join(parts, "；"),
		EvidenceIDs: evidenceIDs(evidenceID),
		Pointer:     pointer,
	}, true
}

var companionRank = map[string]int{
	"m9_abnormal_servers": 0,
	"ma_normal_servers":   1,
	"l4_in_bps_usage":     2,
	"l4_out_bps_usage":    3,
	"l4_con_usage":        4,
	"l7_qps_usage":        5,
	"l7_con_usage":        6,
}

func orderCompanionFacts(facts []engine.Fact, limit int) []engine.Fact {
	sort.SliceStable(facts, func(i, j int) bool {
		return companionFactRank(facts[i]) < companionFactRank(facts[j])
	})
	if limit > 0 && len(facts) > limit {
		facts = facts[:limit]
	}
	return facts
}

func companionFactRank(fact engine.Fact) int {
	for metric, rank := range companionRank {
		if strings.Contains(fact.Statement, metric) {
			return rank
		}
	}
	return len(companionRank)
}

func periodicityFact(series *evidence.MetricEvidence, evidenceID, pointer string) engine.Fact {
	parts := []string{}
	if !hasMetricSamples(series) {
		parts = append(parts, fmt.Sprintf("14 天逐小时画像中 %s 未返回可查询样本点；事件型指标长窗无样本时不据此推断周期性", series.Metric))
	} else if series.BreachPoints > 0 {
		parts = append(parts, fmt.Sprintf("14 天逐小时画像中 %s 命中 %d 个聚合点", series.Metric, series.BreachPoints))
		if series.BreachDays >= 2 {
			parts = append(parts, fmt.Sprintf("跨 %d 个自然日出现", series.BreachDays))
		} else {
			parts = append(parts, "未呈跨日重复")
		}
		if series.BreachTopHours != "" {
			parts = append(parts, "命中集中时段 "+series.BreachTopHours)
		}
	} else {
		parts = append(parts, fmt.Sprintf("14 天逐小时画像中 %s 未观察到规则条件命中", series.Metric),
			"hourly 聚合可能平滑短时峰值，不能据此否定告警窗口内的命中")
	}
	return engine.Fact{
		Kind:        "metric_periodicity_profile",
		Statement:   strings.Join(parts, "；"),
		EvidenceIDs: evidenceIDs(evidenceID),
		Pointer:     pointer,
	}
}

func seriesDedupeKey(purpose string, result *evidence.MetricEvidenceResult, series *evidence.MetricEvidence, index int) string {
	if series.EvidenceID != "" {
		return fmt.Sprintf("%s|ev|%s|%d", purpose, series.EvidenceID, index)
	}
	keys := make([]string, 0, len(series.Labels))
	for key := range series.Labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var labels strings.Builder
	for _, key := range keys {
		labels.WriteString(key)
		labels.WriteByte('=')
		labels.WriteString(series.Labels[key])
		labels.WriteByte(';')
	}
	return fmt.Sprintf("%s|series|%s|%s|%s|%d", purpose, series.Namespace, series.Metric, labels.String(), index)
}

func firstEvidenceID(series *evidence.MetricEvidence, result *evidence.MetricEvidenceResult, item engine.Evidence) string {
	for _, id := range []string{series.EvidenceID, result.EvidenceID, item.EvidenceID} {
		if strings.TrimSpace(id) != "" {
			return strings.TrimSpace(id)
		}
	}
	return ""
}

func hasMetricSamples(series *evidence.MetricEvidence) bool {
	return series != nil && (series.First != nil || series.Peak != nil || series.Last != nil || len(series.Points) > 0)
}

func formatOptionalMetricValue(value *float64, unit string) string {
	if value == nil {
		return "无数据"
	}
	return fmt.Sprintf("%g%s", *value, displayUnit(unit))
}

func displayUnit(unit string) string {
	switch {
	case strings.EqualFold(strings.TrimSpace(unit), "percent") || strings.TrimSpace(unit) == "%":
		return "%"
	case strings.EqualFold(strings.TrimSpace(unit), "count") || strings.EqualFold(strings.TrimSpace(unit), "piece"):
		return " 个"
	case strings.TrimSpace(unit) == "":
		return ""
	default:
		return " " + strings.TrimSpace(unit)
	}
}

func evidenceIDs(id string) []string {
	if strings.TrimSpace(id) == "" {
		return nil
	}
	return []string{strings.TrimSpace(id)}
}
