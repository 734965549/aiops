package evs

import (
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

// Classify 做保守的确定性分类：事件型指标只确认告警事件存在；
// performance 指标只确认高水位时延越限，不臆造存储后端或业务驱动因。
func (s *Scenario) Classify(_ []engine.Fact, items []engine.Evidence) *engine.RootCause {
	series, evidenceID := primarySeries(items)
	if series == nil {
		return nil
	}
	if spec, ok := eventSpec(series.Metric); ok {
		return &engine.RootCause{
			Code:        spec.Code,
			Confidence:  "high",
			Summary:     fmt.Sprintf("%s告警已确认触发（%s）；该指标为 CES 事件型指标，事件本身不证明操作是否符合预期、发起人或对挂载主机的影响，具体驱动因与影响范围仍需变更记录、云硬盘状态与挂载关系等证据确认", spec.Label, series.Metric),
			EvidenceIDs: []string{evidenceID},
		}
	}
	if !isPerformanceMetric(series.Metric) || !isHighWatermarkOperator(series.Operator) ||
		series.Threshold == nil || series.Peak == nil || !highWatermarkBreached(series) {
		return nil
	}
	return &engine.RootCause{
		Code:        "evs_disk_io_latency_high",
		Confidence:  "high",
		Summary:     fmt.Sprintf("云硬盘指标 %s 峰值 %g%s %s %g%s；已确认磁盘 IO 等待时延指标越限，存储后端性能、实例规格或共享盘争用、挂载主机负载与业务 IO 突增等驱动因仍需关联指标、日志与变更证据确认", series.Metric, *series.Peak, displayUnit(series.Unit), highThresholdPhrase(series.Operator), *series.Threshold, displayUnit(series.Unit)),
		EvidenceIDs: []string{evidenceID},
	}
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
