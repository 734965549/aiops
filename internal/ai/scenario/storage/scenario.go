// Package storage 实现华为云存储与数据服务资源告警诊断场景：
// SFS / SFS Turbo / ES / DWS / CBR / DRS 等命名空间与资源类型的通用告警。
// 场景知识：容量/CPU/内存/IO 时延越限与事件型告警只确认资源状态，
// 业务增长、热点访问、备份/迁移任务、规格不足或配置变化等驱动因
// 必须由伴随指标、日志、trace、拓扑与变更证据确认。
package storage

import (
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
)

const (
	scenarioCode   = "storage"
	matchBaseScore = 65
)

const (
	gapToolMetricsQuery = "metrics.query"
	gapToolChangesQuery = "changes.query"
	gapToolLogsQuery    = "logs.query"
	gapToolTraceQuery   = "trace.query"
	gapToolTopologyGet  = "topology.get"
)

var primaryNamespaces = map[string]bool{
	"SYS.SFS": true,
	"SYS.ES":  true,
	"SYS.DWS": true,
	"SYS.CBR": true,
	"SYS.DRS": true,
	"SYS.CDM": true,
	"SYS.DLM": true,
}

var primaryResourceTypes = map[string]bool{
	"sfs": true, "sfsturbo": true, "sfs_turbo": true,
	"es": true, "dws": true, "cbr": true, "drs": true, "cdm": true, "dlm": true,
}

// Scenario 实现 engine.Scenario 的存储/数据服务资源告警场景。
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
		score += 5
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

func isCapacityMetric(metric string) bool {
	m := normalizedMetric(metric)
	for _, kw := range []string{"disk", "capacity", "storage", "usage", "write_bytes", "read_bytes", "file"} {
		if strings.Contains(m, kw) {
			return true
		}
	}
	return false
}

func isComputeMetric(metric string) bool {
	m := normalizedMetric(metric)
	for _, kw := range []string{"cpu", "mem"} {
		if strings.Contains(m, kw) {
			return true
		}
	}
	return false
}

func isLatencyMetric(metric string) bool {
	m := normalizedMetric(metric)
	for _, kw := range []string{"latency", "await", "ms", "delay", "slow"} {
		if strings.Contains(m, kw) {
			return true
		}
	}
	return false
}

func (s *Scenario) EvidencePlan(engine.DiagnosisSubject) []engine.EvidenceRequirement {
	return []engine.EvidenceRequirement{
		{Type: "metrics", Required: true, Reason: "存储/数据服务告警主指标是确认容量、计算或时延状态的基础", GapTool: gapToolMetricsQuery},
		{Type: "resource_saturation", Required: false, Reason: "伴随容量/CPU/内存/IO 指标帮助判断是否存在资源瓶颈伴随", GapTool: gapToolMetricsQuery},
		{Type: "metric_periodicity", Required: false, Reason: "同指标 14 天逐小时画像判断越限是周期任务还是持续异常", GapTool: gapToolMetricsQuery},
		{Type: "recent_changes", Required: false, Reason: "告警前 24 小时变更帮助识别扩容、备份、迁移或配置调整引入的异常", GapTool: gapToolChangesQuery},
		{Type: "application_log", Required: false, Reason: "应用日志佐证文件系统/数据库/备份任务侧的超时、错误或拒绝", GapTool: gapToolLogsQuery},
		{Type: "trace", Required: false, Reason: "调用链佐证告警时刻访问延迟、错误或流量变化", GapTool: gapToolTraceQuery},
		{Type: "topology", Required: false, Reason: "拓扑关系帮助判断告警资源影响的上下游范围", GapTool: gapToolTopologyGet},
		{Type: "cmdb_topology", Required: false, Reason: "CMDB 资源关系提供告警资源的依赖上下游与可信度溯源"},
	}
}

func (s *Scenario) PromptAppendix() string {
	return "存储/数据服务诊断约束：disk/capacity/usage 类指标越限只确认容量或使用率处于高位，业务增长、日志/临时文件、快照/备份、副本或规格不足等驱动因需结合伴随指标、日志与变更证据确认；" +
		"cpu/memory 类指标越限只确认计算资源压力，慢任务、查询/导入导出、规格不足等驱动因需进一步证据；" +
		"IO 时延/慢查询类指标越限只确认存储或查询性能状态，不得臆造后端存储故障或业务原因；" +
		"事件/状态类告警窗口内可能没有样本点，不得臆造计数曲线；" +
		"不得建议直接扩容、删除文件系统/实例/数据或修改生产配置，任何变更只能生成待人工确认的处置计划。"
}
