package dms

import (
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

// Classify 做保守的确定性分类：只确认分区数/消息积压/带宽使用率越限状态，
// 不臆造生产突增、消费者故障或分区倾斜等驱动因。
func (s *Scenario) Classify(_ []engine.Fact, items []engine.Evidence) *engine.RootCause {
	series, evidenceID := primarySeries(items)
	if series == nil {
		return nil
	}
	if !isHighWatermarkOperator(series.Operator) || series.Threshold == nil || series.Peak == nil || !highWatermarkBreached(series) {
		return nil
	}
	code := ""
	summary := ""
	switch primaryAspect(series.Metric) {
	case "partition_count":
		code = "dms_partition_count_high"
		summary = fmt.Sprintf("DMS 分区数指标 %s 峰值 %g%s %s %g%s；已确认分区数量越过规则阈值，分区数增长本身是状态，是否接近配额上限、存在分区倾斜或生产/消费吞吐不匹配等驱动因仍需实例规格/配额、消费组堆积与业务侧证据确认",
			series.Metric, *series.Peak, displayUnit(series.Unit), highThresholdPhrase(series.Operator), *series.Threshold, displayUnit(series.Unit))
	case "backlog":
		code = "dms_message_backlog_high"
		summary = fmt.Sprintf("DMS 消息堆积指标 %s 峰值 %g%s %s %g%s；已确认存在消息积压，生产速率突增、消费者处理变慢或下线、消费组重平衡与分区分配不均等驱动因仍需消费组 lag、实例与消费者指标、日志证据确认",
			series.Metric, *series.Peak, displayUnit(series.Unit), highThresholdPhrase(series.Operator), *series.Threshold, displayUnit(series.Unit))
	case "bandwidth":
		code = "dms_bandwidth_saturation"
		summary = fmt.Sprintf("DMS 网络带宽使用率指标 %s 峰值 %g%s %s %g%s；已确认带宽使用率越限，业务流量突增、生产者/消费者吞吐变化或实例规格不足等驱动因仍需实例与业务流量证据确认",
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
