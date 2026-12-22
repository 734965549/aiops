// Package ecsproc 实现 ECS 进程异常诊断场景（AGT.ECS proc_zombie_count 等）。
// 场景知识：僵尸进程数越限只确认存在未回收子进程；具体父进程未回收、
// 应用进程管理缺陷或容器 PID 1 回收异常等驱动因需进程级与业务证据确认。
package ecsproc

import (
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
)

const (
	scenarioCode   = "ecsproc"
	matchBaseScore = 80
)

// 缺口→工具映射的工具代码字面量。场景包不能 import application，
// 由 application 层测试机械校验每个声明值在只读工具注册表真实存在。
const (
	gapToolMetricsQuery = "metrics.query"
	gapToolChangesQuery = "changes.query"
	gapToolLogsQuery    = "logs.query"
	gapToolTraceQuery   = "trace.query"
)

// Scenario 实现 engine.Scenario 的 ECS 进程异常场景。
type Scenario struct{}

// New 构造 ECS 进程场景。
func New() *Scenario { return &Scenario{} }

// Code 返回场景代码。
func (s *Scenario) Code() string { return scenarioCode }

// Match 匹配 SYS.ECS/AGT.ECS 下的 proc_zombie_count 告警。
func (s *Scenario) Match(subject engine.DiagnosisSubject) int {
	namespace, metric := splitMetricCode(subject.MetricCode)
	if namespace == "" && subject.Labels != nil {
		namespace = strings.TrimSpace(subject.Labels["ces_namespace"])
		metric = strings.TrimSpace(subject.Labels["metric_name"])
		if metric == "" {
			metric = strings.TrimSpace(subject.Labels["ces_metric_name"])
		}
	}
	if !isECSNamespace(namespace) || normalizedMetric(metric) != "proc_zombie_count" {
		return 0
	}
	score := matchBaseScore
	if strings.EqualFold(strings.TrimSpace(subject.ResourceType), "ecs") {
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

func isECSNamespace(namespace string) bool {
	return strings.EqualFold(strings.TrimSpace(namespace), "SYS.ECS") ||
		strings.EqualFold(strings.TrimSpace(namespace), "AGT.ECS")
}

// EvidencePlan 返回 ECS 进程异常证据计划。metrics 必需；伴随指标、进程指标、
// 周期画像、变更、日志与 trace 为可选，未覆盖必须进入 diagnosis.missing_evidence。
func (s *Scenario) EvidencePlan(engine.DiagnosisSubject) []engine.EvidenceRequirement {
	return []engine.EvidenceRequirement{
		{Type: "metrics", Required: true, Reason: "僵尸进程数指标与阈值比较是确认进程异常状态的基础", GapTool: gapToolMetricsQuery},
		{Type: "resource_saturation", Required: false, Reason: "伴随 CPU/内存/IO wait 指标帮助判断是否同时存在主机资源压力", GapTool: gapToolMetricsQuery},
		{Type: "process_metrics", Required: false, Reason: "进程级指标帮助定位异常进程来源；agent 未覆盖时如实缺失", GapTool: gapToolMetricsQuery},
		{Type: "metric_periodicity", Required: false, Reason: "14 天逐小时画像帮助判断僵尸进程是否为周期性或持续累积", GapTool: gapToolMetricsQuery},
		{Type: "recent_changes", Required: false, Reason: "近期变更帮助识别发布或任务引入的进程回收异常", GapTool: gapToolChangesQuery},
		{Type: "application_log", Required: false, Reason: "应用日志佐证子进程回收失败、进程管理异常或容器 PID 1 行为", GapTool: gapToolLogsQuery},
		{Type: "trace", Required: false, Reason: "调用链佐证告警时刻业务请求与异常进程行为的关联", GapTool: gapToolTraceQuery},
		{Type: "cmdb_topology", Required: false, Reason: "CMDB 织网资源关系提供告警资源的依赖上下游与可信度溯源"},
	}
}

// PromptAppendix 返回 ECS 进程场景知识段。
func (s *Scenario) PromptAppendix() string {
	return "ECS 进程异常诊断约束：proc_zombie_count 越限只确认主机/实例上存在未被父进程回收的僵尸进程，" +
		"不得臆造具体父进程、应用缺陷或容器 PID 1 行为；" +
		"伴随与进程级指标只陈述测量值与时刻，缺失不得当成正常；" +
		"不得建议直接 kill 进程或重启实例，任何处置只能生成待人工确认的处置计划。"
}
