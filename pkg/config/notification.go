package config

import "time"

// NotificationConfig 通知模块参数。重试 worker 默认关闭——多实例部署时只应在
// 一个 API 实例启用（与 alert_sync/inspection scheduler 口径一致）；未启用时
// 消息 max_attempts 仍为配置值，但无自动消费者，语义等同 v1 手动重发。
type NotificationConfig struct {
	// RetryWorkerEnabled 自动重试 worker 开关；默认 false。
	RetryWorkerEnabled bool `mapstructure:"retry_worker_enabled"`
	// RetryScanIntervalS 扫描可重试失败记录的间隔秒数；默认 60。
	RetryScanIntervalS int `mapstructure:"retry_scan_interval_s"`
	// RetryMaxAttempts 新消息的最大尝试次数（含首次发送）；默认 3，下限 1。
	RetryMaxAttempts int `mapstructure:"retry_max_attempts"`
	// RetryBaseBackoffS 指数退避基数秒数：第 n 次重试等待 base*2^(n-1)，上限 30 分钟；默认 60。
	RetryBaseBackoffS int `mapstructure:"retry_base_backoff_s"`
	// RetryBatchSize 单次扫描处理上限；默认 20，防止故障风暴时单轮扫描阻塞。
	RetryBatchSize int `mapstructure:"retry_batch_size"`
}

// ScanInterval 返回扫描间隔。
func (c NotificationConfig) ScanInterval() time.Duration {
	if c.RetryScanIntervalS <= 0 {
		return 60 * time.Second
	}
	return time.Duration(c.RetryScanIntervalS) * time.Second
}

// MaxAttempts 返回最大尝试次数。
func (c NotificationConfig) MaxAttempts() int {
	if c.RetryMaxAttempts < 1 {
		return 3
	}
	return c.RetryMaxAttempts
}

// BaseBackoff 返回退避基数。
func (c NotificationConfig) BaseBackoff() time.Duration {
	if c.RetryBaseBackoffS <= 0 {
		return 60 * time.Second
	}
	return time.Duration(c.RetryBaseBackoffS) * time.Second
}

// BatchSize 返回单轮扫描处理上限。
func (c NotificationConfig) BatchSize() int {
	if c.RetryBatchSize <= 0 {
		return 20
	}
	return c.RetryBatchSize
}
