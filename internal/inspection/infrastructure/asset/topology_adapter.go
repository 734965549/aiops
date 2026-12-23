package asset

import (
	"context"

	assetdomain "github.com/734965549/aiops/internal/asset/domain"
	"github.com/734965549/aiops/internal/inspection/application"
)

// TopologyAdapter 将 Asset 资源/关系仓储适配为 ResourceTopologyPort。
// 读取已物化的 T1+ CMDB 边（cloud_sync/ai_weave/manual/inferred/ai_auto），
// T0 假设边不进入巡检证据；查询时实时解析端点，不触发派生计算——与拓扑查询层语义一致。
type TopologyAdapter struct {
	resources assetdomain.ResourceRepository
	relations assetdomain.ResourceRelationRepository
}

// NewTopologyAdapter 构造适配器。
func NewTopologyAdapter(resources assetdomain.ResourceRepository, relations assetdomain.ResourceRelationRepository) *TopologyAdapter {
	return &TopologyAdapter{resources: resources, relations: relations}
}

// CloudTopologyEdges 返回应用全部资源的 T1+ 拓扑边（保持兼容方法名）。
// 任一端在应用资源集内即计入（捕捉外部 ELB/CCE 指向应用主机的边）；
// 集外端点按资源仓储逐个解析名称/类型，解析失败降级为业务 ID 展示。
func (a *TopologyAdapter) CloudTopologyEdges(ctx context.Context, applicationID string) ([]application.TopologyEdgeView, error) {
	if a == nil || a.resources == nil || a.relations == nil {
		return nil, nil
	}
	owned, err := a.resources.ListByApplicationID(ctx, applicationID)
	if err != nil || len(owned) == 0 {
		return nil, err
	}
	names := map[string][2]string{}
	ids := make([]string, 0, len(owned))
	for _, res := range owned {
		ids = append(ids, res.ID)
		names[res.ID] = [2]string{res.ResourceType, res.Name}
	}
	relations, err := a.relations.ListByResourceIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := []application.TopologyEdgeView{}
	for _, rel := range relations {
		trust := rel.TrustLevel
		if !assetdomain.IsTrustLevel(trust) {
			trust = assetdomain.DefaultTrustForRelationOrigin(rel.Origin)
		}
		// T0（hypothesis）边不作为事实进入巡检证据链。
		if trust == assetdomain.TrustT0 {
			continue
		}
		out = append(out, application.TopologyEdgeView{
			SourceType:   a.endpoint(ctx, names, rel.SourceResourceID, 0),
			SourceName:   a.endpoint(ctx, names, rel.SourceResourceID, 1),
			RelationType: rel.RelationType,
			TargetType:   a.endpoint(ctx, names, rel.TargetResourceID, 0),
			TargetName:   a.endpoint(ctx, names, rel.TargetResourceID, 1),
			Origin:       rel.Origin,
			TrustLevel:   trust,
		})
	}
	return out, nil
}

// endpoint 解析端点类型/名称；集外资源回退仓储查询，再失败降级为 ID。
func (a *TopologyAdapter) endpoint(ctx context.Context, names map[string][2]string, resourceID string, idx int) string {
	if pair, ok := names[resourceID]; ok {
		return pair[idx]
	}
	res, err := a.resources.GetByID(ctx, resourceID)
	if err != nil || res == nil {
		return resourceID
	}
	if idx == 0 {
		return res.ResourceType
	}
	return res.Name
}
