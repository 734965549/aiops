package dcs

import (
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

// Classify 做保守的确定性分类：只确认内存/CPU 使用率越限状态，
// 不臆造 key 分布、慢命令或热点访问等驱动因。
func (s *Scenario) Classify(_ []engine.Fact, items []engine.Evidence) *engine.RootCause {
	series, evidenceID := primarySeries(items)
	if series == nil {
		return nil
	}
	if spec, ok := eventSpecOf(series.Metric); ok {
		return &engine.RootCause{
			Code:        spec.Code,
			Confidence:  "high",
			Summary:     fmt.Sprintf("%s告警已确认触发（%s）；事件本身不证明切换原因、节点状态或业务影响，具体驱动因仍需节点状态、慢日志、连接与变更证据确认", spec.Label, series.Metric),
			EvidenceIDs: []string{evidenceID},
		}
	}
	if !isHighWatermarkOperator(series.Operator) || series.Threshold == nil || series.Peak == nil || !highWatermarkBreached(series) {
		return nil
	}
	code := ""
	summary := ""
	switch primaryAspect(series.Metric) {
	case "memory":
		code = "dcs_memory_saturation"
		summary = fmt.Sprintf("DCS 内存使用率指标 %s 峰值 %g%s %s %g%s；已确认内存使用率越过规则阈值，key 数量增长或大 key、未设置 TTL、内存碎片、淘汰策略与实例规格不足等驱动因仍需 keyspace、慢日志、连接数与业务证据确认",
			series.Metric, *series.Peak, displayUnit(series.Unit), highThresholdPhrase(series.Operator), *series.Threshold, displayUnit(series.Unit))
	case "cpu":
		code = "dcs_cpu_saturation"
		summary = fmt.Sprintf("DCS CPU 使用率指标 %s 峰值 %g%s %s %g%s；已确认 CPU 使用率越过规则阈值，热点 key 访问、慢命令、连接并发上升或实例规格不足等驱动因仍需命令统计、慢日志、连接与业务证据确认",
			series.Metric, *series.Peak, displayUnit(series.Unit), highThresholdPhrase(series.Operator), *series.Threshold, displayUnit(series.Unit))
	}
	if code == "" {
		return nil
	}
	return &engine.RootCause{Code: code, Confidence: "high", Summary: summary, EvidenceIDs: []string{evidenceID}}
}

func isHighWatermarkOperator(operator string) bool {
	switch strings.TrimSpace(operator) {
	case ">", ">=":
		return true
	default:
		return false
	}
}

func highWatermarkBreached(series *evidence.MetricEvidence) bool {
	if series == nil || series.Peak == nil || series.Threshold == nil {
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
			if !isPrimaryMetric(series.Metric) {
				continue
			}
			evidenceID := firstEvidenceID(series, result, item)
			key := evidenceID + "|" + normalizedMetric(series.Metric) + "|" + labelsKey(series.Labels)
			if seen[key] {
				continue
			}
			seen[key] = true
			return series, evidenceID
		}
	}
	return nil, ""
}

func labelsKey(labels map[string]string) string {
	if len(labels) == 0 {
		return ""
	}
	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	out := ""
	for _, key := range keys {
		out += key + "=" + labels[key] + ";"
	}
	return out
}
