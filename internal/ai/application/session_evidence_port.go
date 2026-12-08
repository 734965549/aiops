package application

import "context"

// SessionEvidenceReuseResult 是按 ai_session 读回历史证据的结果。
// Skipped 统计因权限、清理、不存在或 schema 不支持而未进入模型输入的证据数，
// 供回答校验元数据与审计做聚合观测；不逐条写证据详情查阅审计。
type SessionEvidenceReuseResult struct {
	Envelopes []EvidenceEnvelope
	Skipped   int
}

// SessionEvidenceReader 读回当前会话已落库证据。
// 实现必须沿用证据详情的数据范围校验；会话 ownership 由调用方先行校验。
type SessionEvidenceReader interface {
	ListBySession(ctx context.Context, userID, sessionID string, limit int) (*SessionEvidenceReuseResult, error)
}
