package hostsat

import (
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

// 主机饱和事实推导（adr 决策 4：事实由平台承担）。
// 消费中立信封 payload（*evidence.MetricEvidenceResult）——与 PG 不同，
// 主机场景没有会话类证据，事实全部来自指标序列的越限统计：
// 幅度（峰值/阈值/时刻）、持续性（累计/最长连续/片段数）、伴随资源状态。

// DeriveFacts 从指标证据推导饱和事实。
// 信封集合中同一聚合 payload 会被多个序列级信封重复引用；这里按
// purpose+series evidence/labels 去重，避免 8 个 ECS 伴随维度被重复陈述。
func (s *Scenario) DeriveFacts(items []engine.Evidence) []engine.Fact {
	facts := make([]engine.Fact, 0, 8)
	companions := make([]scoredFact, 0, 8)
	processes := map[string]*processFactState{}
	seenSeries := map[string]struct{}{}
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
			if _, seen := seenSeries[key]; seen {
				continue
			}
			seenSeries[key] = struct{}{}
			evidenceID := firstEvidenceID(series, result, item)
			pointer := fmt.Sprintf("/metrics/%d", i)
			if item.Purpose == "metric_periodicity" {
				if fact, ok := periodicityFact(series, evidenceID, pointer); ok {
					facts = append(facts, fact)
				}
				continue
			}
			if isProcessMetricSeries(series.Metric) {
				collectProcessFactState(processes, series, evidenceID, pointer)
				continue
			}
			if item.Purpose == "resource_saturation" {
				if fact, score, ok := companionLoadFact(series, evidenceID, pointer); ok {
					companions = append(companions, scoredFact{Fact: fact, Score: score, Order: len(companions)})
				}
				continue
			}
			// Purpose 为空是回放/旧测试兼容路径；此时 payload 通常只有告警主指标。
			if fact, ok := breachFact(series, evidenceID, pointer); ok {
				facts = append(facts, fact)
			} else if fact, ok := saturationObservationFact(series, evidenceID, pointer); ok {
				facts = append(facts, fact)
			}
			if fact, ok := patternFact(series, evidenceID, pointer); ok {
				facts = append(facts, fact)
			}
		}
	}
	facts = append(facts, topScoredFacts(companions, 8)...)
	facts = append(facts, buildProcessFacts(processes, 5, primaryEvidenceAspect(items))...)
	return facts
}

// primaryEvidenceAspect 返回告警主指标对应的饱和维度。进程 CPU 与内存
// 百分比量纲语义不同，不能跨资源直接比大小；排序优先跟随本次告警资源维度。
func primaryEvidenceAspect(items []engine.Evidence) string {
	for _, item := range items {
		if item.Status != "ok" || item.Purpose == "resource_saturation" || item.Purpose == "process_metrics" || item.Purpose == "metric_periodicity" {
			continue
		}
		result := metricPayload(item.Payload)
		if result == nil {
			continue
		}
		for i := range result.Metrics {
			series := &result.Metrics[i]
			if aspect := saturatedAspect(series.Metric); aspect != "" && highUtilizationBreach(series) {
				return aspect
			}
		}
	}
	return ""
}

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

// saturationObservationFact 是主指标未确认高水位饱和时的中性观测事实。
// 低水位/等值规则或 operator 缺失也可能产生 breach 统计，但这些统计只描述
// 告警规则自身；这里只陈述 first/peak/last 测量值，并明确未按高水位语义确认饱和。
func saturationObservationFact(series *evidence.MetricEvidence, evidenceID, pointer string) (engine.Fact, bool) {
	if series == nil || series.First == nil && series.Peak == nil && series.Last == nil && len(series.Points) == 0 {
		return engine.Fact{}, false
	}
	return engine.Fact{
		Kind: "saturation_metric_observation",
		Statement: fmt.Sprintf("指标 %s：first=%s，peak=%s，last=%s；未确认窗口内发生高水位饱和",
			series.Metric, formatOptionalMetricValue(series.First, series.Unit),
			formatOptionalMetricValue(series.Peak, series.Unit),
			formatOptionalMetricValue(series.Last, series.Unit)),
		EvidenceIDs: evidenceIDs(evidenceID),
		Pointer:     pointer,
	}, true
}

func formatOptionalMetricValue(value *float64, unit string) string {
	if value == nil {
		return "无数据"
	}
	return fmt.Sprintf("%g%s", *value, displayUnit(unit))
}

// breachFact 越限幅度事实：峰值、阈值、峰值时刻——均为证据直接测量值。
func breachFact(series *evidence.MetricEvidence, evidenceID, pointer string) (engine.Fact, bool) {
	if !highUtilizationBreach(series) {
		return engine.Fact{}, false
	}
	parts := []string{
		fmt.Sprintf("指标 %s 峰值 %g%s %s %g%s", series.Metric, *series.Peak, displayUnit(series.Unit),
			highUtilizationThresholdPhrase(series.Operator), *series.Threshold, displayUnit(series.Unit)),
	}
	if series.PeakAtLocal != "" {
		parts = append(parts, "峰值时刻 "+series.PeakAtLocal)
	}
	if series.Last != nil {
		parts = append(parts, fmt.Sprintf("最新值 %g%s", *series.Last, displayUnit(series.Unit)))
	}
	return engine.Fact{
		Kind:        "saturation_breach",
		Statement:   strings.Join(parts, "；"),
		EvidenceIDs: []string{evidenceID},
		Pointer:     pointer,
	}, true
}

// patternFact 越限模式事实：持续型/阵发型/多日反复——模式判定是平台
// 确定性推导（period 粒度），是"扩容是否成立"的关键证据。
func patternFact(series *evidence.MetricEvidence, evidenceID, pointer string) (engine.Fact, bool) {
	if series.BreachDurationSeconds <= 0 || !highUtilizationBreach(series) {
		return engine.Fact{}, false
	}
	pattern, description := classifyPattern(series)
	parts := []string{
		fmt.Sprintf("指标 %s 越限模式为%s：累计越限 %d 秒", series.Metric, pattern, series.BreachDurationSeconds),
	}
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
	return engine.Fact{
		Kind:        "saturation_pattern",
		Statement:   strings.Join(parts, "；"),
		EvidenceIDs: []string{evidenceID},
		Pointer:     pointer,
	}, true
}

// classifyPattern 按越限统计判定模式。
// 持续型：单片段且最长连续约等于累计（负载不回落）；
// 阵发型：多片段（负载间歇性冲高）；多日反复另附注。
func classifyPattern(series *evidence.MetricEvidence) (string, string) {
	if series.BreachEpisodes <= 1 && series.LongestBreachSeconds > 0 &&
		series.LongestBreachSeconds >= series.BreachDurationSeconds*4/5 {
		return "持续型", "负载在窗口内未回落到阈值以下"
	}
	if series.BreachEpisodes > 1 {
		return "阵发型", "负载间歇性冲高后回落"
	}
	return "持续型", ""
}

func highUtilizationBreach(series *evidence.MetricEvidence) bool {
	if series == nil || series.Threshold == nil || series.Peak == nil {
		return false
	}
	switch strings.TrimSpace(series.Operator) {
	case ">":
		return *series.Peak > *series.Threshold
	case ">=":
		return *series.Peak >= *series.Threshold
	default:
		return false
	}
}

func highUtilizationThresholdPhrase(operator string) string {
	if strings.TrimSpace(operator) == ">=" {
		return "达到或超过阈值"
	}
	return "超过阈值"
}

// saturatedAspect 返回序列对应的资源维度（cpu/memory/disk）；非饱和指标返回空。
func saturatedAspect(metric string) string {
	aspect, _ := saturationMetrics[strings.ToLower(strings.TrimSpace(metric))]
	return aspect
}
