package application

import "context"

// 批次 J5b：changes.list 对话工具端口（ops/ai-contract.md §10.12.1）。
// 自由浏览变更单，区别于 changes.query 的证据锚点定点补查（后者见 change_evidence_port.go）。

// ChangeListQuery changes.list 查询参数（已经过 buildChangeListQuery 校验）。
type ChangeListQuery struct {
	ApplicationID string
	Keyword       string
	Status        string
	RiskLevel     string
	ChangeType    string
	Days          int
	From          int64
	To            int64
	TimeLabel     string
	TimeSource    string
	Timezone      string
	Limit         int
}

// ChangeListItem 单条变更摘要（白名单字段；不含 description/发布计划等自由文本）。
// *_local 字段按 app.timezone 输出，避免模型自行换算 Unix 秒出错。
type ChangeListItem struct {
	ChangeID         string `json:"change_id"`
	Title            string `json:"title"`
	ChangeType       string `json:"change_type"`
	RiskLevel        string `json:"risk_level"`
	Status           string `json:"status"`
	ApplicationID    string `json:"application_id,omitempty"`
	ApplicationName  string `json:"application_name,omitempty"`
	Version          string `json:"version,omitempty"`
	OwnerName        string `json:"owner_name,omitempty"`
	ScheduledAt      int64  `json:"scheduled_at,omitempty"`
	ScheduledAtLocal string `json:"scheduled_at_local,omitempty"`
	FinishedAt       int64  `json:"finished_at,omitempty"`
	FinishedAtLocal  string `json:"finished_at_local,omitempty"`
	CreatedAt        int64  `json:"created_at"`
	CreatedAtLocal   string `json:"created_at_local,omitempty"`
}

// ChangeListResult 变更浏览结果。
type ChangeListResult struct {
	Status  string           `json:"status"`
	Reason  string           `json:"reason,omitempty"`
	Changes []ChangeListItem `json:"changes"`
}

// ChangeListPort 由 infrastructure/change 适配器实现。
type ChangeListPort interface {
	List(ctx context.Context, userID string, q ChangeListQuery) (*ChangeListResult, error)
}
