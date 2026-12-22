package application

import (
	"strconv"
	"strings"
)

// evidenceMaxPoints 与 observability QueryService 的 1440 点上限保持一致。
// AI 证据窗口可随长告警拉宽；固定使用 300s 会让 6.5 天窗口必然被查询层拒绝，
// 因此按窗口选择能满足点数上限的最细 CES 聚合粒度。
const evidenceMaxPoints = 1440

var evidenceAllowedPeriods = []int{60, 300, 1200, 3600, 14400, 86400}

// evidenceQueryPeriod 使用告警规则评估周期作为偏好粒度，并按窗口长度上调到可查询粒度。
// CES 告警规则的 period 是枚举而不是纯秒数：1 表示“指标原始周期”。
// 原始周期无法在告警上下文里精确还原（如同为 SYS.ECS，Xen/KVM 分别为 4/5 分钟），
// 这里按指标归属选择该服务当前主流原始粒度作为偏好：AGT.ECS 1 分钟、SYS.ECS 5 分钟、
// 其他云服务默认 1 分钟；窗口拉长时仍按点数上限上调。这样避免把 raw 枚举误当成
// 1 秒或按 60 秒切出大量空桶，同时不把 4 分钟 Xen 旧虚拟化差异伪装成精确还原。
func evidenceQueryPeriod(annotations map[string]any, windowSeconds int64, namespace string) int {
	preferred := defaultEvidencePeriod
	raw := evidenceAnnotationString(annotations, "ces_period_s")
	if raw != "" {
		if value, err := strconv.Atoi(raw); err == nil && value > 0 {
			preferred = value
			if value == 1 {
				preferred = rawMetricPreferredPeriod(namespace)
			}
		}
	}
	return fitEvidencePeriod(preferred, windowSeconds)
}

func rawMetricPreferredPeriod(namespace string) int {
	switch strings.ToUpper(strings.TrimSpace(namespace)) {
	case "SYS.ECS":
		return 300
	default:
		return 60
	}
}

func fitEvidencePeriod(preferred int, windowSeconds int64) int {
	if preferred <= 0 {
		preferred = defaultEvidencePeriod
	}
	if preferred < evidenceAllowedPeriods[0] {
		preferred = evidenceAllowedPeriods[0]
	}
	if windowSeconds < 0 {
		windowSeconds = 0
	}
	for _, period := range evidenceAllowedPeriods {
		if period < preferred {
			continue
		}
		if windowSeconds/int64(period)+1 <= evidenceMaxPoints {
			return period
		}
	}
	return evidenceAllowedPeriods[len(evidenceAllowedPeriods)-1]
}
