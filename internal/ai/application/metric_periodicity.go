package application

import (
	"context"
	"fmt"

	"github.com/734965549/aiops/internal/ai/engine"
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
//（与 recent_changes/resource_saturation 同一计划驱动纪律：未声明不采集）。
func scenarioDeclaresMetricPeriodicity(alert *AlertContext) bool {
	if alert == nil {
		return false
	}
	subject := engine.DiagnosisSubject{
		AlertID:      alert.ID,
		AlertName:    alert.Name,
		ResourceType: alert.ResourceType,
		ResourceName: alert.ResourceName,
		Labels:       alert.Labels,
		MetricCode:   metricCodeFromAlert(alert),
	}
	scenario := engine.SelectScenario(subject)
	if scenario == nil {
		return false
	}
	for _, req := range scenario.EvidencePlan(subject) {
		if req.Type == "metric_periodicity" {
			return true
		}
	}
	return false
}

// appendMetricPeriodicityEvidence 是诊断链周期画像采集步骤：
// 主指标证据采集成功后，对同一指标发起长窗查询并作为独立证据信封进入上下文。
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
	if !scenarioDeclaresMetricPeriodicity(alert) {
		return
	}
	// 主指标证据未成功采集时跳过：坐标/维度推导与主查询同源，
	// 主查询失败意味着长窗查询注定同样失败，不浪费链预算。
	primary := data.Evidence
	if primary == nil || primary.Status != EvidenceStatusOK {
		return
	}
	query, skip := deriveMetricEvidenceQuery(alert)
	if skip != "" {
		return
	}
	if primary.WindowEnd > 0 {
		query.To = primary.WindowEnd
	}
	if query.To <= 0 {
		return
	}
	query.From = query.To - metricPeriodicityWindowSeconds
	if query.From >= query.To {
		return
	}
	query.Period = metricPeriodicityPeriodSeconds
	obs := s.checkTool(ctx, userID, chatToolMetricsQuery)
	if !obs.Allowed {
		return
	}
	result, err := s.evidence.Collect(ctx, userID, query)
	if err != nil {
		logger.From(ctx).Warn("ai chat metric periodicity evidence failed", logger.Error(err))
		result = &MetricEvidenceResult{Status: EvidenceStatusError, Reason: "evidence_collect_failed"}
	}
	result = finalizeMetricEvidence(ctx, s.evidenceSnapshots, query, result, evidenceSnapshotOptions{
		MaxPointsPerSeries: chatMetricPromptMaxPoints,
		MaxBytes:           s.evidencePayloadMaxBytes,
		Timezone:           s.timezone,
	})
	if appendObs != nil {
		periodicityObs := buildMetricEvidenceObservation(query, result)
		periodicityObs.Summary = fmt.Sprintf("周期画像长窗证据 %s（%s，14 天 hourly）", result.Status, chatMetricDisplay(query.Metric))
		if dataMap := periodicityObs.Data; dataMap != nil {
			dataMap["purpose"] = EvidencePurposeMetricPeriodicity
		}
		appendObs(*periodicityObs)
	}
	for _, env := range envelopesFromMetricEvidence(result, EvidencePurposeMetricPeriodicity) {
		appendEvidenceEnvelope(data, env)
	}
}
