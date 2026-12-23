package network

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

// DeriveFacts 推导网络资源告警的确定性事实：主指标越限/样本观察、周期画像。
func (s *Scenario) DeriveFacts(items []engine.Evidence) []engine.Fact {
	facts := make([]engine.Fact, 0, 6)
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
			key := fmt.Sprintf("%s|%s|%s|%d", item.Purpose, series.EvidenceID, strings.ToLower(series.Metric), i)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			evID := firstEvidenceID(series, result, item)
			pointer := fmt.Sprintf("/metrics/%d", i)
			if item.Purpose == "metric_periodicity" {
				if fact, ok := periodicityFact(series, evID, pointer); ok {
					facts = append(facts, fact)
				}
				continue
			}
			if item.Purpose == "resource_saturation" {
				continue
			}
			facts = append(facts, primaryFacts(series, evID, pointer)...)
		}
	}
	return facts
}

func primaryFacts(series *evidence.MetricEvidence, evidenceID, pointer string) []engine.Fact {
	if series == nil {
		return nil
	}
	if len(series.Points) == 0 {
		return []engine.Fact{{
			Kind:        "network_alert_metric_observation",
			Statement:   fmt.Sprintf("指标 %s 窗口内未返回可查询样本点；平台不臆造峰值或规则条件命中情况，仅确认告警事件/规则被触发", series.Metric),
			EvidenceIDs: evidenceIDs(evidenceID),
			Pointer:     pointer,
		}}
	}
	parts := make([]string, 0, 4)
	parts = append(parts, fmt.Sprintf("指标 %s first=%s peak=%s last=%s",
		series.Metric, formatValue(series.First, series.Unit), formatValue(series.Peak, series.Unit), formatValue(series.Last, series.Unit)))
	if hit, direction := ruleConditionHit(series); hit && direction == "high" {
		parts = append(parts, fmt.Sprintf("峰值 %s %g%s", highThresholdPhrase(series.Operator), *series.Threshold, displayUnit(series.Unit)))
	} else {
		parts = append(parts, "未确认窗口内触发高水位规则阈值条件")
	}
	if series.PeakAtLocal != "" {
		parts = append(parts, "峰值时刻 "+series.PeakAtLocal)
	}
	if series.BreachPoints > 0 {
		parts = append(parts, fmt.Sprintf("命中点 %d", series.BreachPoints))
	}
	if series.BreachDays > 1 {
		parts = append(parts, fmt.Sprintf("跨 %d 个自然日", series.BreachDays))
	}
	if series.BreachEpisodes > 1 {
		parts = append(parts, fmt.Sprintf("共 %d 个命中片段", series.BreachEpisodes))
	}
	kind := "network_alert_metric_observation"
	if hit, _ := ruleConditionHit(series); hit {
		kind = "network_alert_metric_breach"
	}
	return []engine.Fact{{
		Kind:        kind,
		Statement:   strings.Join(parts, "；"),
		EvidenceIDs: evidenceIDs(evidenceID),
		Pointer:     pointer,
	}}
}

func periodicityFact(series *evidence.MetricEvidence, evidenceID, pointer string) (engine.Fact, bool) {
	if series == nil || series.BreachPoints == 0 {
		return engine.Fact{}, false
	}
	parts := []string{fmt.Sprintf("指标 %s 14 天周期画像：命中点 %d", series.Metric, series.BreachPoints)}
	if series.BreachDays > 0 {
		parts = append(parts, fmt.Sprintf("涉及 %d 个自然日", series.BreachDays))
	}
	if series.BreachEpisodes > 0 {
		parts = append(parts, fmt.Sprintf("%d 个越限片段", series.BreachEpisodes))
	}
	if series.BreachTopHours != "" {
		parts = append(parts, "命中集中时段 "+series.BreachTopHours)
	}
	return engine.Fact{
		Kind:        "network_metric_periodicity",
		Statement:   strings.Join(parts, "；"),
		EvidenceIDs: evidenceIDs(evidenceID),
		Pointer:     pointer,
	}, true
}

func firstEvidenceID(series *evidence.MetricEvidence, result *evidence.MetricEvidenceResult, item engine.Evidence) string {
	if series != nil && series.EvidenceID != "" {
		return series.EvidenceID
	}
	if result != nil && result.EvidenceID != "" {
		return result.EvidenceID
	}
	return item.EvidenceID
}

func evidenceIDs(id string) []string {
	if id == "" {
		return nil
	}
	return []string{id}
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
	case "<":
		if series.Peak != nil && *series.Peak < *series.Threshold {
			return true, "low"
		}
	case "<=":
		if series.Peak != nil && *series.Peak <= *series.Threshold {
			return true, "low"
		}
	}
	return false, ""
}

func isHighWatermarkOperator(op string) bool {
	switch strings.TrimSpace(op) {
	case ">", ">=":
		return true
	default:
		return false
	}
}

func highThresholdPhrase(op string) string {
	if strings.TrimSpace(op) == ">=" {
		return "达到或超过阈值"
	}
	return "超过阈值"
}

func displayUnit(unit string) string {
	u := strings.TrimSpace(unit)
	if u == "" {
		return ""
	}
	return u
}

func formatValue(v *float64, unit string) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf("%g%s", *v, displayUnit(unit))
}
