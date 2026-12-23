package k8s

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

// DeriveFacts 推导 K8s/CCE 告警的确定性事实。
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
			Kind:        "k8s_alert_metric_observation",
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
	kind := "k8s_alert_metric_observation"
	if hit, _ := ruleConditionHit(series); hit {
		kind = "k8s_alert_metric_breach"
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
		Kind:        "k8s_metric_periodicity",
		Statement:   strings.Join(parts, "；"),
		EvidenceIDs: evidenceIDs(evidenceID),
		Pointer:     pointer,
	}, true
}

// Classify 保守确认工作负载指标越限或告警事件存在，不臆断具体驱动因。
func (s *Scenario) Classify(_ []engine.Fact, items []engine.Evidence) *engine.RootCause {
	series, evidenceID := primarySeries(items)
	if series == nil {
		return nil
	}
	if len(series.Points) == 0 {
		return &engine.RootCause{
			Code:        "k8s_workload_alert_observation",
			Confidence:  "medium",
			Summary:     fmt.Sprintf("K8s/CCE 指标 %s 告警事件已确认触发；窗口内未返回可查询样本点，工作负载状态、资源压力或配置变更等驱动因仍需容器事件、日志、trace 与变更证据确认", series.Metric),
			EvidenceIDs: []string{evidenceID},
		}
	}
	hit, direction := ruleConditionHit(series)
	if !hit || direction != "high" || !isHighWatermarkOperator(series.Operator) {
		return nil
	}
	summary := fmt.Sprintf("K8s/CCE 指标 %s 峰值 %g%s %s %g%s；已确认工作负载/节点资源指标越过规则阈值，Pod 状态、调度、镜像、探针、资源限制或业务负载等驱动因仍需事件、日志、trace 与变更证据确认",
		series.Metric, *series.Peak, displayUnit(series.Unit), highThresholdPhrase(series.Operator), *series.Threshold, displayUnit(series.Unit))
	return &engine.RootCause{Code: "k8s_workload_metric_breach", Confidence: "high", Summary: summary, EvidenceIDs: []string{evidenceID}}
}

// Recommendations 返回 K8s/CCE 场景的平台建议模板。
func (s *Scenario) Recommendations(_ []engine.Fact, rootCause *engine.RootCause, _ []engine.Evidence) []engine.RecommendationItem {
	templates := []string{}
	code := ""
	if rootCause != nil {
		code = rootCause.Code
	}
	switch code {
	case "k8s_workload_metric_breach":
		templates = append(templates,
			"核对 Pod/节点资源限制、实际使用与重启/OOM 事件，确认是否存在资源不足、内存泄漏或负载突增。",
			"结合 K8s 事件（调度、探针、镜像拉取）、应用日志、trace、拓扑与近期发布变更定位驱动因；调大 limit、扩缩容或重启只生成待人工确认的处置计划。",
		)
	case "k8s_workload_alert_observation":
		templates = append(templates,
			"核对告警对应工作负载/节点的当前状态、容器事件、探针与调度情况，确认影响范围。",
			"结合应用日志、trace、拓扑与近期发布/配置变更补充证据；不得仅凭告警名称指认根因。",
		)
	default:
		templates = append(templates,
			"核对工作负载/节点告警主指标、容器状态与事件，确认告警范围与持续模式。",
			"结合日志、trace、拓扑与近期变更验证驱动因；不得仅凭单一信号指认根因。",
		)
	}
	templates = append(templates, "不要直接删除 Pod、驱逐节点、重启实例或修改生产配置；确需处置时先形成带证据、影响面和回退步骤的人工确认计划。")
	out := make([]engine.RecommendationItem, 0, len(templates))
	for _, text := range templates {
		out = append(out, engine.RecommendationItem{Text: text, Source: "platform_rule"})
	}
	return out
}

func primarySeries(items []engine.Evidence) (*evidence.MetricEvidence, string) {
	seen := map[string]bool{}
	for _, item := range items {
		if item.Status != "ok" {
			continue
		}
		if item.Purpose != "" && item.Purpose != "alert_metric" {
			continue
		}
		result := metricPayload(item.Payload)
		if result == nil {
			continue
		}
		for i := range result.Metrics {
			series := &result.Metrics[i]
			if strings.TrimSpace(series.Metric) == "" {
				continue
			}
			evidenceID := firstEvidenceID(series, result, item)
			key := evidenceID + "|" + normalizedMetric(series.Metric)
			if seen[key] {
				continue
			}
			seen[key] = true
			return series, evidenceID
		}
	}
	return nil, ""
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

func displayUnit(unit string) string { return strings.TrimSpace(unit) }

func formatValue(v *float64, unit string) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf("%g%s", *v, displayUnit(unit))
}
