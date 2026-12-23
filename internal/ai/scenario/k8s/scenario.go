// Package k8s 实现 Kubernetes / CCE 工作负载告警诊断场景：
// 覆盖无云指标 namespace 的 pod/host 告警与 SYS.CCE/AGT.CCE 命名空间告警。
// 场景知识：Pod/节点/集群告警只确认工作负载或节点异常状态；OOM、探针失败、
// 调度/镜像/网络/配置等驱动因必须由指标、日志、trace、拓扑、K8s 事件与变更确认。
package k8s

import (
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
)

const (
	scenarioCode   = "k8s"
	matchBaseScore = 60
)

const (
	gapToolMetricsQuery = "metrics.query"
	gapToolChangesQuery = "changes.query"
	gapToolLogsQuery    = "logs.query"
	gapToolTraceQuery   = "trace.query"
	gapToolTopologyGet  = "topology.get"
)

var primaryNamespaces = map[string]bool{
	"SYS.CCE": true,
	"AGT.CCE": true,
}

var primaryResourceTypes = map[string]bool{
	"pod":         true,
	"container":   true,
	"deployment":  true,
	"statefulset": true,
	"daemonset":   true,
	"node":        true,
	"host":        true,
}

// Scenario 实现 engine.Scenario 的 Kubernetes/CCE 告警场景。
type Scenario struct{}

func New() *Scenario { return &Scenario{} }

func (s *Scenario) Code() string { return scenarioCode }

func (s *Scenario) Match(subject engine.DiagnosisSubject) int {
	namespace, _ := splitMetricCode(subject.MetricCode)
	if namespace == "" && subject.Labels != nil {
		namespace = strings.TrimSpace(subject.Labels["ces_namespace"])
	}
	namespaceHit := primaryNamespaces[strings.ToUpper(strings.TrimSpace(namespace))]
	typeHit := primaryResourceTypes[strings.ToLower(strings.TrimSpace(subject.ResourceType))]
	if !namespaceHit && !typeHit {
		return 0
	}
	score := matchBaseScore
	if namespaceHit {
		score += 15
	}
	if typeHit {
		score += 10
	}
	return score
}

func splitMetricCode(code string) (string, string) {
	parts := strings.SplitN(strings.TrimSpace(code), "/", 2)
	if len(parts) != 2 {
		return "", ""
	}
	return parts[0], parts[1]
}

func normalizedMetric(metric string) string {
	return strings.ToLower(strings.TrimSpace(metric))
}

func (s *Scenario) EvidencePlan(engine.DiagnosisSubject) []engine.EvidenceRequirement {
	return []engine.EvidenceRequirement{
		{Type: "metrics", Required: true, Reason: "K8s/CCE 告警主指标或事件状态是确认工作负载异常的基础", GapTool: gapToolMetricsQuery},
		{Type: "resource_saturation", Required: false, Reason: "节点/Pod CPU、内存、磁盘指标帮助判断资源压力", GapTool: gapToolMetricsQuery},
		{Type: "metric_periodicity", Required: false, Reason: "同指标 14 天逐小时画像判断异常是周期任务还是持续故障", GapTool: gapToolMetricsQuery},
		{Type: "recent_changes", Required: false, Reason: "告警前 24 小时发布/配置/扩缩容变更帮助识别变更引入的问题", GapTool: gapToolChangesQuery},
		{Type: "application_log", Required: false, Reason: "应用日志佐证 OOM、探针失败、启动异常或 5xx", GapTool: gapToolLogsQuery},
		{Type: "trace", Required: false, Reason: "调用链佐证入口错误率与时延异常", GapTool: gapToolTraceQuery},
		{Type: "topology", Required: false, Reason: "服务依赖拓扑帮助判断受影响上下游范围", GapTool: gapToolTopologyGet},
		{Type: "cmdb_topology", Required: false, Reason: "CMDB 资源关系提供告警资源的依赖上下游与可信度溯源"},
	}
}

func (s *Scenario) PromptAppendix() string {
	return "Kubernetes/CCE 诊断约束：Pod/节点/集群告警只确认工作负载或节点异常状态；" +
		"OOMKilled、探针失败、调度失败、镜像拉取失败、节点压力、网络策略或配置变更等驱动因必须由容器状态、K8s 事件、指标、日志、trace、拓扑与变更证据确认；" +
		"事件型告警窗口内可能没有样本点，不得臆造重启次数、峰值或影响范围；" +
		"不得建议直接删除 Pod、重启节点或修改生产配置，任何变更只能生成待人工确认的处置计划。"
}
