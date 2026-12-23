package domain

import "time"

type RecommendationStatus string

const (
	RecommendationOpen             RecommendationStatus = "open"
	RecommendationAccepted         RecommendationStatus = "accepted"
	RecommendationDismissed        RecommendationStatus = "dismissed"
	RecommendationExecutionCreated RecommendationStatus = "execution_created"
)

// RecommendationEffectStatus 是建议落地后的效果验证结论。
type RecommendationEffectStatus string

const (
	RecommendationEffectEffective    RecommendationEffectStatus = "effective"
	RecommendationEffectIneffective  RecommendationEffectStatus = "ineffective"
	RecommendationEffectInconclusive RecommendationEffectStatus = "inconclusive"
)

func (s RecommendationEffectStatus) IsValid() bool {
	switch s {
	case RecommendationEffectEffective, RecommendationEffectIneffective, RecommendationEffectInconclusive:
		return true
	default:
		return false
	}
}

// RecommendationEffect 效果验证快照；零值表示尚未验证。
type RecommendationEffect struct {
	Status     RecommendationEffectStatus `json:"status,omitempty"`
	Note       string                     `json:"note,omitempty"`
	VerifiedBy string                     `json:"verified_by,omitempty"`
	VerifiedAt *time.Time                 `json:"verified_at,omitempty"`
}

// Recommendation 可追踪建议。
type Recommendation struct {
	RecommendationID   string
	FindingID          string
	RunID              string
	Title              string
	Reason             string
	SuggestedAction    string
	RiskLevel          RiskLevel
	Status             RecommendationStatus
	CanCreateExecution bool
	Confidence         float64
	Uncertainty        string
	// 结构化解决方案字段（步骤/影响/验证/回滚/预期效果）。
	Solution RecommendationSolution
	// TaskID 为转执行创建的 Execution Task 业务 ID；空表示未转执行。
	TaskID string
	// ExecutionStatus 为执行终态回写（success/failed）；空表示未完成或未转执行。
	ExecutionStatus string
	// ExecutionFinishedAt 为执行完成回写时间；未完成时为 nil。
	ExecutionFinishedAt *time.Time
	// RunbookTemplateID / KnowledgeDocumentID 为建议关联的预案模板/知识库文档业务 ID。
	RunbookTemplateID   string
	KnowledgeDocumentID string
	// Effect 为效果验证记录（采纳或转执行后人工回写）。
	Effect    RecommendationEffect
	CreatedAt time.Time
	UpdatedAt time.Time
}
