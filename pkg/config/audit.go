package config

import "time"

// AuditConfig 审计模块参数（批次 N3c）。
type AuditConfig struct {
	// RetentionDays 审计保留天数；0=不清理（默认）。启用后删除早于 cutoff 的行——
	// 诚实登记：删除已链化行会破坏链前缀连续性（校验 head_truncated 不可区分清理与篡改），
	// 需要完整链证据的部署必须保持关闭或先归档导出（ops/audit-contract.md §8）。
	RetentionDays int `mapstructure:"retention_days"`
	// RetentionScanIntervalS 保留 worker 扫描间隔秒数；默认 3600。
	RetentionScanIntervalS int `mapstructure:"retention_scan_interval_s"`
	// ArchiveDir 归档导出目录（批次 W1c）；空=不归档（原语义，契约 §8.3 诚实边界适用）。
	// 非空时保留 worker 先导出 JSONL 归档再删除；导出失败 fail-closed 放弃整轮删除。
	// 归档可用 go run ./cmd/audit-verify -archive <dir|file> 离线校验链完整性。
	ArchiveDir string `mapstructure:"archive_dir"`
}

// RetentionScanInterval 返回扫描间隔。
func (c AuditConfig) RetentionScanInterval() time.Duration {
	if c.RetentionScanIntervalS <= 0 {
		return time.Hour
	}
	return time.Duration(c.RetentionScanIntervalS) * time.Second
}
