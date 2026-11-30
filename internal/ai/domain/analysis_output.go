package domain

import (
	"context"
	"encoding/json"
	"time"
)

const (
	AnalysisOutputRunAnalyzeAlert = "analyze_alert"
	AnalysisOutputRunChatMessage  = "chat_message"
)

// AnalysisOutput 是每次 AI 分析的回放留存：模型最终结构化输出、服务端最终回答、
// 校验结果、证据锚点与覆盖度。Prompt 明文和凭据不进入该实体。
type AnalysisOutput struct {
	OutputID          string
	RunType           string
	RunID             string
	UserID            string
	AlertID           string
	SessionID         string
	MessageID         string
	TraceID           string
	ProviderID        string
	ProviderName      string
	Model             string
	PromptVersion     string
	Status            string
	WindowStart       *time.Time
	WindowEnd         *time.Time
	RawOutput         json.RawMessage
	RawOutputHash     string
	FinalAnswer       json.RawMessage
	FinalAnswerHash   string
	Validation        json.RawMessage
	EvidenceRefs      json.RawMessage
	Coverage          json.RawMessage
	OutputBytes       int
	Truncated         bool
	OutputPurgedAt    *time.Time
	OutputPurgeReason string
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// AnalysisOutputCandidate 是输出内容清理候选；Bytes 是 raw+final JSONB 文本化字节近似值。
type AnalysisOutputCandidate struct {
	OutputID string
	Bytes    int64
}

// AnalysisOutputRepository 分析输出独立留存与清理端口。
type AnalysisOutputRepository interface {
	Save(ctx context.Context, output *AnalysisOutput) error
	ContentBytes(ctx context.Context) (int64, error)
	ListExpiredOutputs(ctx context.Context, cutoff time.Time, limit int) ([]AnalysisOutputCandidate, error)
	ListOldestOutputs(ctx context.Context, limit int) ([]AnalysisOutputCandidate, error)
	PurgeOutputs(ctx context.Context, outputIDs []string, reason string, now time.Time) (int, error)
}
