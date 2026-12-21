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

func (d *factDerivation) metricFacts(result *evidence.MetricEvidenceResult, fallbackEvidenceID string) []engine.Fact {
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
	parts := []string{fmt.Sprintf("指标 %s 峰值 %g%s 超过阈值 %g%s",
		series.Metric, *series.Peak, displayUnit(series.Unit), *series.Threshold, displayUnit(series.Unit))}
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
	if series == nil {
		return false
	}
	if series.BreachPoints > 0 || series.BreachDurationSeconds > 0 {
		return true
	}
	if series.Threshold == nil || series.Peak == nil {
		return false
	}
	// 连接使用率告警的常规操作符是 >/>=。其他操作符以采集层 breach_points
	// 为准，避免用峰值对 < 类阈值做错误比较。
	switch strings.TrimSpace(series.Operator) {
	case "", ">", ">=", "gt", "ge":
		return *series.Peak >= *series.Threshold
	default:
		return false
	}
}

func connectionObservationFact(series *evidence.MetricEvidence, evidenceID, pointer string) (engine.Fact, bool) {
	if !hasMetricSamples(series) {
		return engine.Fact{}, false
	}
	statement := fmt.Sprintf("指标 %s：first=%s%s，peak=%s%s，last=%s%s；未证明窗口内越过告警阈值",
		series.Metric, formatFloat(series.First), displayUnit(series.Unit), formatFloat(series.Peak), displayUnit(series.Unit), formatFloat(series.Last), displayUnit(series.Unit))
	return engine.Fact{Kind: "connection_metric_observation", Statement: statement, EvidenceIDs: []string{evidenceID}, Pointer: pointer}, true
}

func connectionPatternFact(series *evidence.MetricEvidence, evidenceID, pointer string) (engine.Fact, bool) {
	if series.BreachDurationSeconds <= 0 {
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
