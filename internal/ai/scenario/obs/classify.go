package obs

import (
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

// Classify 事件型指标只确认告警事件存在；时延指标只在高水位命中时确认越限。
func (s *Scenario) Classify(_ []engine.Fact, items []engine.Evidence) *engine.RootCause {
	series, evidenceID := primarySeries(items)
	if series == nil {
		return nil
	}
	metric := normalizedMetric(series.Metric)
	if spec, ok := eventMetrics[metric]; ok {
		return &engine.RootCause{
			Code:        spec.Code,
			Confidence:  "high",
			Summary:     fmt.Sprintf("%s告警已确认触发（%s）；该指标为 CES 事件型指标，事件本身不证明操作是否预期、权限变更是否合规或影响范围，仍需变更记录、工单与访问日志证据确认", spec.Label, series.Metric),
			EvidenceIDs: []string{evidenceID},
		}
	}
	code, ok := latencyMetrics[metric]
	if !ok || !isHighWatermarkOperator(series.Operator) || series.Threshold == nil || series.Peak == nil || !highWatermarkBreached(series) {
		return nil
	}
	return &engine.RootCause{
		Code:        code,
		Confidence:  "high",
		Summary:     fmt.Sprintf("OBS 指标 %s 峰值 %g%s %s %g%s；已确认对象存储请求时延指标越限，存储侧负载、热点对象、网络或业务访问突增等驱动因仍需指标、日志与变更证据确认", series.Metric, *series.Peak, displayUnit(series.Unit), highThresholdPhrase(series.Operator), *series.Threshold, displayUnit(series.Unit)),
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
			metric := normalizedMetric(series.Metric)
			_, isEvent := eventMetrics[metric]
			_, isLatency := latencyMetrics[metric]
			if !isEvent && !isLatency && !isOBSMetric(metric) {
				continue
			}
			return series, firstEvidenceID(series, result, item)
		}
	}
	return nil, ""
}
