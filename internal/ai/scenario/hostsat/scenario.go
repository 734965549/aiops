// Package hostsat 实现主机资源饱和诊断场景（adr 阶段 5 第二场景，
// 候选评估默认推荐：ECS CPU/内存/磁盘使用率——只有指标与资源上下文，
// 无会话类证据，与 PG 差异大，检验场景抽象价值）。
// 场景知识：饱和是状态不是根因——确定性分类只确认哪个资源以何种
// 模式饱和；负载驱动因（进程/流量/任务）必须标注为待验证。
package hostsat

import (
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
)

const (
	scenarioCode   = "hostsat"
	matchBaseScore = 70 // 专门场景高分；低于 pglongtx（80）但场景互斥不竞争
)

// 主机饱和指标口径：华为 CES SYS.ECS / AGT.ECS 的使用率类指标。
// SYS.ECS 在 KVM/QingTian Linux 不上报 mem_util/disk_util_inband，真实内存/磁盘告警
// 通常来自 AGT.ECS（mem_usedPercent/disk_usedPercent）；disk_util 仅作为历史告警别名保留。
// metric_labels.go 与此保持一致；别名归一化由采集层负责，场景匹配按小写 canonical 名。
var saturationMetrics = map[string]string{
	"cpu_util":         "cpu",
	"cpu_usage":        "cpu",
	"mem_util":         "memory",
	"mem_usedpercent":  "memory",
	"disk_util":        "disk",
	"disk_util_inband": "disk",
	"disk_usedpercent": "disk",
}

// Scenario 实现 engine.Scenario 的主机资源饱和场景。
type Scenario struct{}

// New 构造 hostsat 场景。
func New() *Scenario { return &Scenario{} }

// Code 返回场景代码。
func (s *Scenario) Code() string { return scenarioCode }

// Match 匹配 ECS 主机 CPU/内存/磁盘使用率告警。
func (s *Scenario) Match(subject engine.DiagnosisSubject) int {
	namespace, metric := splitMetricCode(subject.MetricCode)
	if namespace == "" {
		namespace = strings.TrimSpace(subject.Labels["ces_namespace"])
		metric = strings.TrimSpace(subject.Labels["metric_name"])
		if metric == "" {
			metric = strings.TrimSpace(subject.Labels["ces_metric_name"])
		}
	}
	if !isECSNamespace(namespace) {
		return 0
	}
	if _, ok := saturationMetrics[strings.ToLower(metric)]; !ok {
		return 0
	}
	return matchBaseScore
}

func isECSNamespace(namespace string) bool {
	return strings.EqualFold(strings.TrimSpace(namespace), "SYS.ECS") ||
		strings.EqualFold(strings.TrimSpace(namespace), "AGT.ECS")
}

func splitMetricCode(code string) (string, string) {
	parts := strings.SplitN(strings.TrimSpace(code), "/", 2)
	if len(parts) != 2 {
		return "", ""
	}
	return parts[0], parts[1]
}

// EvidencePlan 返回主机饱和证据计划：告警指标必需，伴随资源指标与
// 进程级证据可选（进程级未接入时记缺失证据——区分容量问题与负载异常的关键）。
func (s *Scenario) EvidencePlan(engine.DiagnosisSubject) []engine.EvidenceRequirement {
	return []engine.EvidenceRequirement{
		{Type: "metrics", Required: true, Reason: "告警指标曲线是饱和确认与模式判定的基础"},
		{Type: "resource_saturation", Required: false, Reason: "伴随 CPU/内存/IO/网络指标帮助定位同主机最高负载维度并提示跨资源压力"},
		{Type: "process_metrics", Required: false, Reason: "进程级指标是定位负载驱动因的关键；agent 只覆盖已配置进程，未接入时记缺失证据"},
		{Type: "metric_periodicity", Required: false, Reason: "14 天逐小时画像用于区分周期性与持续/突发性负载"},
		{Type: "recent_changes", Required: false, Reason: "近期变更帮助识别发布/任务引入的负载；变更源未接入时记缺失证据"},
		{Type: "cmdb_topology", Required: false, Reason: "CMDB 织网资源关系提供告警资源的依赖上下游与可信度溯源"},
	}
}
