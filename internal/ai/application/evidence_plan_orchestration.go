package application

import (
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/scenario/hostsat"
	"github.com/734965549/aiops/internal/ai/scenario/pglongtx"
)

// scenarioCompanionSpecs 是批次 3.7b 计划驱动采集编排的核心分发：
// 按告警选择场景——计划声明 resource_saturation 且场景导出伴随规格时
// 返回采集规格；否则返回 nil（generic 无规格/无告警/场景不适用）。
// chat 与 analyze 两路同源，ECS 主机伴随与 RDS 伴随统一接入。
func scenarioCompanionSpecs(alert *AlertContext) []resourceSaturationMetricSpec {
	if alert == nil {
		return nil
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
		return nil
	}
	// 计划驱动：场景未在 EvidencePlan 声明 resource_saturation 需求时不采集——
	// 采集行为与场景声明的证据需求严格一致（3.7b 核心语义）。
	declared := false
	for _, req := range scenario.EvidencePlan(subject) {
		if req.Type == "resource_saturation" {
			declared = true
			break
		}
	}
	if !declared {
		return nil
	}
	switch scenario.Code() {
	case "pglongtx":
		specs := pglongtx.CompanionMetrics()
		out := make([]resourceSaturationMetricSpec, 0, len(specs))
		for _, spec := range specs {
			out = append(out, resourceSaturationMetricSpec{Aspect: spec.Aspect, Metric: spec.Metric})
		}
		return out
	case "hostsat":
		alertMetric := strings.TrimSpace(alert.Labels["metric_name"])
		if alertMetric == "" {
			alertMetric = evidenceAnnotationString(alert.Annotations, "ces_metric_name")
		}
		specs := hostsat.CompanionMetrics(alertMetric)
		out := make([]resourceSaturationMetricSpec, 0, len(specs))
		for _, spec := range specs {
			out = append(out, resourceSaturationMetricSpec{Aspect: spec.Aspect, Metric: spec.Metric})
		}
		return out
	}
	return nil
}
