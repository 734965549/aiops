package application

import (
	"context"
	"fmt"

	"github.com/734965549/aiops/pkg/logger"
)

// 周期画像长窗查询（证据完备性 P1-6，design L10）：
// 诊断链对告警指标追加同指标 7-30 天长窗查询，hourly 粒度统计
// breach_by_hour/breach_days/breach_top_hours——“是否周期性发生”由此回答，
// 而非靠模型从短窗曲线猜测。窗口时长取 14 天：覆盖两个完整周周期，
// 336 点远低于 1440 点上限；period=3600 满足长窗约束（AllowLongWindow 采集器已带）。
const (
	metricPeriodicityWindowSeconds = 14 * 24 * 3600
	metricPeriodicityPeriodSeconds = 3600
	// EvidencePurposeMetricPeriodicity 是周期画像证据的用途标注（与 alert_metric/
	// resource_saturation 同一用途区分语义——同类型多份证据靠用途选择）。
	EvidencePurposeMetricPeriodicity = "metric_periodicity"
)

// scenarioDeclaresMetricPeriodicity 判定场景 EvidencePlan 是否声明周期画像需求
// （与 recent_changes/resource_saturation 同一计划驱动纪律：未声明不采集）。
func scenarioDeclaresMetricPeriodicity(alert *AlertContext) bool {
	return scenarioDeclaresEvidenceType(alert, "metric_periodicity")
}

// collectMetricPeriodicityEvidence 采集同指标 14 天 hourly 周期画像。
// 主指标证据必须已成功：坐标/维度推导与主查询同源，主查询失败意味着长窗查询
// 通常同样失败，不浪费证据链预算。返回结果与观测；前置不满足时均为 nil。
func collectMetricPeriodicityEvidence(
	ctx context.Context,
	collector MetricEvidencePort,
	store EvidenceSnapshotStore,
	userID string,
	alert *AlertContext,
	primary *MetricEvidenceResult,
	opts evidenceSnapshotOptions,
) (*MetricEvidenceResult, *ChatObservation) {
	if collector == nil || alert == nil || primary == nil || primary.Status != EvidenceStatusOK {
		return nil, nil
	}
	if !scenarioDeclaresMetricPeriodicity(alert) {
		return nil, nil
	}
	query, skip := deriveMetricEvidenceQuery(alert)
	if skip != "" {
		return nil, nil
	}
	if primary.WindowEnd > 0 {
		query.To = primary.WindowEnd
	}
	if query.To <= 0 {
		return nil, nil
	}
	query.From = query.To - metricPeriodicityWindowSeconds
	if query.From >= query.To {
		return nil, nil
	}
	query.Period = metricPeriodicityPeriodSeconds
	result, err := collector.Collect(ctx, userID, query)
	if err != nil {
		logger.From(ctx).Warn("ai metric periodicity evidence failed", logger.Error(err))
		result = &MetricEvidenceResult{Status: EvidenceStatusError, Reason: "evidence_collect_failed"}
	}
	if result != nil && result.Purpose == "" {
		result.Purpose = EvidencePurposeMetricPeriodicity
	}
	result = finalizeMetricEvidence(ctx, store, query, result, opts)
	obs := buildMetricEvidenceObservation(query, result)
	obs.Summary = fmt.Sprintf("周期画像长窗证据 %s（%s，14 天 hourly）", result.Status, chatMetricDisplay(query.Metric))
	if dataMap := obs.Data; dataMap != nil {
		dataMap["purpose"] = EvidencePurposeMetricPeriodicity
	}
	return result, obs
}

// appendMetricPeriodicityEvidence 是 Chat 诊断链周期画像采集步骤。
// 长窗查询阈值/操作符与告警同一口径（派生自同一告警），breach 统计按小时粒度
// 呈现本地时段画像。失败/降级如实呈现为观测状态，不阻断诊断主链。
func (s *ChatService) appendMetricPeriodicityEvidence(
	ctx context.Context,
	userID string,
	alert *AlertContext,
	data *chatContextData,
	appendObs func(ChatObservation),
) {
	if s.evidence == nil || alert == nil || data == nil {
		return
	}
	// 主指标证据未成功采集时跳过由 collectMetricPeriodicityEvidence 统一判定。
	obsAuth := s.checkTool(ctx, userID, chatToolMetricsQuery)
	if !obsAuth.Allowed {
		return
	}
	result, periodicityObs := collectMetricPeriodicityEvidence(ctx, s.evidence, s.evidenceSnapshots, userID, alert, data.Evidence, evidenceSnapshotOptions{
		MaxPointsPerSeries: chatMetricPromptMaxPoints,
		MaxBytes:           s.evidencePayloadMaxBytes,
		Timezone:           s.timezone,
	})
	if periodicityObs == nil {
		return
	}
	if appendObs != nil {
		appendObs(*periodicityObs)
	}
	for _, env := range envelopesFromMetricEvidence(result, EvidencePurposeMetricPeriodicity) {
		appendEvidenceEnvelope(data, env)
	}
}
