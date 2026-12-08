package config

// AssetConfig 资产/CMDB 模块维护 worker 配置（批次 W9b 引入）。
type AssetConfig struct {
	// CandidateExpiryDays 依赖候选 decay 天数：proposed 候选超过该天数未有新观测
	// （last_seen_at 早于 cutoff）自动迁移 expired。0=不启用（默认关闭——状态迁移影响
	// 拓扑审核视图，遵循平台"维护型 worker 显式启用"惯例，与 audit.retention_days 一致）。
	// expired 不是终态：新观测到达时候选自动复活为 proposed（decay 是被动衰减而非决策，
	// 与 rejected 的人工决策语义根本不同——rejected 永不自动恢复）。
	CandidateExpiryDays int `mapstructure:"candidate_expiry_days"`
	// CandidateExpiryScanIntervalS expiry worker 扫描间隔秒数，0 使用默认 3600。
	CandidateExpiryScanIntervalS int `mapstructure:"candidate_expiry_scan_interval_s"`
}
