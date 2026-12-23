package storage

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

// DeriveFacts 推导存储/数据服务告警的确定性事实：主指标越限/观察、周期画像。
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
			Kind:        "storage_alert_metric_observation",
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
	kind := "storage_alert_metric_observation"
	if hit, _ := ruleConditionHit(series); hit {
		kind = "storage_alert_metric_breach"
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
		Kind:        "storage_metric_periodicity",
		Statement:   strings.Join(parts, "；"),
		EvidenceIDs: evidenceIDs(evidenceID),
		Pointer:     pointer,
	}, true
}

// Classify 保守确认资源指标越限或事件型告警存在，不臆断具体驱动因。
func (s *Scenario) Classify(_ []engine.Fact, items []engine.Evidence) *engine.RootCause {
	series, evidenceID := primarySeries(items)
	if series == nil {
		return nil
	}
	if len(series.Points) == 0 {
		return &engine.RootCause{
			Code:        "storage_resource_alert_event",
			Confidence:  "medium",
			Summary:     fmt.Sprintf("存储/数据服务指标 %s 告警事件已确认触发；窗口内未返回可查询样本点，容量、任务或配置等驱动因仍需日志、trace、拓扑与变更证据确认", series.Metric),
			EvidenceIDs: []string{evidenceID},
		}
	}
	hit, direction := ruleConditionHit(series)
	if !hit || direction != "high" || !isHighWatermarkOperator(series.Operator) {
		return nil
	}
	code := "storage_metric_breach"
	summary := fmt.Sprintf("存储/数据服务指标 %s 峰值 %g%s %s %g%s；已确认资源指标越过规则阈值，业务增长、热点访问、任务/备份或规格不足等驱动因仍需日志、trace、拓扑与变更证据确认",
		series.Metric, *series.Peak, displayUnit(series.Unit), highThresholdPhrase(series.Operator), *series.Threshold, displayUnit(series.Unit))
	switch {
	case isCapacityMetric(series.Metric):
		code = "storage_capacity_saturation"
	case isComputeMetric(series.Metric):
		code = "storage_compute_saturation"
	case isLatencyMetric(series.Metric):
		code = "storage_io_latency_high"
	}
	return &engine.RootCause{Code: code, Confidence: "high", Summary: summary, EvidenceIDs: []string{evidenceID}}
}

// Recommendations 返回存储/数据服务场景的平台建议模板。
func (s *Scenario) Recommendations(_ []engine.Fact, rootCause *engine.RootCause, _ []engine.Evidence) []engine.RecommendationItem {
	templates := []string{}
	code := ""
	if rootCause != nil {
		code = rootCause.Code
	}
	switch code {
	case "storage_capacity_saturation":
		templates = append(templates,
			"核对容量/使用率峰值时段的增长来源（日志、快照/备份、临时文件、业务数据或副本），区分自然增长与异常膨胀。",
			"结合伴随指标、日志与近期变更评估清理、归档或扩容方案；清理/扩容只生成待人工确认的处置计划。",
		)
	case "storage_compute_saturation":
		templates = append(templates,
			"核对 CPU/内存峰值时段的查询、导入导出、备份或迁移任务，区分业务高峰、慢任务与规格不足。",
			"结合日志、trace 与近期变更验证负载来源；规格调整或任务限流只生成待人工确认的处置计划。",
		)
	case "storage_io_latency_high":
		templates = append(templates,
			"核对 IO 时延/慢查询峰值时段的读写吞吐、队列深度、热点数据与并发访问，区分业务 IO 突增与存储侧瓶颈。",
			"结合应用日志、trace 与近期变更定位驱动因；规格升级或参数调整只生成待人工确认的处置计划。",
		)
	case "storage_resource_alert_event":
		templates = append(templates,
			"核对告警事件类型、发生时间与资源当前状态，确认关联拓扑、备份/迁移任务与业务影响范围。",
			"结合日志、trace 与近期变更补充证据；不得仅凭事件名称指认操作人或根因。",
		)
	default:
		templates = append(templates,
			"核对存储/数据服务告警主指标、峰值时段与伴随指标，确认告警范围与持续模式。",
			"结合日志、trace、拓扑与近期变更验证驱动因；不得仅凭单一指标指认根因。",
		)
	}
	templates = append(templates, "不要直接扩容、删除文件系统/实例/数据或修改生产配置；确需处置时先形成带证据、影响面和回退步骤的人工确认计划。")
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
