package config

import "time"

// AlertSilenceConfig 静默到期自动恢复 worker 参数（W4c）。
type AlertSilenceConfig struct {
	// WorkerEnabled 默认 false；多实例部署时只应在一个 API 实例启用。
	WorkerEnabled bool `mapstructure:"worker_enabled"`
	// WorkerScanIntervalS 扫描到期静默间隔秒数；默认 60。
	WorkerScanIntervalS int `mapstructure:"worker_scan_interval_s"`
}

// ScanInterval 返回扫描间隔。
func (c AlertSilenceConfig) ScanInterval() time.Duration {
	if c.WorkerScanIntervalS <= 0 {
		return 60 * time.Second
	}
	return time.Duration(c.WorkerScanIntervalS) * time.Second
}
