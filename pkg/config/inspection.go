package config

import "time"

// InspectionConfig 巡检模块参数。
type InspectionConfig struct {
	// SchedulerEnabled 默认 false；多实例部署时只应在一个 API 实例启用（与 alert_sync 口径一致）。
	SchedulerEnabled bool `mapstructure:"scheduler_enabled"`
	// SchedulerScanIntervalS 扫描到期策略的间隔秒数；默认 60（cron 分钟粒度）。
	SchedulerScanIntervalS int `mapstructure:"scheduler_scan_interval_s"`
}

// SchedulerScanInterval 返回扫描间隔。
func (c InspectionConfig) SchedulerScanInterval() time.Duration {
	if c.SchedulerScanIntervalS <= 0 {
		return 60 * time.Second
	}
	return time.Duration(c.SchedulerScanIntervalS) * time.Second
}
