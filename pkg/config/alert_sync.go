package config

import "time"

// AlertSyncConfig CES 告警拉取后台调度参数。
type AlertSyncConfig struct {
	// WorkerEnabled 控制告警拉取 worker。平台当前按单实例模块化单体交付，Load 默认 true 保证开箱可用；
	// 显式配置 false 可关闭。未来多实例/水平扩展必须先解决 worker leader 选举或单实例部署约束。
	WorkerEnabled bool `mapstructure:"worker_enabled"`
	// WorkerScanIntervalS 扫描启用的拉取源间隔秒数；默认 30。
	WorkerScanIntervalS int `mapstructure:"worker_scan_interval_s"`
}

// ScanInterval 返回扫描间隔。
func (c AlertSyncConfig) ScanInterval() time.Duration {
	if c.WorkerScanIntervalS <= 0 {
		return 30 * time.Second
	}
	return time.Duration(c.WorkerScanIntervalS) * time.Second
}
