package application

import (
	"context"

	"github.com/734965549/aiops/internal/ai/evidence"
)

// 应用日志证据类型已迁至 internal/ai/evidence；别名保持迁移期兼容。
const ApplicationLogEvidenceSchemaVersion = evidence.ApplicationLogEvidenceSchemaVersion

type (
	ApplicationLogEntry               = evidence.ApplicationLogEntry
	ApplicationLogBackendContribution = evidence.ApplicationLogBackendContribution
	ApplicationLogQueryContext        = evidence.ApplicationLogQueryContext
	ApplicationLogEvidenceResult      = evidence.ApplicationLogEvidenceResult
	ApplicationLogCollectQuery        = evidence.ApplicationLogCollectQuery
	ApplicationLogWindow              = evidence.ApplicationLogWindow
	ApplicationLogAnchor              = evidence.ApplicationLogAnchor
	ApplicationLogSearchHints         = evidence.ApplicationLogSearchHints
	ApplicationLogWorkloadScope       = evidence.ApplicationLogWorkloadScope
)

// ApplicationLogEvidencePort 应用日志证据采集端口。
// 实现负责：账号发现、厂商查询、脱敏、快照 fail-closed 落库。
type ApplicationLogEvidencePort interface {
	CollectApplicationLogs(ctx context.Context, userID string, q ApplicationLogCollectQuery) (*ApplicationLogEvidenceResult, error)
}
