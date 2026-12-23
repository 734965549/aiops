package domain

import "time"

const (
	CheckMetricsCPU      = "metrics.cpu"
	CheckMetricsMemory   = "metrics.memory"
	CheckMetricsDisk     = "metrics.disk"
	CheckTracesLatency   = "traces.latency"
	CheckTracesErrorRate = "traces.error_rate"
	CheckLogsErrorBurst  = "logs.error_burst"
	// 趋势类检查项：采集 7 天小时级曲线，做持续攀升、基线偏离、周期性越限
	// 与容量耗尽预测（pkg/metricstats）。与阈值类 metrics.* 检查互补。
	CheckMetricsCPUTrend    = "metrics.cpu_trend"
	CheckMetricsMemoryTrend = "metrics.memory_trend"
	CheckMetricsDiskTrend   = "metrics.disk_trend"
)

var supportedInspectionChecks = map[string]struct{}{
	CheckMetricsCPU:      {},
	CheckMetricsMemory:   {},
	CheckMetricsDisk:     {},
	CheckTracesLatency:   {},
	CheckTracesErrorRate: {},
	CheckLogsErrorBurst:  {},
	CheckMetricsCPUTrend:    {},
	CheckMetricsMemoryTrend: {},
	CheckMetricsDiskTrend:   {},
}

// IsTrendCheck 判断检查项是否为 7 天趋势/容量类检查。
func IsTrendCheck(check string) bool {
	switch check {
	case CheckMetricsCPUTrend, CheckMetricsMemoryTrend, CheckMetricsDiskTrend:
		return true
	default:
		return false
	}
}

func IsSupportedCheck(check string) bool {
	_, ok := supportedInspectionChecks[check]
	return ok
}

// PolicyScope 巡检目标范围；account_id 与 provider 用于观测查询。
type PolicyScope struct {
	Environment    string   `json:"environment"`
	AccountID      string   `json:"account_id"`
	Provider       string   `json:"provider"`
	ApplicationIDs []string `json:"application_ids"`
	ResourceTypes  []string `json:"resource_types"`
	// 批次 W1g：告警触发筛选维度扩展（空=不限，向后兼容——存量策略
	// JSON 无此两键即空集，匹配语义与扩展前逐字节一致）。
	// Severities 仅告警触发参与匹配：平台级别小写枚举（p0/p1/p2/p3/info）。
	// Regions 仅告警触发参与匹配：对齐告警 labels["region"]；
	// 采集侧 region 仍由账号证据解析固有承载（契约 §6.2），此处只做触发筛选。
	Severities []string `json:"severities,omitempty"`
	Regions    []string `json:"regions,omitempty"`
}

// InspectionPolicy 巡检策略。
type InspectionPolicy struct {
	PolicyID             string
	Name                 string
	Enabled              bool
	Schedule             string
	Scope                PolicyScope
	Checks               []string
	AgentProfile         string
	NotificationPolicyID string
	// NotifyEnabled/NotifyChannelID/NotifyTemplateID 建议生成通知绑定（批次 3.5d，默认关闭）。
	NotifyEnabled    bool
	NotifyChannelID  string
	NotifyTemplateID string
	Deleted          bool
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

func (p *InspectionPolicy) Validate() error {
	if p == nil {
		return ErrInvalidArgument
	}
	if p.Name == "" {
		return ErrInvalidArgument
	}
	if p.Scope.AccountID == "" {
		return ErrScopeIncomplete
	}
	if len(p.Checks) == 0 {
		return ErrInvalidArgument
	}
	for _, check := range p.Checks {
		if !IsSupportedCheck(check) {
			return ErrUnsupportedCheck
		}
	}
	for _, sev := range p.Scope.Severities {
		// 合法集与 alert 域平台枚举一致（p0/p1/p2/p3/info 小写）；
		// 重复定义而不 import alert 域——inspection 不反向依赖告警上下文。
		switch sev {
		case "p0", "p1", "p2", "p3", "info":
		default:
			return ErrInvalidArgument
		}
	}
	return nil
}
