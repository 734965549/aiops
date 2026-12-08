package domain

import "context"

// DocumentRepository 知识文档仓储。
type DocumentRepository interface {
	Create(ctx context.Context, doc *Document) error
	Update(ctx context.Context, doc *Document) error
	GetByID(ctx context.Context, documentID string) (*Document, error)
	List(ctx context.Context, filter DocumentFilter) ([]Document, error)
	Count(ctx context.Context, filter DocumentFilter) (int64, error)
	// IncrementFeedback 原子累加反馈计数（批次 W8a）；useful=true 记"有用"，否则记"无用"。
	IncrementFeedback(ctx context.Context, documentID string, useful bool) error
}

// VersionRepository 版本快照仓储（只增不改）。
type VersionRepository interface {
	Create(ctx context.Context, version *Version) error
	ListByDocument(ctx context.Context, documentID string) ([]Version, error)
	GetByVersion(ctx context.Context, documentID string, version int) (*Version, error)
}

// CategoryRepository 知识分类仓储（批次 W8a）。
type CategoryRepository interface {
	Create(ctx context.Context, category *Category) error
	GetByName(ctx context.Context, name string) (*Category, error)
	List(ctx context.Context, enabledOnly bool) ([]Category, error)
}
