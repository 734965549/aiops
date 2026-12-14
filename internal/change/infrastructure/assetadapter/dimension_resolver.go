// Package assetadapter 适配 Change 应用维度解析端口到 Asset 应用服务
// （adr-global-context-switcher 决策 1.2：维度锚定应用，拷贝快照写入变更单）。
package assetadapter

import (
	"context"
	"errors"

	assetapp "github.com/734965549/aiops/internal/asset/application"
	"github.com/734965549/aiops/internal/change/application"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// DimensionResolver 应用维度解析适配器。
type DimensionResolver struct {
	assets *assetapp.AssetService
}

// NewDimensionResolver 构造适配器。
func NewDimensionResolver(assets *assetapp.AssetService) *DimensionResolver {
	return &DimensionResolver{assets: assets}
}

// ResolveDimensions 按 application_id 解析维度锚点值；应用不存在返回 found=false（非错误——
// v1 简建模下 application_id 为自由文本，未登记应用合法存在）。
// 注意：asset 服务错误经 MapSentinels 转换后无 cause 链，只能按错误码识别 not-found。
func (r *DimensionResolver) ResolveDimensions(ctx context.Context, applicationID string) (application.ApplicationDimensions, bool, error) {
	if r == nil || r.assets == nil {
		return application.ApplicationDimensions{}, false, nil
	}
	dto, err := r.assets.GetApplication(ctx, applicationID)
	if err != nil {
		var bizErr *apperr.Error
		if errors.As(err, &bizErr) && bizErr.Code == apperr.CodeNotFound {
			return application.ApplicationDimensions{}, false, nil
		}
		return application.ApplicationDimensions{}, false, err
	}
	return application.ApplicationDimensions{
		BusinessLine: dto.BusinessLine,
		Environment:  dto.Environment,
		Cluster:      dto.Cluster,
	}, true, nil
}
