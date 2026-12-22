package application

import "strings"

// normalizeECSMetricIdentity 归一化 ECS 指标名的大小写与明显的 SYS/AGT 命名错配。
// 告警接入链保留云厂商原文；这里只在 AI 取数前做保守修正：
// - mem_usedPercent/disk_usedPercent 是 CES 官方混合大小写指标名；
// - AGT.ECS 下出现的 cpu_util/mem_util/disk_util 视作 SYS 风格别名，映射到 OS agent 指标；
// - SYS.ECS 下出现的 agent 专属使用率指标才改回 AGT.ECS。
// SYS.ECS 原生的 cpu_util/mem_util/disk_util 不改写，避免丢失 Xen 带外口径。
func normalizeECSMetricIdentity(namespace, metric string) (string, string) {
	metric = canonicalECSMetricName(metric)
	ns := strings.ToUpper(strings.TrimSpace(namespace))
	if ns != "SYS.ECS" && ns != "AGT.ECS" {
		return namespace, metric
	}
	lower := strings.ToLower(strings.TrimSpace(metric))
	if ns == "AGT.ECS" {
		switch lower {
		case "cpu_util":
			return ns, "cpu_usage"
		case "mem_util":
			return ns, "mem_usedPercent"
		case "disk_util", "disk_util_inband":
			return ns, "disk_usedPercent"
		}
		return ns, metric
	}
	switch lower {
	case "mem_usedpercent":
		return "AGT.ECS", "mem_usedPercent"
	case "disk_usedpercent":
		return "AGT.ECS", "disk_usedPercent"
	case "cpu_usage", "cpu_usage_iowait":
		return "AGT.ECS", metric
	}
	return ns, metric
}

func canonicalECSMetricName(metric string) string {
	switch strings.ToLower(strings.TrimSpace(metric)) {
	case "mem_usedpercent":
		return "mem_usedPercent"
	case "disk_usedpercent":
		return "disk_usedPercent"
	default:
		return strings.TrimSpace(metric)
	}
}
