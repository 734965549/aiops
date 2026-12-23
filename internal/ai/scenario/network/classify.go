package network

import (
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

// Classify 做保守的确定性分类：只确认网络资源指标越限或告警事件存在，
// 不臆断流量来源、路由/安全组配置或对端故障等驱动因。
func (s *Scenario) Classify(_ []engine.Fact, items []engine.Evidence) *engine.RootCause {
	series, evidenceID := primarySeries(items)
	if series == nil {
		return nil
	}
	if len(series.Points) == 0 {
		return &engine.RootCause{
			Code:        "network_resource_alert_event",
			Confidence:  "medium",
			Summary:     fmt.Sprintf("网络资源指标 %s 告警事件已确认触发；窗口内未返回可查询样本点，流量来源、配置变化或对端故障等驱动因仍需日志、trace、拓扑与变更证据确认", series.Metric),
			EvidenceIDs: []string{evidenceID},
		}
	}
	hit, direction := ruleConditionHit(series)
	if !hit || direction != "high" || !isHighWatermarkOperator(series.Operator) {
		return nil
	}
	code := "network_metric_breach"
	summary := fmt.Sprintf("网络资源指标 %s 峰值 %g%s %s %g%s；已确认资源指标越过规则阈值，流量突增、容量不足、攻击、配置变化或对端状态等驱动因仍需日志、trace、拓扑与变更证据确认",
		series.Metric, *series.Peak, displayUnit(series.Unit), highThresholdPhrase(series.Operator), *series.Threshold, displayUnit(series.Unit))
	switch {
	case isCapacityMetric(series.Metric):
		code = "network_capacity_saturation"
	case isLatencyMetric(series.Metric):
		code = "network_latency_high"
	case isLossMetric(series.Metric):
		code = "network_packet_loss_or_error"
	}
	return &engine.RootCause{Code: code, Confidence: "high", Summary: summary, EvidenceIDs: []string{evidenceID}}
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
