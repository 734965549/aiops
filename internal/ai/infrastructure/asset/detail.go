package asset

import (
	"context"
	"strings"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	assetapp "github.com/734965549/aiops/internal/asset/application"
	apperr "github.com/734965549/aiops/pkg/errors"
)

const defaultAssetDetailTimeout = 5 * time.Second

// AssetDetailReader 是 assets.get 依赖的最小只读能力（由 assetapp.AssetService 实现）。
type AssetDetailReader interface {
	GetAssetDetailsForAgent(ctx context.Context, userID string, q assetapp.AgentAssetDetailQuery) ([]assetapp.AgentAssetDetail, error)
}

// DetailAdapter 实现 aiapp.AssetDetailPort（批次 J5a）。
// 数据范围由 asset 应用层在对象级完成；本层只做错误→观测状态的忠实映射与超时收敛。
type DetailAdapter struct {
	reader  AssetDetailReader
	timeout time.Duration
}

func NewDetailAdapter(reader AssetDetailReader, timeout time.Duration) *DetailAdapter {
	if timeout <= 0 {
		timeout = defaultAssetDetailTimeout
	}
	return &DetailAdapter{reader: reader, timeout: timeout}
}

var _ aiapp.AssetDetailPort = (*DetailAdapter)(nil)

// Get 读取 CMDB 资产详情；业务失败以 Result.Status 表达（与 resources.list 同一降级口径）。
func (a *DetailAdapter) Get(ctx context.Context, userID string, q aiapp.AssetDetailQuery) (*aiapp.AssetDetailResult, error) {
	if a == nil || a.reader == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "ai asset detail reader is not configured")
	}
	queryCtx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	items, err := a.reader.GetAssetDetailsForAgent(queryCtx, userID, assetapp.AgentAssetDetailQuery{
		AssetID: strings.TrimSpace(q.AssetID),
		Keyword: strings.TrimSpace(q.Keyword),
		Limit:   q.Limit,
	})
	if err != nil {
		if apperr.CodeOf(err) == apperr.CodePermissionDenied {
			return &aiapp.AssetDetailResult{Status: aiapp.EvidenceStatusPermissionDenied, Reason: "data_scope_denied"}, nil
		}
		return &aiapp.AssetDetailResult{Status: aiapp.EvidenceStatusError, Reason: "asset detail query failed"}, nil
	}
	if len(items) == 0 && strings.TrimSpace(q.AssetID) != "" {
		return &aiapp.AssetDetailResult{Status: aiapp.EvidenceStatusSkipped, Reason: "asset_not_found"}, nil
	}
	out := &aiapp.AssetDetailResult{Status: aiapp.EvidenceStatusOK, Assets: make([]aiapp.AssetDetail, 0, len(items))}
	for _, item := range items {
		out.Assets = append(out.Assets, aiapp.AssetDetail{
			AssetType: item.AssetType, AssetID: item.AssetID, Name: item.Name,
			Environment: item.Environment, Namespace: item.Namespace, Description: item.Description,
			Origin: item.Origin, ServiceNames: append([]string(nil), item.ServiceNames...),
			ResourceCount: item.ResourceCount, ResourceType: item.ResourceType,
			ApplicationID: item.ApplicationID, ApplicationName: item.ApplicationName,
			Source: item.Source, Verified: item.Verified, VerifySource: item.VerifySource,
			TrustLevel: item.TrustLevel, CloudType: item.CloudType, CloudID: item.CloudID,
			Region: item.Region, AccountID: item.AccountID, SyncStatus: item.SyncStatus,
		})
	}
	return out, nil
}
