package rdsinst

import (
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

// Classify 做保守确定性分类：事件型指标只确认事件存在；资源类指标只在高水位
// 方向命中阈值时确认越限状态，驱动因保持未定。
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
			Summary:     fmt.Sprintf("%s告警已确认触发（%s）；该指标为 CES 事件型指标，事件本身不证明具体驱动因、持续时长或影响范围，仍需数据库日志、会话现场、参数、日志/trace 与变更证据确认", spec.Label, series.Metric),
			EvidenceIDs: []string{evidenceID},
		}
	}
	spec, ok := metricRootCauses[metric]
	if !ok || !isHighWatermarkOperator(series.Operator) || series.Threshold == nil || series.Peak == nil || !highWatermarkBreached(series) {
		return nil
	}
	summary := fmt.Sprintf("%s指标 %s 峰值 %g%s %s %g%s；已确认指标越过规则阈值",
		spec.Label, series.Metric, *series.Peak, displayUnit(series.Unit), highThresholdPhrase(series.Operator), *series.Threshold, displayUnit(series.Unit))
	switch spec.Code {
	case "rds_disk_saturation":
		summary += "，驱动因（数据/日志增长、大对象或备份占用、清理任务失效等）仍需数据库日志、会话现场、参数与业务证据确认"
	case "rds_cpu_saturation", "rds_memory_saturation":
		summary += "，驱动因（慢查询/并发增长、连接池、实例规格或后台任务等）仍需 Top SQL、会话现场、参数与应用指标确认"
	case "rds_slow_query_high":
		summary += "，慢因（缺失索引、执行计划回归、锁等待、IO/资源瓶颈或流量变化等）仍需 Top SQL、等待事件、数据库日志、参数与变更证据确认"
	case "rds_replication_lag_high":
		summary += "，复制延迟驱动因（主库写入压力、备库回放慢、网络、DDL/大事务或备份任务等）仍需主备指标、日志与变更证据确认"
	case "rds_disk_latency_high":
		summary += "，存储时延驱动因（IO 突增、规格/存储类型、共享盘争用或慢查询等）仍需指标、数据库日志与变更证据确认"
	case "rds_lock_count_high":
		summary += "，锁数量驱动因（长事务、DDL 阻塞、业务并发或锁等待链等）仍需会话现场、锁等待与变更证据确认"
	}
	return &engine.RootCause{Code: spec.Code, Confidence: "high", Summary: summary, EvidenceIDs: []string{evidenceID}}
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
			metric := normalizedMetric(series.Metric)
			_, isEvent := eventMetrics[metric]
			_, isKnown := metricRootCauses[metric]
			if !isEvent && !isKnown && !isRDSMetric(metric) {
				continue
			}
			evidenceID := firstEvidenceID(series, result, item)
			key := evidenceID + "|" + metric + "|" + labelsKey(series.Labels)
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
