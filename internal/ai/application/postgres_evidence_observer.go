package application

import "context"

// PostgresEvidenceObserver 在 postgres_activity 快照成功落库后接收同一份定稿证据。
// 实现必须是 best-effort 的观测者，不得改写证据或影响快照保存结果。
type PostgresEvidenceObserver interface {
	ObservePostgresEvidence(ctx context.Context, query PostgresEvidenceQuery, evidence *PostgresEvidenceResult) error
}
