package config

import "time"

// InspectionConfig 巡检模块参数。
type InspectionConfig struct {
	// SchedulerEnabled 默认 false；多实例部署时只应在一个 API 实例启用（与 alert_sync 口径一致）。
	SchedulerEnabled bool `mapstructure:"scheduler_enabled"`
	// SchedulerScanIntervalS 扫描到期策略的间隔秒数；默认 60（cron 分钟粒度）。
	SchedulerScanIntervalS int `mapstructure:"scheduler_scan_interval_s"`
	// AIAnalysisEnabled 控制巡检 AI 分析路径：nil 缺省启用（无可用模型或
	// 调用失败时自动回退固定规则，行为与纯规则路径一致），显式 false 关闭。
	// 沿用 ServiceIdentityAutomationEnabled 的 *bool 惯例。
	AIAnalysisEnabled *bool `mapstructure:"ai_analysis_enabled"`
}

// AIAnalysis 报告巡检是否应尝试 AI 分析路径。
func (c InspectionConfig) AIAnalysis() bool {
	if c.AIAnalysisEnabled == nil {
		return true
	}
	return *c.AIAnalysisEnabled
}

// SchedulerScanInterval 返回扫描间隔。
func (c InspectionConfig) SchedulerScanInterval() time.Duration {
	if c.SchedulerScanIntervalS <= 0 {
		return 60 * time.Second
	}
	return time.Duration(c.SchedulerScanIntervalS) * time.Second
}
