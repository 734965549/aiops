package domain

import "context"

// DocumentRepository 知识文档仓储。
type DocumentRepository interface {
	Create(ctx context.Context, doc *Document) error
	Update(ctx context.Context, doc *Document) error
	GetByID(ctx context.Context, documentID string) (*Document, error)
	List(ctx context.Context, filter DocumentFilter) ([]Document, error)
	Count(ctx context.Context, filter DocumentFilter) (int64, error)
}

// VersionRepository 版本快照仓储（只增不改）。
type VersionRepository interface {
	Create(ctx context.Context, version *Version) error
	ListByDocument(ctx context.Context, documentID string) ([]Version, error)
	GetByVersion(ctx context.Context, documentID string, version int) (*Version, error)
}
