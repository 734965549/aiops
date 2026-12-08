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
	// TraceScanEnabled trace 依赖证据扫描 worker（批次 X5b，adr 步骤 6）：
	// 默认关闭；多实例部署只应单实例启用。扫描窗口内 db.system+server.address
	// 双非空 span，双端解析命中后写入依赖候选（T3 trace_server_address）。
	TraceScanEnabled bool `mapstructure:"trace_scan_enabled"`
	// TraceScanWindowSeconds 扫描回看窗口秒数，0 使用默认 900。
	TraceScanWindowSeconds int `mapstructure:"trace_scan_window_seconds"`
	// TraceScanIntervalSeconds 扫描间隔秒数，0 使用默认 900（与窗口等长不留空隙）。
	TraceScanIntervalSeconds int `mapstructure:"trace_scan_interval_seconds"`
	// TraceScanPerAccountLimit 单账号单轮 span 查询上限，0 使用默认 200（≤1000）。
	TraceScanPerAccountLimit int `mapstructure:"trace_scan_per_account_limit"`
}
