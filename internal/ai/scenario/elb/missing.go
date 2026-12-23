package elb

import "github.com/734965549/aiops/internal/ai/engine"

// Evidence 是缺失证据推导的场景自含证据视图。
type Evidence struct {
	Type    string
	Purpose string
	Status  string
}

// MissingEvidence 派生 ELB 诊断的缺失证据列表，与 EvidencePlan 同源。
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

func evidenceSatisfied(items []Evidence, reqType string) bool {
	for _, item := range items {
		if item.Status != "ok" {
			continue
		}
		switch reqType {
		case "metrics":
			if item.Type == "metrics" && (item.Purpose == "alert_metric" || item.Purpose == "") {
				return true
			}
		case "resource_saturation":
			if item.Purpose == "resource_saturation" || item.Type == "resource_saturation" {
				return true
			}
		case "metric_periodicity":
			if item.Purpose == "metric_periodicity" || item.Type == "metric_periodicity" {
				return true
			}
		case "topology":
			// ELB 的关联资源拓扑由 CMDB 一跳资源关系（ELB → VPC/ECS）承载，
			// cmdb_topology 已采集时不再把 observability 服务调用拓扑重复计为缺失。
			if item.Type == "topology" || item.Type == "cmdb_topology" {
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
