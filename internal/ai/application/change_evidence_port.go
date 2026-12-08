package application

import "context"

// 批次 W10a：变更源证据采集端口——解除 generic 场景 EvidencePlan 中
// recent_changes"变更源未接入"恒缺失（adr-ai-diagnosis-engine-v2 缺失证据治理）。
// 变更记录是诊断"变更引入问题"假设的一手证据：告警前窗口内的发布/回滚/变更动作
// 与故障时间相关性是运维排查的标准路径。

// RecentChangesQuery 变更证据查询：应用维度 + 告警中心时间窗。
type RecentChangesQuery struct {
	ApplicationID string
	WindowStart   int64 // Unix 秒
	WindowEnd     int64
	Limit         int
}

// RecentChangeItem 单条变更证据项——诊断只读视图，不含发布计划/报告正文（prompt 体积控制）。
type RecentChangeItem struct {
	ChangeID    string `json:"change_id"`
	Title       string `json:"title"`
	ChangeType  string `json:"change_type"`
	RiskLevel   string `json:"risk_level"`
	Status      string `json:"status"`
	Version     string `json:"version,omitempty"`
	ScheduledAt int64  `json:"scheduled_at,omitempty"`
	FinishedAt  int64  `json:"finished_at,omitempty"`
}

// RecentChangesResult 变更证据结果——状态语义与其他证据一致：
// ok/skipped/error/permission_denied；reason 给出来源缺失或降级原因。
type RecentChangesResult struct {
	Status        string             `json:"status"`
	Reason        string             `json:"reason,omitempty"`
	EvidenceID    string             `json:"evidence_id,omitempty"`
	ApplicationID string             `json:"application_id"`
	WindowStart   int64              `json:"window_start"`
	WindowEnd     int64              `json:"window_end"`
	CollectedAt   int64              `json:"collected_at"`
	Items         []RecentChangeItem `json:"items"`
	Truncated     bool               `json:"truncated"`
}

// RecentChangesPort 由 infrastructure/change 适配变更模块实现。
type RecentChangesPort interface {
	CollectRecentChanges(ctx context.Context, userID string, q RecentChangesQuery) (*RecentChangesResult, error)
}
