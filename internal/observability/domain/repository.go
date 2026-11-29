package domain

import "context"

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
