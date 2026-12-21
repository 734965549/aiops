package application

import (
	"context"

	"github.com/734965549/aiops/internal/ai/evidence"
)

// 类型与常量已迁至 internal/ai/evidence（adr 决策 2 payload 中立归属）；
// 别名保持迁移期全部既有引用编译兼容。
const (
	PostgresEvidenceSchemaV1          = evidence.PostgresEvidenceSchemaV1
	PostgresEvidenceSchemaV2          = evidence.PostgresEvidenceSchemaV2
	PostgresLockEvidenceSchemaV1      = evidence.PostgresLockEvidenceSchemaV1
	PostgresTopSQLEvidenceSchemaV1    = evidence.PostgresTopSQLEvidenceSchemaV1
	PostgresWaitEventEvidenceSchemaV1 = evidence.PostgresWaitEventEvidenceSchemaV1
)

type (
	PostgresEvidenceQuery           = evidence.PostgresEvidenceQuery
	PostgresSession                 = evidence.PostgresSession
	PostgresWaitEvent               = evidence.PostgresWaitEvent
	PostgresTopSQL                  = evidence.PostgresTopSQL
	PostgresSessionRound            = evidence.PostgresSessionRound
	PostgresSessionLifecycle        = evidence.PostgresSessionLifecycle
	PostgresSessionStateTransition  = evidence.PostgresSessionStateTransition
	PostgresTopSQLEvidenceResult    = evidence.PostgresTopSQLEvidenceResult
	PostgresWaitEventEvidenceResult = evidence.PostgresWaitEventEvidenceResult
	PostgresLockParty               = evidence.PostgresLockParty
	PostgresLockEdge                = evidence.PostgresLockEdge
	PostgresLockEvidenceResult      = evidence.PostgresLockEvidenceResult
	PostgresEvidenceResult          = evidence.PostgresEvidenceResult
	SessionResourceMatch            = evidence.SessionResourceMatch
)

// PostgresEvidencePort 由 RDS/DAS 或固定只读适配器实现，业务失败以 Status 表达。
type PostgresEvidencePort interface {
	Collect(ctx context.Context, userID string, q PostgresEvidenceQuery) (*PostgresEvidenceResult, error)
}

// PostgresEvidenceStore 持久化即将进入诊断和模型输入的现场快照。
type PostgresEvidenceStore interface {
	SavePostgres(ctx context.Context, query PostgresEvidenceQuery, evidence *PostgresEvidenceResult) error
	SavePostgresLock(ctx context.Context, query PostgresEvidenceQuery, evidence *PostgresLockEvidenceResult) error
	SavePostgresTopSQL(ctx context.Context, query PostgresEvidenceQuery, evidence *PostgresTopSQLEvidenceResult) error
	SavePostgresWaitEvents(ctx context.Context, query PostgresEvidenceQuery, evidence *PostgresWaitEventEvidenceResult) error
	SavePostgresDBLog(ctx context.Context, query PostgresEvidenceQuery, evidence *PostgresDBLogEvidenceResult) error
	SavePostgresWorkloadResolution(ctx context.Context, query PostgresEvidenceQuery, evidence *WorkloadResolutionEvidenceResult) error
	SaveApplicationLog(ctx context.Context, query PostgresEvidenceQuery, evidence *ApplicationLogEvidenceResult) error
	SaveTraceEvidence(ctx context.Context, query PostgresEvidenceQuery, evidence *TraceEvidenceResult) error
	SaveK8sWorkloadEvents(ctx context.Context, query PostgresEvidenceQuery, evidence *K8sWorkloadEventsResult) error
	SaveRDSParameters(ctx context.Context, query PostgresEvidenceQuery, evidence *RDSParametersEvidenceResult) error
	SavePostgresHeldLocks(ctx context.Context, query PostgresEvidenceQuery, evidence *PostgresHeldLocksEvidenceResult) error
	SaveApplicationMetrics(ctx context.Context, query PostgresEvidenceQuery, evidence *ApplicationMetricsEvidenceResult) error
}
