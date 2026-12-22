package rdsconn

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

// 连接使用率与伴随指标事实。指标事实只陈述测量值、阈值比较和
// period 粒度下的持续模式；不推断负载驱动因。

func (d *factDerivation) metricFacts(result *evidence.MetricEvidenceResult, fallbackEvidenceID, purpose string) []engine.Fact {
	facts := []engine.Fact{}
	for i := range result.Metrics {
		series := &result.Metrics[i]
		evidenceID := firstNonEmpty(series.EvidenceID, result.EvidenceID, fallbackEvidenceID)
		key := evidenceID + "|" + strings.ToLower(series.Metric) + "|" + labelsFingerprint(series.Labels)
		if d.metricSeen[key] {
			continue
		}
		d.metricSeen[key] = true
		metricIndex := d.metricIndexes[evidenceID]
		d.metricIndexes[evidenceID]++
		pointer := "/metrics/" + strconv.Itoa(metricIndex)
		if purpose == "process_metrics" {
			// RDS 托管实例没有进程级证据；即使回放/测试误注入，也不能解释成伴随资源。
			continue
		}
		if purpose == "metric_periodicity" {
			// 长窗 hourly 画像只回答周期性，不得被重述成告警窗口内的连接饱和越限。
			if isConnectionUsageMetric(series.Metric) {
				if fact, ok := connectionPeriodicityFact(series, result, evidenceID, pointer); ok {
					facts = append(facts, fact)
				}
			}
			continue
		}
		if isConnectionUsageMetric(series.Metric) {
			if fact, ok := connectionBreachFact(series, evidenceID, pointer); ok {
				facts = append(facts, fact)
			} else if fact, ok := connectionObservationFact(series, evidenceID, pointer); ok {
				facts = append(facts, fact)
			}
			if fact, ok := connectionPatternFact(series, evidenceID, pointer); ok {
				facts = append(facts, fact)
			}
			continue
		}
		if fact, ok := companionMetricFact(series, evidenceID, pointer); ok {
			facts = append(facts, fact)
		}
	}
	return facts
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func labelsFingerprint(labels map[string]string) string {
	if len(labels) == 0 {
		return ""
	}
	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, key+"="+labels[key])
	}
	return strings.Join(parts, ",")
}

func hasMetricSamples(series *evidence.MetricEvidence) bool {
	return series.First != nil || series.Peak != nil || series.Last != nil || len(series.Points) > 0
}

func connectionBreachFact(series *evidence.MetricEvidence, evidenceID, pointer string) (engine.Fact, bool) {
	if series.Threshold == nil || series.Peak == nil || !connectionMetricBreached(series) {
		return engine.Fact{}, false
	}
	parts := []string{fmt.Sprintf("指标 %s 峰值 %g%s %s %g%s",
		series.Metric, *series.Peak, displayUnit(series.Unit), connectionThresholdPhrase(series.Operator), *series.Threshold, displayUnit(series.Unit))}
	if series.PeakAtLocal != "" {
		parts = append(parts, "峰值时刻 "+series.PeakAtLocal)
	}
	if series.BreachPoints > 0 {
		parts = append(parts, fmt.Sprintf("破限点 %d", series.BreachPoints))
	}
	if series.Last != nil {
		parts = append(parts, fmt.Sprintf("窗口末值 %g%s", *series.Last, displayUnit(series.Unit)))
	}
	return engine.Fact{Kind: "connection_saturation_breach", Statement: strings.Join(parts, "；"), EvidenceIDs: []string{evidenceID}, Pointer: pointer}, true
}

func connectionMetricBreached(series *evidence.MetricEvidence) bool {
	if series == nil || series.Threshold == nil || series.Peak == nil {
		return false
	}
	// 连接使用率饱和只承认高水位规则方向。breach_points 虽由采集层按
	// operator 计算，但低水位/等值/不等值规则即使破限也不是“连接饱和”；
	// operator 缺失时同样保守不确认，避免仅凭峰值数值误判。
	switch strings.TrimSpace(series.Operator) {
	case ">":
		return *series.Peak > *series.Threshold
	case ">=":
		return *series.Peak >= *series.Threshold
	default:
		return false
	}
}

func connectionThresholdPhrase(operator string) string {
	switch strings.TrimSpace(operator) {
	case ">=":
		return "达到或超过阈值"
	default:
		return "超过阈值"
	}
}

func connectionObservationFact(series *evidence.MetricEvidence, evidenceID, pointer string) (engine.Fact, bool) {
	if !hasMetricSamples(series) {
		return engine.Fact{}, false
	}
	statement := fmt.Sprintf("指标 %s：first=%s%s，peak=%s%s，last=%s%s；未确认窗口内发生高水位连接饱和",
		series.Metric, formatFloat(series.First), displayUnit(series.Unit), formatFloat(series.Peak), displayUnit(series.Unit), formatFloat(series.Last), displayUnit(series.Unit))
	return engine.Fact{Kind: "connection_metric_observation", Statement: statement, EvidenceIDs: []string{evidenceID}, Pointer: pointer}, true
}

func connectionPatternFact(series *evidence.MetricEvidence, evidenceID, pointer string) (engine.Fact, bool) {
	// 越限持续模式与饱和确认同向：低水位/等值规则的 breach 统计只说明
	// 告警规则自身被触发，不能被陈述为“连接使用率越限模式”。
	if series.BreachDurationSeconds <= 0 || !connectionMetricBreached(series) {
		return engine.Fact{}, false
	}
	pattern, description := classifyPattern(series)
	parts := []string{fmt.Sprintf("连接使用率越限模式为%s：累计越限 %d 秒", pattern, series.BreachDurationSeconds)}
	if series.LongestBreachSeconds > 0 {
		parts = append(parts, fmt.Sprintf("最长连续 %d 秒", series.LongestBreachSeconds))
	}
	if series.BreachEpisodes > 1 {
		parts = append(parts, fmt.Sprintf("共 %d 个越限片段", series.BreachEpisodes))
	}
	if series.BreachDays > 1 {
		parts = append(parts, fmt.Sprintf("跨 %d 个自然日", series.BreachDays))
	}
	if series.BreachTopHours != "" {
		parts = append(parts, "越限集中时段 "+series.BreachTopHours)
	}
	if description != "" {
		parts = append(parts, description)
	}
	return engine.Fact{Kind: "connection_usage_pattern", Statement: strings.Join(parts, "；"), EvidenceIDs: []string{evidenceID}, Pointer: pointer}, true
}

func classifyPattern(series *evidence.MetricEvidence) (string, string) {
	if series.BreachEpisodes <= 1 && series.LongestBreachSeconds > 0 &&
		series.LongestBreachSeconds >= series.BreachDurationSeconds*4/5 {
		return "持续型", "连接使用率在窗口内未回落到阈值以下"
	}
	if series.BreachEpisodes > 1 {
		return "阵发型", "连接使用率间歇性冲高后回落"
	}
	return "持续型", ""
}

func connectionPeriodicityFact(series *evidence.MetricEvidence, result *evidence.MetricEvidenceResult, evidenceID, pointer string) (engine.Fact, bool) {
	if !hasMetricSamples(series) {
		return engine.Fact{}, false
	}
	window := "长窗逐小时画像"
	if result != nil && result.WindowStart > 0 && result.WindowEnd > result.WindowStart {
		if days := (result.WindowEnd - result.WindowStart) / (24 * 3600); days > 0 {
			window = fmt.Sprintf("%d 天逐小时画像", days)
		}
	}
	parts := []string{}
	if series.BreachPoints > 0 {
		parts = append(parts, fmt.Sprintf("%s中 %s 越限 %d 个聚合点", window, series.Metric, series.BreachPoints))
		if series.BreachDays >= 2 {
			parts = append(parts, fmt.Sprintf("跨 %d 个自然日出现", series.BreachDays))
		} else {
			parts = append(parts, "未呈跨日重复")
		}
		if series.BreachTopHours != "" {
			parts = append(parts, "越限集中时段 "+series.BreachTopHours)
		}
	} else {
		parts = append(parts, fmt.Sprintf("%s中 %s 未观察到越限", window, series.Metric),
			"hourly 聚合可能平滑短时峰值，不能据此否定告警窗口内的越限")
	}
	return engine.Fact{Kind: "metric_periodicity_profile", Statement: strings.Join(parts, "；"), EvidenceIDs: []string{evidenceID}, Pointer: pointer}, true
}

func companionMetricFact(series *evidence.MetricEvidence, evidenceID, pointer string) (engine.Fact, bool) {
	if !hasMetricSamples(series) {
		return engine.Fact{}, false
	}
	parts := []string{fmt.Sprintf("伴随指标 %s：first=%s%s，peak=%s%s，last=%s%s",
		series.Metric, formatFloat(series.First), displayUnit(series.Unit), formatFloat(series.Peak), displayUnit(series.Unit), formatFloat(series.Last), displayUnit(series.Unit))}
	if series.PeakAtLocal != "" {
		parts = append(parts, "峰值时刻 "+series.PeakAtLocal)
	}
	return engine.Fact{Kind: "resource_context", Statement: strings.Join(parts, "；"), EvidenceIDs: []string{evidenceID}, Pointer: pointer}, true
}

// displayUnit 把 CES 单位枚举转成面向运维结论的可读后缀。
// Percent 直接写成 %；Count 用中文计数单位；其他单位前保留空格。
func displayUnit(unit string) string {
	switch {
	case strings.EqualFold(unit, "percent") || unit == "%":
		return "%"
	case strings.EqualFold(unit, "count"):
		return " 个"
	case strings.TrimSpace(unit) == "":
		return ""
	default:
		return " " + strings.TrimSpace(unit)
	}
}

func formatFloat(value *float64) string {
	if value == nil {
		return "无数据"
	}
	return fmt.Sprintf("%g", *value)
}
