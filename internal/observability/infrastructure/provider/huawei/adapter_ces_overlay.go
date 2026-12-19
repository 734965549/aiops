package huawei

import (
	"context"
	"strings"

	obsapp "github.com/734965549/aiops/internal/observability/application"
	"github.com/734965549/aiops/internal/observability/domain"
	"github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
)

// N4a：native 模式 CES 观测增强覆盖层，见 docs/adr-huawei-native-first-sync.md N4 与
// ops/huawei-ces-sync-contract.md。native-first 后资产行不再携带 ces_status/tag.* 等
// CES 观测键（ADR 缺口表如实登记）；ces_overlay=true 时在 native 逐类型发现完成后追加
// 一轮 CES 分组发现，把 CES 观测键按键值空间合并回 native 行 labels。
// 边界：best-effort——覆盖发现失败/截断只登记 summary，不影响 native 发现权威；
// 覆盖范围以 CES 资源组可见性为上界——不在任何被枚举资源组内的资源无法合并，这是
// 资源组中心 API 的结构性约束（ADR 决策 3 拒绝让发现本身依赖资源组，但观测增强
// 的可见性天然继承该约束）。

const (
	cesOverlayKeyStatus      = "ces_status"
	cesOverlayKeyEventStatus = "ces_event_status"
	cesOverlayKeyGroupID     = "resource_group_id"
	cesOverlayKeyGroupName   = "resource_group_name"
	cesOverlayKeyEP          = "enterprise_project_id"
	cesOverlayTagPrefix      = "tag."
)

// buildCESOverlayIndex 把 CES 发现行索引为 type -> key -> row。
// key 即 CES 行 ProviderRef（维度主值；EVS 为 disk_name 真实格式）。同一资源可能出现在
// 多个资源组（all_groups 并集）：first-wins 去重——重复行的 ces_status/tag.* 同源一致，
// 仅 resource_group_* 归属存在固有二义性（一个资源确属多组），任一组均为真实归属，如实接受。
func buildCESOverlayIndex(rows []domain.CloudResource) map[string]map[string]domain.CloudResource {
	index := make(map[string]map[string]domain.CloudResource, len(rows))
	for _, row := range rows {
		resType := strings.TrimSpace(row.Type)
		ref := strings.TrimSpace(row.ProviderRef)
		if resType == "" || ref == "" {
			continue
		}
		byKey, ok := index[resType]
		if !ok {
			byKey = make(map[string]domain.CloudResource)
			index[resType] = byKey
		}
		if _, exists := byKey[ref]; !exists {
			byKey[ref] = row
		}
	}
	return index
}

// cesOverlayLookupKeys 计算 native 行的匹配键序列：ProviderRef 主键；
// evs 追加 H1 真实格式别名键（与 hybrid 增强同一匹配代数，方向对称——hybrid 用 CES
// ProviderRef 查 native 索引，此处用 native 键序列查 CES 索引，键对相同故命中等价）。
func cesOverlayLookupKeys(res domain.CloudResource) []string {
	keys := make([]string, 0, 4)
	if ref := strings.TrimSpace(res.ProviderRef); ref != "" {
		keys = append(keys, ref)
	}
	if strings.TrimSpace(res.Type) == "evs" {
		keys = append(keys, evsNativeAliasKeys(res)...)
	}
	return keys
}

// mergeCESOverlayLabels 把 CES 行的观测键空间合并进 native 行 labels，返回合并键数。
// 统一 fill-if-absent：不覆盖 native 已有键——ces_status/tag.*/resource_group_* 键空间
// 与 native 键天然不相交，唯一可能碰撞的是 enterprise_project_id（部分类型原生响应
// 自带 EP），此时以 native 为准。
func mergeCESOverlayLabels(native *domain.CloudResource, ces domain.CloudResource) int {
	merged := 0
	if native.Labels == nil {
		native.Labels = map[string]string{}
	}
	for key, value := range ces.Labels {
		if !isCESOverlayKey(key) {
			continue
		}
		if strings.TrimSpace(value) == "" {
			continue
		}
		if _, exists := native.Labels[key]; exists {
			continue
		}
		native.Labels[key] = value
		merged++
	}
	return merged
}

func isCESOverlayKey(key string) bool {
	switch key {
	case cesOverlayKeyStatus, cesOverlayKeyEventStatus, cesOverlayKeyGroupID, cesOverlayKeyGroupName, cesOverlayKeyEP:
		return true
	}
	return strings.HasPrefix(key, cesOverlayTagPrefix)
}

// applyCESOverlay 执行一轮覆盖：CES 分组发现 -> 索引 -> 逐 native 行匹配合并。
// 返回 merged 行数与失败原因；任何失败只由调用方登记 summary——覆盖是增强不是权威，
// 不得让 CES 故障污染 native 发现结果（ADR 决策 3 的"观测增强"角色边界）。
func (a *Adapter) applyCESOverlay(ctx context.Context, cred AKSKCredential, projectID, region string, maxResources int, cfg obsapp.SyncModeConfig, nativeRows []domain.CloudResource) (matched int, overlayErr string, truncated bool) {
	if a.cesFullSync == nil {
		return 0, "ces resource discovery client is not configured", false
	}
	result, err := a.cesFullSync.ListCESResources(ctx, cred, CESResourceDiscoveryRequest{
		ProjectID:           projectID,
		Region:              region,
		EnterpriseProjectID: cfg.EnterpriseProjectID,
		ResourceGroupName:   cfg.ResolveResourceGroupName(region),
		ResourceGroupID:     cfg.ResolveResourceGroupID(region),
		MaxResources:        maxResources,
	})
	if err != nil {
		logger.From(ctx).Warn("huawei native ces overlay discovery failed",
			logger.String("region", region),
			logger.String("error_code", string(errors.CodeOf(err))),
		)
		return 0, errors.FromError(err).Message, false
	}
	if result == nil {
		return 0, "ces resource discovery returned empty result", false
	}
	index := buildCESOverlayIndex(result.Resources)
	for i := range nativeRows {
		byKey, ok := index[strings.TrimSpace(nativeRows[i].Type)]
		if !ok {
			continue
		}
		for _, key := range cesOverlayLookupKeys(nativeRows[i]) {
			cesRow, hit := byKey[key]
			if !hit {
				continue
			}
			mergeCESOverlayLabels(&nativeRows[i], cesRow)
			matched++
			break
		}
	}
	return matched, "", result.Summary.MaxResourcesReached
}
