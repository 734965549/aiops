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
func (s *Scenario) DeriveFacts(items []engine.Evidence) []engine.Fact {
	facts := make([]engine.Fact, 0, 6)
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
			if fact, ok := breachFact(series, result.EvidenceID); ok {
				facts = append(facts, fact)
			}
			if fact, ok := patternFact(series, result.EvidenceID); ok {
				facts = append(facts, fact)
			}
		}
	}
	return facts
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

// breachFact 越限幅度事实：峰值、阈值、峰值时刻——均为证据直接测量值。
func breachFact(series *evidence.MetricEvidence, evidenceID string) (engine.Fact, bool) {
	if series.Threshold == nil || series.Peak == nil || *series.Peak < *series.Threshold {
		return engine.Fact{}, false
	}
	parts := []string{
		fmt.Sprintf("指标 %s 峰值 %g%s 超过阈值 %g%s", series.Metric, *series.Peak, series.Unit, *series.Threshold, series.Unit),
	}
	if series.PeakAtLocal != "" {
		parts = append(parts, "峰值时刻 "+series.PeakAtLocal)
	}
	if series.Last != nil {
		parts = append(parts, fmt.Sprintf("最新值 %g%s", *series.Last, series.Unit))
	}
	return engine.Fact{
		Kind:        "saturation_breach",
		Statement:   strings.Join(parts, "；"),
		EvidenceIDs: []string{evidenceID},
	}, true
}

// patternFact 越限模式事实：持续型/阵发型/多日反复——模式判定是平台
// 确定性推导（period 粒度），是"扩容是否成立"的关键证据。
func patternFact(series *evidence.MetricEvidence, evidenceID string) (engine.Fact, bool) {
	if series.BreachDurationSeconds <= 0 {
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

// saturatedAspect 返回序列对应的资源维度（cpu/memory/disk）；非饱和指标返回空。
func saturatedAspect(metric string) string {
	aspect, _ := saturationMetrics[strings.ToLower(strings.TrimSpace(metric))]
	return aspect
}
