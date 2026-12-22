// Package evs 实现华为云 EVS（云硬盘）告警诊断场景。
// 场景知识：deleteVolume/extendVolume 等是 CES 事件型云硬盘指标，
// 告警只证明事件被规则触发，操作是否符合预期、发起人、对挂载主机的影响
// 必须由变更记录、云硬盘状态与挂载拓扑确认；disk_device_write_await 等
// 时延指标越限只确认存储性能状态，不臆造存储后端或业务驱动因。
package evs

import (
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
)

const (
	scenarioCode   = "evs"
	matchBaseScore = 80
)

// 缺口→工具映射的工具代码字面量。场景包不能 import application，
// 由 application 层测试机械校验每个声明值在只读工具注册表真实存在。
const (
	gapToolMetricsQuery = "metrics.query"
	gapToolChangesQuery = "changes.query"
	gapToolTopologyGet  = "topology.get"
	gapToolLogsQuery    = "logs.query"
)

type eventMetricSpec struct {
	Code  string
	Label string
}

// eventMetrics 登记 CES SYS.EVS 事件型指标（大小写不敏感）。
var eventMetrics = map[string]eventMetricSpec{
	"deletevolume": {"evs_volume_delete_event", "云硬盘删除事件"},
	"extendvolume": {"evs_volume_extend_event", "云硬盘扩容事件"},
	"resizevolume": {"evs_volume_resize_event", "云硬盘容量调整事件"},
	"attachvolume": {"evs_volume_attach_event", "云硬盘挂载事件"},
	"detachvolume": {"evs_volume_detach_event", "云硬盘卸载事件"},
	"retypevolume": {"evs_volume_retype_event", "云硬盘类型变更事件"},
}

// performanceMetrics 登记 EVS 可直接取数的性能指标（高水位语义）。
var performanceMetrics = map[string]struct{}{
	"disk_device_write_await": {},
	"disk_device_read_await":  {},
}

// Scenario 实现 engine.Scenario 的 EVS 告警场景。
type Scenario struct{}

// New 构造 EVS 场景。
func New() *Scenario { return &Scenario{} }

// Code 返回场景代码。
func (s *Scenario) Code() string { return scenarioCode }

// Match 匹配 SYS.EVS 事件型指标与磁盘 IO 等待时延指标告警。
func (s *Scenario) Match(subject engine.DiagnosisSubject) int {
	namespace, metric := splitMetricCode(subject.MetricCode)
	if namespace == "" && subject.Labels != nil {
		namespace = strings.TrimSpace(subject.Labels["ces_namespace"])
		metric = strings.TrimSpace(subject.Labels["metric_name"])
		if metric == "" {
			metric = strings.TrimSpace(subject.Labels["ces_metric_name"])
		}
	}
	if !strings.EqualFold(namespace, "SYS.EVS") || !isPrimaryMetric(metric) {
		return 0
	}
	score := matchBaseScore
	if strings.EqualFold(strings.TrimSpace(subject.ResourceType), "evs") {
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

func isPrimaryMetric(metric string) bool {
	lower := normalizedMetric(metric)
	if _, ok := eventMetrics[lower]; ok {
		return true
	}
	_, ok := performanceMetrics[lower]
	return ok
}

func eventSpec(metric string) (eventMetricSpec, bool) {
	spec, ok := eventMetrics[normalizedMetric(metric)]
	return spec, ok
}

func isEventMetric(metric string) bool {
	_, ok := eventSpec(metric)
	return ok
}

func isPerformanceMetric(metric string) bool {
	_, ok := performanceMetrics[normalizedMetric(metric)]
	return ok
}

// EvidencePlan 返回 EVS 告警证据计划。metrics 是确认事件或时延越限的基础；
// 周期画像、变更、拓扑与应用日志为可选证据，未覆盖时必须在
// diagnosis.missing_evidence 如实暴露，不得伪造。
func (s *Scenario) EvidencePlan(engine.DiagnosisSubject) []engine.EvidenceRequirement {
	return []engine.EvidenceRequirement{
		{Type: "metrics", Required: true, Reason: "EVS 告警主指标或事件状态是确认告警事件/时延越限的基础", GapTool: gapToolMetricsQuery},
		{Type: "metric_periodicity", Required: false, Reason: "同指标 14 天逐小时画像帮助判断时延越限是否周期性发生", GapTool: gapToolMetricsQuery},
		{Type: "recent_changes", Required: false, Reason: "告警前 24 小时变更帮助核对云硬盘事件或性能变化是否由预期操作引入", GapTool: gapToolChangesQuery},
		{Type: "topology", Required: false, Reason: "云硬盘与挂载 ECS 的拓扑关系帮助判断事件或时延影响的业务范围", GapTool: gapToolTopologyGet},
		{Type: "application_log", Required: false, Reason: "应用日志佐证挂载主机侧 IO 超时、文件系统错误或卷删除后的业务异常", GapTool: gapToolLogsQuery},
		{Type: "cmdb_topology", Required: false, Reason: "CMDB 织网资源关系提供告警资源的依赖上下游与可信度溯源"},
	}
}

// PromptAppendix 返回 EVS 场景知识段。
func (s *Scenario) PromptAppendix() string {
	return "EVS 诊断约束：deleteVolume/extendVolume 等是 CES 事件型云硬盘指标，" +
		"窗口内可能没有可查询样本点，只能确认告警事件存在，不得臆造事件次数、持续时长、操作发起人或影响范围；" +
		"事件本身不代表异常删除或误操作，必须结合变更记录、工单、云硬盘状态与挂载拓扑判断；" +
		"disk_device_write_await/disk_device_read_await 等时延指标越限只确认存储性能状态，不得臆造存储后端或业务驱动因；" +
		"不得建议直接删除、卸载或扩容云硬盘，任何变更只能生成待人工确认的处置计划。"
}
