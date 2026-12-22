package hostsat

import (
	"github.com/734965549/aiops/internal/ai/engine"
)

// Evidence 是缺失证据推导的场景自含证据视图（adr 决策 4：场景知识归
// 场景包，导出函数消费场景自含类型）。只保留判定采集覆盖所需的最小投影：
// engine.Evidence 已携带 Purpose；此处单列是为了保持场景包自含投影，
// 告警主指标与伴随饱和度同为 metrics 类型、只能靠用途区分。
type Evidence struct {
	Type    string
	Purpose string
	Status  string
}

// MissingEvidence 派生主机饱和诊断的缺失证据列表（单一实现，与
// EvidencePlan 同源：计划声明什么需求，缺失推导就检验什么覆盖，
// 不维护第二份类型清单）。键名与计划类型一致，顺序按计划声明序。
// 进程级指标由 W10b 采集编排接入但受进程监控配置与 agent 语义限制；
// 未接入/未覆盖时必须显式缺失，不得把负证据解释成“没有高负载进程”。
// 变更源自批次 W10a 起由采集编排接入：include_changes 门控（analyze）或
// EvidencePlan 驱动（chat）；证据通道 ok 即覆盖，窗口内零变更是有意义的阴性发现。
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

// evidenceSatisfied 判定一条计划需求是否被已采集证据满足：
// 只有 status=ok 的证据算覆盖（error/permission_denied 均为缺失）。
func evidenceSatisfied(items []Evidence, reqType string) bool {
	for _, item := range items {
		if item.Status != "ok" {
			continue
		}
		switch reqType {
		case "metrics":
			// 告警主指标是饱和确认的基础：伴随饱和度证据不能顶替。
			if item.Type == "metrics" && (item.Purpose == "alert_metric" || item.Purpose == "") {
				return true
			}
		case "resource_saturation":
			if item.Purpose == "resource_saturation" || item.Type == "resource_saturation" {
				return true
			}
		case "process_metrics", "metric_periodicity":
			// 这两类都是 CES 指标载荷：信封 Type 保持 metrics 以前端按指标渲染，
			// Purpose 表达证据族；同时兼容显式使用证据族作为 Type 的旧测试/集成。
			if item.Purpose == reqType || item.Type == reqType {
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
