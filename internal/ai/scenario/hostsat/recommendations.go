package hostsat

import (
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
)

// 主机饱和建议模板（adr 决策 1：建议由场景包数据驱动）。
// 安全措辞约束：饱和度不是根因——不建议重启/扩容作为直接处置；
// 持续型才考虑容量评估；任何变更只生成待人工确认的处置计划。

// Recommendations 实现 engine.Scenario。
func (s *Scenario) Recommendations(facts []engine.Fact, rootCause *engine.RootCause, items []engine.Evidence) []engine.RecommendationItem {
	code := ""
	if rootCause != nil {
		code = rootCause.Code
	}
	sustained := false
	for _, fact := range facts {
		if fact.Kind == "saturation_pattern" && strings.Contains(fact.Statement, "持续型") {
			sustained = true
			break
		}
	}
	var templates []string
	switch code {
	case "cpu_saturation":
		templates = cpuRecommendations(sustained)
	case "memory_saturation":
		templates = memoryRecommendations(sustained)
	case "disk_saturation":
		templates = diskRecommendations()
	default:
		templates = []string{"补齐主机 CPU/内存/磁盘指标证据；证据不足时不直接调整容量或重启实例。"}
	}
	out := make([]engine.RecommendationItem, 0, len(templates))
	for _, text := range templates {
		out = append(out, engine.RecommendationItem{Text: text, Source: "platform_rule"})
	}
	return out
}

func cpuRecommendations(sustained bool) []string {
	templates := []string{
		"采集或查看进程级 CPU 占用（云监控主机监控/agent），定位具体负载进程；当前不得直接认定任何进程或服务为驱动因。",
		"核对越限时段的流量、定时任务与发布变更记录，区分业务流量增长与异常负载。",
	}
	if sustained {
		templates = append(templates, "负载为持续型且确认是业务增长驱动后，再评估升配/扩容；变更只生成待人工确认的处置计划。")
	} else {
		templates = append(templates, "负载为阵发型，先关联峰值时段的任务调度（备份/批处理/压测），暂不按容量不足处理。")
	}
	return templates
}

func memoryRecommendations(sustained bool) []string {
	templates := []string{
		"采集或查看进程级内存占用，区分应用泄漏、缓存增长与系统页缓存；当前不得直接认定内存泄漏。",
		"对比窗口内首值/峰值/最新值趋势：持续攀升不回落更指向泄漏或缓存无界，平稳高位更指向配置性占用。",
	}
	if sustained {
		templates = append(templates, "确认应用实际需求后，再评估升配或调整应用内存参数；变更只生成待人工确认的处置计划。")
	}
	return templates
}

func diskRecommendations() []string {
	return []string{
		"按目录维度定位占用增长来源（日志/数据/临时文件）；当前不得直接删除任何文件。",
		"清理或扩容只生成待人工确认的处置计划；清理候选须附占用证据，扩容须评估增长率。",
	}
}

// PromptAppendix 返回主机饱和场景知识段。
func (s *Scenario) PromptAppendix() string {
	return "主机资源饱和诊断约束：CPU/内存/磁盘饱和是状态不是根因；" +
		"负载驱动因（进程/流量/定时任务）没有进程级证据时必须保持未定；" +
		"持续型饱和才可讨论容量评估，阵发型先关联任务调度；" +
		"不得建议重启实例作为处置；任何变更只能生成待人工确认的处置计划。"
}
