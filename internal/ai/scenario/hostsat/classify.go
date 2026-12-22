package hostsat

import (
	"fmt"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

// 主机饱和确定性分类（adr 决策 4）。与 PG 的语义对齐：
// confirmed 的是"哪个资源以何种模式饱和"这一状态——负载驱动因
// （进程/流量/定时任务）指标证据无法确定，陈述中必须保持未定。
// 饱和度本身不是根因：扩容建议只在持续型模式下成立。

// Classify 实现 engine.Scenario；按告警指标维度与越限模式分类。
func (s *Scenario) Classify(_ []engine.Fact, items []engine.Evidence) *engine.RootCause {
	aspect, series, evidenceID := primarySaturatedSeries(items)
	if aspect == "" || series == nil {
		return nil
	}
	pattern := "模式未知"
	if series.BreachDurationSeconds > 0 {
		pattern, _ = classifyPattern(series)
	}
	summary := fmt.Sprintf("已确认主机 %s 饱和（%s）：峰值 %g%s %s %g%s",
		aspectLabel(aspect), pattern, valueOf(series.Peak), displayUnit(series.Unit),
		highUtilizationThresholdPhrase(series.Operator), valueOf(series.Threshold), displayUnit(series.Unit))
	if series.BreachDays > 1 {
		summary += fmt.Sprintf("，跨 %d 个自然日反复出现", series.BreachDays)
	}
	summary += "；负载驱动因（进程/流量/定时任务）未定，需进程级证据确认"
	return &engine.RootCause{
		Code:        aspect + "_saturation",
		Confidence:  "high",
		Summary:     summary,
		EvidenceIDs: []string{evidenceID},
	}
}

func aspectLabel(aspect string) string {
	switch aspect {
	case "cpu":
		return "CPU"
	case "memory":
		return "内存"
	case "disk":
		return "磁盘"
	}
	return aspect
}

func valueOf(v *float64) float64 {
	if v == nil {
		return 0
	}
	return *v
}

// primarySaturatedSeries 在证据集合中找首个越限的饱和指标序列。
// 优先告警指标所属维度；多维度同时越限时按峰值超出比例取最高。
func primarySaturatedSeries(items []engine.Evidence) (string, *evidence.MetricEvidence, string) {
	var best *evidence.MetricEvidence
	bestAspect := ""
	bestEvidenceID := ""
	bestRatio := 0.0
	for _, item := range items {
		if item.Status != "ok" {
			continue
		}
		// 伴随/进程/周期画像证据只解释上下文，不能替代告警主指标参与
		// 饱和状态分类；否则伴随维度或 14 天聚合会劫持根因代码与证据锚点。
		if item.Purpose == "resource_saturation" || item.Purpose == "process_metrics" || item.Purpose == "metric_periodicity" {
			continue
		}
		result := metricPayload(item.Payload)
		if result == nil {
			continue
		}
		for i := range result.Metrics {
			series := &result.Metrics[i]
			aspect := saturatedAspect(series.Metric)
			if aspect == "" || series.Threshold == nil || series.Peak == nil || *series.Threshold <= 0 {
				continue
			}
			if !highUtilizationBreach(series) {
				continue
			}
			ratio := *series.Peak / *series.Threshold
			if ratio > bestRatio {
				bestRatio = ratio
				best = series
				bestAspect = aspect
				bestEvidenceID = firstEvidenceID(series, result, item)
			}
		}
	}
	return bestAspect, best, bestEvidenceID
}
