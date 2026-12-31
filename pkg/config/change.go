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
	// ReleaseEventsCodeArtsEnabled CodeArts 流水线补全 worker（步骤 12.3）：默认关闭。
	// 需要 CodeArts 项目 ID 与项目成员“浏览者”权限；只补 operator_name/commit_id/change_url。
	ReleaseEventsCodeArtsEnabled bool `mapstructure:"release_events_codearts_enabled"`
	// ReleaseEventsCodeArtsIntervalSeconds 补全周期秒数，0 使用默认 300。
	ReleaseEventsCodeArtsIntervalSeconds int `mapstructure:"release_events_codearts_interval_seconds"`
	// CodeArtsProjectID 待补全的 CodeArts 项目 ID（32 位）。
	CodeArtsProjectID string `mapstructure:"codearts_project_id"`
	// CodeArtsRegion CodeArts 区域；空时取所用华为云账号首个 region。
	CodeArtsRegion string `mapstructure:"codearts_region"`
	// CodeArtsGroupPathID 只查询指定流水线分组（可空；“测试流水线”分组 ID 由 CodeArts 控制台提供）。
	CodeArtsGroupPathID string `mapstructure:"codearts_group_path_id"`
}

// ReleaseEventsInterval 返回发版事件采集间隔。
func (c ChangeConfig) ReleaseEventsInterval() time.Duration {
	if c.ReleaseEventsIntervalSeconds <= 0 {
		return 120 * time.Second
	}
	return time.Duration(c.ReleaseEventsIntervalSeconds) * time.Second
}

// CodeArtsEnrichmentInterval 返回 CodeArts 补全周期（默认 5 分钟）。
func (c ChangeConfig) CodeArtsEnrichmentInterval() time.Duration {
	if c.ReleaseEventsCodeArtsIntervalSeconds <= 0 {
		return 300 * time.Second
	}
	return time.Duration(c.ReleaseEventsCodeArtsIntervalSeconds) * time.Second
}
