package rdsconn

import "github.com/734965549/aiops/internal/ai/engine"

// Evidence 是缺失证据推导的场景自含证据视图。engine.Evidence 已携带 Purpose；此处单列是为了保持场景包自含投影，
// 告警主指标、伴随指标与周期画像同为 metrics 类型，只能靠用途区分。
type Evidence struct {
	Type    string
	Purpose string
	Status  string
}

// MissingEvidence 派生连接使用率诊断的缺失证据列表。实现与 EvidencePlan 同源：
// 计划声明什么需求，缺失推导就检验什么覆盖，不维护第二份类型清单。
func MissingEvidence(items []Evidence) []string {
	out := []string{}
	for _, req := range (&Scenario{}).EvidencePlan(engine.DiagnosisSubject{}) {
		if evidenceSatisfied(items, req.Type) {
			continue
		}
		out = append(out, req.Type)
	}
	return out
}

// evidenceSatisfied 判定一条计划需求是否被已采集证据满足；
// 只有 status=ok 的证据算覆盖（error/permission_denied/skipped 均为缺失）。
func evidenceSatisfied(items []Evidence, reqType string) bool {
	for _, item := range items {
		if item.Status != "ok" {
			continue
		}
		switch reqType {
		case "metrics":
			// 告警主指标是连接饱和状态确认的基础；伴随指标或周期画像不能顶替。
			if item.Type == "metrics" && (item.Purpose == "alert_metric" || item.Purpose == "") {
				return true
			}
		case "resource_saturation":
			if item.Purpose == "resource_saturation" || item.Type == "resource_saturation" {
				return true
			}
		case "metric_periodicity":
			if item.Purpose == "metric_periodicity" {
				return true
			}
		default:
			if item.Type == reqType {
				return true
			}
		}
	}
	return false
}
