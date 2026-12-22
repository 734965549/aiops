package application

import (
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/scenario/dcs"
	"github.com/734965549/aiops/internal/ai/scenario/dms"
	"github.com/734965549/aiops/internal/ai/scenario/ecsproc"
	"github.com/734965549/aiops/internal/ai/scenario/elb"
	"github.com/734965549/aiops/internal/ai/scenario/hostsat"
	"github.com/734965549/aiops/internal/ai/scenario/pglongtx"
	"github.com/734965549/aiops/internal/ai/scenario/rdsconn"
	"github.com/734965549/aiops/internal/ai/scenario/rdsinst"
)

// diagnosisSubjectFromAlert 将告警上下文转换为诊断主体；场景选择、
// 采集门控与提示词线索必须使用同一主体构造，避免标签口径漂移。
func diagnosisSubjectFromAlert(alert *AlertContext) engine.DiagnosisSubject {
	if alert == nil {
		return engine.DiagnosisSubject{}
	}
	return engine.DiagnosisSubject{
		AlertID:      alert.ID,
		AlertName:    alert.Name,
		ResourceType: alert.ResourceType,
		ResourceName: alert.ResourceName,
		Labels:       alert.Labels,
		MetricCode:   metricCodeFromAlert(alert),
	}
}

// scenarioDeclaresEvidenceType 判断告警所选场景的 EvidencePlan 是否声明某证据类型。
// postgres 自动采集、伴随采集与缺口语义都必须以场景计划为唯一依据，
// 避免重新退化为按 metric_name 硬编码。
func scenarioDeclaresEvidenceType(alert *AlertContext, evidenceType string) bool {
	if alert == nil {
		return false
	}
	subject := diagnosisSubjectFromAlert(alert)
	scenario := engine.SelectScenario(subject)
	if scenario == nil {
		return false
	}
	for _, req := range scenario.EvidencePlan(subject) {
		if req.Type == evidenceType {
			return true
		}
	}
	return false
}

// scenarioCompanionSpecs 是批次 3.7b 计划驱动采集编排的核心分发：
// 按告警选择场景——计划声明 resource_saturation 且场景导出伴随规格时
// 返回采集规格；否则返回 nil（generic 无规格/无告警/场景不适用）。
// chat 与 analyze 两路同源，ECS 主机伴随与 RDS 伴随统一接入。
func scenarioCompanionSpecs(alert *AlertContext) []resourceSaturationMetricSpec {
	if alert == nil {
		return nil
	}
	subject := diagnosisSubjectFromAlert(alert)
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
	case "rdsconn":
		specs := rdsconn.CompanionMetrics()
		out := make([]resourceSaturationMetricSpec, 0, len(specs))
		for _, spec := range specs {
			out = append(out, resourceSaturationMetricSpec{Aspect: spec.Aspect, Metric: spec.Metric})
		}
		return out
	case "hostsat":
		alertMetric := strings.TrimSpace(alert.Labels["metric_name"])
		if alertMetric == "" {
			alertMetric = strings.TrimSpace(alert.Labels["ces_metric_name"])
		}
		if alertMetric == "" {
			alertMetric = evidenceAnnotationString(alert.Annotations, "ces_metric_name")
		}
		alertNamespace := strings.TrimSpace(alert.Labels["ces_namespace"])
		if alertNamespace == "" {
			alertNamespace = evidenceAnnotationString(alert.Annotations, "ces_namespace")
		}
		// 与主指标取数同一身份归一化：AGT mem_util 实际会按 mem_usedPercent
		// 查询，伴随采集不得再把同一指标重复采一遍；SYS 原生 mem_util 不归一化，
		// 仍保留 AGT mem_usedPercent 作为跨层互证。
		_, normalizedMetric := normalizeECSMetricIdentity(alertNamespace, alertMetric)
		specs := hostsat.CompanionMetrics(normalizedMetric)
		out := make([]resourceSaturationMetricSpec, 0, len(specs))
		for _, spec := range specs {
			out = append(out, resourceSaturationMetricSpec{
				Aspect: spec.Aspect, Metric: spec.Metric, Namespace: spec.Namespace,
				DimensionKeys: append([]string(nil), spec.DimensionKeys...), Period: spec.Period,
			})
		}
		return out
	case "elb":
		alertMetric := strings.TrimSpace(alert.Labels["metric_name"])
		if alertMetric == "" {
			alertMetric = strings.TrimSpace(alert.Labels["ces_metric_name"])
		}
		if alertMetric == "" {
			alertMetric = evidenceAnnotationString(alert.Annotations, "ces_metric_name")
		}
		specs := elb.CompanionMetrics(alertMetric)
		out := make([]resourceSaturationMetricSpec, 0, len(specs))
		for _, spec := range specs {
			out = append(out, resourceSaturationMetricSpec{
				Aspect: spec.Aspect, Metric: spec.Metric, Namespace: spec.Namespace,
				DimensionKeys: append([]string(nil), spec.DimensionKeys...), Period: spec.Period,
			})
		}
		return out
	case "dms":
		alertMetric := strings.TrimSpace(alert.Labels["metric_name"])
		if alertMetric == "" {
			alertMetric = strings.TrimSpace(alert.Labels["ces_metric_name"])
		}
		if alertMetric == "" {
			alertMetric = evidenceAnnotationString(alert.Annotations, "ces_metric_name")
		}
		specs := dms.CompanionMetrics(alertMetric)
		out := make([]resourceSaturationMetricSpec, 0, len(specs))
		for _, spec := range specs {
			out = append(out, resourceSaturationMetricSpec{
				Aspect: spec.Aspect, Metric: spec.Metric, Namespace: spec.Namespace,
				DimensionKeys: append([]string(nil), spec.DimensionKeys...), Period: spec.Period,
			})
		}
		return out
	case "dcs":
		alertMetric := strings.TrimSpace(alert.Labels["metric_name"])
		if alertMetric == "" {
			alertMetric = strings.TrimSpace(alert.Labels["ces_metric_name"])
		}
		if alertMetric == "" {
			alertMetric = evidenceAnnotationString(alert.Annotations, "ces_metric_name")
		}
		specs := dcs.CompanionMetrics(alertMetric)
		out := make([]resourceSaturationMetricSpec, 0, len(specs))
		for _, spec := range specs {
			out = append(out, resourceSaturationMetricSpec{
				Aspect: spec.Aspect, Metric: spec.Metric, Namespace: spec.Namespace, Period: spec.Period,
			})
		}
		return out
	case "rdsinst":
		alertMetric := strings.TrimSpace(alert.Labels["metric_name"])
		if alertMetric == "" {
			alertMetric = strings.TrimSpace(alert.Labels["ces_metric_name"])
		}
		if alertMetric == "" {
			alertMetric = evidenceAnnotationString(alert.Annotations, "ces_metric_name")
		}
		specs := rdsinst.CompanionMetrics(alertMetric)
		out := make([]resourceSaturationMetricSpec, 0, len(specs))
		for _, spec := range specs {
			out = append(out, resourceSaturationMetricSpec{Aspect: spec.Aspect, Metric: spec.Metric})
		}
		return out
	case "ecsproc":
		alertMetric := strings.TrimSpace(alert.Labels["metric_name"])
		if alertMetric == "" {
			alertMetric = strings.TrimSpace(alert.Labels["ces_metric_name"])
		}
		if alertMetric == "" {
			alertMetric = evidenceAnnotationString(alert.Annotations, "ces_metric_name")
		}
		specs := ecsproc.CompanionMetrics(alertMetric)
		out := make([]resourceSaturationMetricSpec, 0, len(specs))
		for _, spec := range specs {
			out = append(out, resourceSaturationMetricSpec{
				Aspect: spec.Aspect, Metric: spec.Metric, Namespace: spec.Namespace,
				DimensionKeys: append([]string(nil), spec.DimensionKeys...), Period: spec.Period,
			})
		}
		return out
	}
	return nil
}
