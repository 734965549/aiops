package config

import "time"

// ChangeConfig 变更与发布模块配置。
type ChangeConfig struct {
	// ReleaseEventsEnabled 发版事件 CCE 周期采集 worker（ops/change-contract.md §7，步骤 12.2）：
	// 默认关闭；多实例只应单实例启用（worker 内部以 change_release_sync_lease 租约防重复）。
	// 关闭时手工补录与查询接口仍可用。
	ReleaseEventsEnabled bool `mapstructure:"release_events_enabled"`
	// ReleaseEventsIntervalSeconds 采集间隔秒数，0 使用默认 120（契约要求每 2 分钟）。
	ReleaseEventsIntervalSeconds int `mapstructure:"release_events_interval_seconds"`
}

// ReleaseEventsInterval 返回发版事件采集间隔。
func (c ChangeConfig) ReleaseEventsInterval() time.Duration {
	if c.ReleaseEventsIntervalSeconds <= 0 {
		return 120 * time.Second
	}
	return time.Duration(c.ReleaseEventsIntervalSeconds) * time.Second
}
