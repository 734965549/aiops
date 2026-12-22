package ecsproc

import (
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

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
	facts := make([]engine.Fact, 0, 8)
	seen := map[string]struct{}{}
	for _, item := range items {
		if item.Status != "ok" {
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
					facts = append(facts, fact)
				}
				continue
			case "process_metrics":
				continue
			}
			if normalizedMetric(series.Metric) != "proc_zombie_count" {
				continue
			}
			if !hasMetricSamples(series) {
				facts = append(facts, engine.Fact{
					Kind: "ecs_proc_zombie_observation",
					Statement: fmt.Sprintf("指标 %s 窗口内未返回可查询样本点；平台不臆造僵尸进程数量或趋势",
						series.Metric),
					EvidenceIDs: evidenceIDs(evidenceID),
					Pointer:     pointer,
				})
				continue
			}
			if fact, ok := breachFact(series, evidenceID, pointer); ok {
				facts = append(facts, fact)
			} else {
				facts = append(facts, observationFact(series, evidenceID, pointer))
			}
			if fact, ok := patternFact(series, evidenceID, pointer); ok {
				facts = append(facts, fact)
			}
		}
	}
	return facts
}

func breachFact(series *evidence.MetricEvidence, evidenceID, pointer string) (engine.Fact, bool) {
	hit, _ := ruleConditionHit(series)
	if !hit || !isHighWatermarkOperator(series.Operator) || series.Peak == nil || series.Threshold == nil {
		return engine.Fact{}, false
	}
	unit := displayUnit(series.Unit)
	parts := []string{fmt.Sprintf("指标 %s 峰值 %g%s %s %g%s",
		series.Metric, *series.Peak, unit, highThresholdPhrase(series.Operator), *series.Threshold, unit)}
	if series.PeakAtLocal != "" {
		parts = append(parts, "峰值时刻 "+series.PeakAtLocal)
	}
	if series.Last != nil {
		parts = append(parts, fmt.Sprintf("最新值 %g%s", *series.Last, unit))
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
		Kind:        "ecs_proc_zombie_breach",
		Statement:   strings.Join(parts, "；"),
		EvidenceIDs: evidenceIDs(evidenceID),
		Pointer:     pointer,
	}, true
}

func observationFact(series *evidence.MetricEvidence, evidenceID, pointer string) engine.Fact {
	statement := fmt.Sprintf("指标 %s：first=%s，peak=%s，last=%s；未确认窗口内触发高水位规则阈值条件",
		series.Metric, formatOptionalMetricValue(series.First, series.Unit),
		formatOptionalMetricValue(series.Peak, series.Unit), formatOptionalMetricValue(series.Last, series.Unit))
	if series.PeakAtLocal != "" && series.Peak != nil {
		statement += "；峰值时刻 " + series.PeakAtLocal
	}
	return engine.Fact{
		Kind:        "ecs_proc_zombie_observation",
		Statement:   statement,
		EvidenceIDs: evidenceIDs(evidenceID),
		Pointer:     pointer,
	}
}

func patternFact(series *evidence.MetricEvidence, evidenceID, pointer string) (engine.Fact, bool) {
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
		Kind:        "ecs_proc_zombie_pattern",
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

func highThresholdPhrase(operator string) string {
	if strings.TrimSpace(operator) == ">=" {
		return "达到或超过阈值"
	}
	return "超过阈值"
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
		Kind:        "ecs_companion_metric",
		Statement:   strings.Join(parts, "；"),
		EvidenceIDs: evidenceIDs(evidenceID),
		Pointer:     pointer,
	}, true
}

func companionMetricLabel(metric string) string {
	switch normalizedMetric(metric) {
	case "cpu_util":
		return "CPU使用率"
	case "mem_usedpercent":
		return "内存使用率"
	case "cpu_usage_iowait":
		return "IO等待CPU占比"
	case "disk_read_bytes_rate":
		return "磁盘读速率"
	case "disk_write_bytes_rate":
		return "磁盘写速率"
	default:
		return metric
	}
}

func periodicityFact(series *evidence.MetricEvidence, evidenceID, pointer string) engine.Fact {
	parts := []string{}
	if !hasMetricSamples(series) {
		parts = append(parts, fmt.Sprintf("14 天逐小时画像中 %s 未返回可查询样本点；不据此推断周期性", series.Metric))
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
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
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
