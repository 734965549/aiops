package domain

import (
	"context"
	"time"
)

// EvidenceRepository 证据引用持久化。
type EvidenceRepository interface {
	Create(ctx context.Context, ref *EvidenceRef) error
	GetByID(ctx context.Context, evidenceID string) (*EvidenceRef, error)
}

// EvidenceSnapshotRepository 保存已定稿且将用于模型输入的证据快照。
type EvidenceSnapshotRepository interface {
	SaveSnapshot(ctx context.Context, ref *EvidenceRef) error
}

// EvidenceLinkRepository 证据-主体关联持久化；按自然键幂等。
type EvidenceLinkRepository interface {
	Link(ctx context.Context, link *EvidenceLink) error
	ListBySubject(ctx context.Context, subjectType, subjectID string) ([]*EvidenceLink, error)
}

// EvidencePayloadCandidate 是待清理 payload 的候选行。
// Bytes 是 PostgreSQL JSONB 文本化字节数的近似值，用于容量预算，不对外承诺精确存储页大小。
type EvidencePayloadCandidate struct {
	EvidenceID string
	Bytes      int64
}

// EvidenceRetentionRepository 证据 payload 留存治理持久化端口。
// 清理只删除 payload 内容，不删除证据行与审计最小元数据。
type EvidenceRetentionRepository interface {
	PayloadBytes(ctx context.Context) (int64, error)
	ListExpiredPayloads(ctx context.Context, cutoff time.Time, limit int) ([]EvidencePayloadCandidate, error)
	ListOldestPayloads(ctx context.Context, limit int) ([]EvidencePayloadCandidate, error)
	PurgePayloads(ctx context.Context, evidenceIDs []string, reason string, now time.Time) (int, error)
}
