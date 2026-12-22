package rdsconn

import (
	"fmt"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

// Classify 做保守的确定性分类：只确认“连接使用率已越限”这个状态。
// 连接泄漏、业务流量增长、连接池配置或 max_connections 不匹配等驱动因
// 需要会话、参数、连接池指标等额外证据；证据不足时一律保持未定，不由平台臆断。
func (s *Scenario) Classify(_ []engine.Fact, items []engine.Evidence) *engine.RootCause {
	series, evidenceID := connectionSeries(items)
	if series == nil || !connectionMetricBreached(series) {
		return nil
	}
	summary := fmt.Sprintf("连接使用率指标已确认越限：峰值 %g%s %s %g%s；连接使用率升高是状态，连接泄漏、流量增长、连接池配置或实例参数等驱动因仍需会话、连接池与参数证据确认",
		*series.Peak, displayUnit(series.Unit), connectionThresholdPhrase(series.Operator), *series.Threshold, displayUnit(series.Unit))
	return &engine.RootCause{
		Code:        "rds_connection_saturation",
		Confidence:  "high",
		Summary:     summary,
		EvidenceIDs: []string{evidenceID},
	}
}

func connectionSeries(items []engine.Evidence) (*evidence.MetricEvidence, string) {
	seen := map[string]bool{}
	for _, item := range items {
		if item.Status != "ok" {
			continue
		}
		// 伴随/周期画像证据只解释上下文，不能替代告警主指标确认连接使用率越限。
		if item.Purpose != "" && item.Purpose != "alert_metric" {
			continue
		}
		result := metricPayload(item.Payload)
		if result == nil {
			continue
		}
		for i := range result.Metrics {
			series := &result.Metrics[i]
			if !isConnectionUsageMetric(series.Metric) {
				continue
			}
			evidenceID := firstNonEmpty(series.EvidenceID, result.EvidenceID, item.EvidenceID)
			key := evidenceID + "|" + series.Metric + "|" + labelsFingerprint(series.Labels)
			if seen[key] {
				continue
			}
			seen[key] = true
			if series.Threshold != nil && series.Peak != nil && connectionMetricBreached(series) {
				return series, evidenceID
			}
		}
	}
	return nil, ""
}
