package config

import "time"

// AlertSilenceConfig 静默到期自动恢复 worker 参数（W4c）。
type AlertSilenceConfig struct {
	// WorkerEnabled 控制静默到期恢复 worker。平台当前按单实例模块化单体交付，Load 默认 true 保证开箱可用；
	// 显式配置 false 可关闭。未来多实例/水平扩展必须先解决 worker leader 选举或单实例部署约束。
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
