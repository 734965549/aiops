package observability

import (
	"context"
	"encoding/json"
	"strings"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	"github.com/734965549/aiops/pkg/logger"
)

// 只读直连证据回流适配器（P2-2）：按实例坐标查最新直连证据快照，
// 经 LoadEvidenceForInternalReuse 账号级数据范围校验后解码 payload；
// 同时探测凭据登记状态供覆盖度区分缺口原因（不解密、不触碰口令）。

type latestEvidenceIDFinder interface {
	FindLatestIDByTypeAndInstance(ctx context.Context, evidenceType, cloudResourceID string) (string, error)
}

// PostgresDirectEvidenceLoader 实现 aiapp.PostgresDirectEvidenceLoader。
type PostgresDirectEvidenceLoader struct {
	snapshots   latestEvidenceIDFinder
	loader      authorizedEvidenceLoader
	credentials aiapp.DBDirectCredentialPort
}

func NewPostgresDirectEvidenceLoader(snapshots latestEvidenceIDFinder, loader authorizedEvidenceLoader, credentials aiapp.DBDirectCredentialPort) *PostgresDirectEvidenceLoader {
	return &PostgresDirectEvidenceLoader{snapshots: snapshots, loader: loader, credentials: credentials}
}

var _ aiapp.PostgresDirectEvidenceLoader = (*PostgresDirectEvidenceLoader)(nil)

func (l *PostgresDirectEvidenceLoader) LoadLatest(ctx context.Context, userID, accountID, instanceID string) (*aiapp.PostgresDirectEvidenceView, error) {
	view := &aiapp.PostgresDirectEvidenceView{}
	if l == nil || l.snapshots == nil || l.loader == nil {
		return view, nil
	}
	instanceID = strings.TrimSpace(instanceID)
	if instanceID == "" {
		return view, nil
	}
	if l.credentials != nil {
		view.CredentialRegistered = l.credentials.HasCredential(ctx, accountID, instanceID)
	}
	evidenceID, err := l.snapshots.FindLatestIDByTypeAndInstance(ctx, "postgres_held_locks", instanceID)
	if err != nil {
		return nil, err
	}
	if evidenceID == "" {
		return view, nil
	}
	detail, err := l.loader.LoadEvidenceForInternalReuse(ctx, obsapp.Actor{UserID: userID}, evidenceID)
	if err != nil {
		// 数据范围拒绝/加载失败按无证据降级——与 session 复用同一 fail-closed 口径；
		// 错误只进日志不出响应。
		logger.From(ctx).Warn("postgres direct evidence loadback skipped",
			logger.String("evidence_id", evidenceID), logger.Error(err))
		return view, nil
	}
	if detail == nil || len(detail.Payload) == 0 {
		return view, nil
	}
	result := &aiapp.PostgresHeldLocksEvidenceResult{}
	if err := json.Unmarshal(detail.Payload, result); err != nil {
		logger.From(ctx).Warn("postgres direct evidence payload decode failed",
			logger.String("evidence_id", evidenceID), logger.Error(err))
		return view, nil
	}
	if result.EvidenceID == "" {
		result.EvidenceID = detail.EvidenceID
	}
	view.Evidence = result
	return view, nil
}
