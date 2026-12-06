package persistence

import (
	"context"
	"errors"

	"github.com/734965549/aiops/internal/inspection/domain"
	"github.com/734965549/aiops/pkg/database"
	"gorm.io/gorm"
)

type ArtifactUnitOfWork struct {
	db *gorm.DB
}

func NewArtifactUnitOfWork(db *gorm.DB) *ArtifactUnitOfWork {
	return &ArtifactUnitOfWork{db: db}
}

func (u *ArtifactUnitOfWork) WithinArtifactsTransaction(ctx context.Context, fn func(context.Context, domain.ArtifactRepositories) error) error {
	if u == nil || u.db == nil {
		return errors.New("inspection artifact unit of work is not configured")
	}
	return u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 事务经 ctx 传播（W1c）：下游跨模块仓储（execution 任务创建）
		// 经 database.TxOrDB 解析后加入同一事务——建议状态更新与任务创建原子合并。
		return fn(database.ContextWithTx(ctx, tx), domain.ArtifactRepositories{
			Runs:            NewRunRepository(tx),
			Findings:        NewFindingRepository(tx),
			Recommendations: NewRecommendationRepository(tx),
		})
	})
}

var _ domain.ArtifactUnitOfWork = (*ArtifactUnitOfWork)(nil)
