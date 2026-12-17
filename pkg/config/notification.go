package config

import "time"

// NotificationConfig 通知模块参数。平台当前按单实例模块化单体交付，重试 worker 由 Load 默认启用，
// 保证失败通知开箱即可自动重投；显式配置 false 可关闭。未启用时消息 max_attempts 仍为配置值，
// 但无自动消费者，语义等同 v1 手动重发。未来多实例/水平扩展必须先解决 worker leader 选举或单实例部署约束。
type NotificationConfig struct {
	// RetryWorkerEnabled 自动重试 worker 开关；Load 默认 true，显式 false 关闭。
	RetryWorkerEnabled bool `mapstructure:"retry_worker_enabled"`
	// RetryScanIntervalS 扫描可重试失败记录的间隔秒数；默认 60。
	RetryScanIntervalS int `mapstructure:"retry_scan_interval_s"`
	// RetryMaxAttempts 新消息的最大尝试次数（含首次发送）；默认 3，下限 1。
	RetryMaxAttempts int `mapstructure:"retry_max_attempts"`
	// RetryBaseBackoffS 指数退避基数秒数：第 n 次重试等待 base*2^(n-1)，上限 30 分钟；默认 60。
	RetryBaseBackoffS int `mapstructure:"retry_base_backoff_s"`
	// RetryBatchSize 单次扫描处理上限；默认 20，防止故障风暴时单轮扫描阻塞。
	RetryBatchSize int `mapstructure:"retry_batch_size"`

	// AlertEventsChannelID 告警事件通知通道（波次 2 全局配置绑定）：
	// 空 = 不发送告警事件通知。通道须为运行时已创建的 channel_id。
	AlertEventsChannelID string `mapstructure:"alert_events_channel_id"`
	// AlertEventsTemplateID 告警事件模板；空 = 默认内容格式。
	AlertEventsTemplateID string `mapstructure:"alert_events_template_id"`
	// ExecutionEventsChannelID 执行终态通知通道；空 = 不发送。
	ExecutionEventsChannelID string `mapstructure:"execution_events_channel_id"`
	// ExecutionEventsTemplateID 执行终态模板；空 = 默认内容格式。
	ExecutionEventsTemplateID string `mapstructure:"execution_events_template_id"`
	// TicketEventsChannelID 工单事件通知通道（批次 X2 全局配置绑定）：
	// 空 = 不发送工单事件通知。事件目录：创建/状态流转/指派（评论不含——
	// 高频低价值，见 ops/ticket-contract.md §7）。
	TicketEventsChannelID string `mapstructure:"ticket_events_channel_id"`
	// TicketEventsTemplateID 工单事件模板；空 = 默认内容格式。
	TicketEventsTemplateID string `mapstructure:"ticket_events_template_id"`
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
