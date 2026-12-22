package ecsproc

import (
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

// Classify 只在僵尸进程指标高水位命中阈值时确认进程异常状态。
func (s *Scenario) Classify(_ []engine.Fact, items []engine.Evidence) *engine.RootCause {
	series, evidenceID := primarySeries(items)
	if series == nil || !isHighWatermarkOperator(series.Operator) ||
		series.Threshold == nil || series.Peak == nil || !highWatermarkBreached(series) {
		return nil
	}
	return &engine.RootCause{
		Code:        "ecs_proc_zombie_high",
		Confidence:  "high",
		Summary:     fmt.Sprintf("ECS 僵尸进程指标 %s 峰值 %g%s %s %g%s；已确认存在未回收僵尸进程，父进程未回收子进程、应用进程管理缺陷或容器 PID 1 回收异常等驱动因仍需进程级与业务证据确认", series.Metric, *series.Peak, displayUnit(series.Unit), highThresholdPhrase(series.Operator), *series.Threshold, displayUnit(series.Unit)),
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
			if normalizedMetric(series.Metric) != "proc_zombie_count" {
				continue
			}
			return series, firstEvidenceID(series, result, item)
		}
	}
	return nil, ""
}
