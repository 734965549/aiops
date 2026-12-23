package application

import (
	"context"
	"strings"

	"github.com/734965549/aiops/pkg/logger"
)

// 巡检证据范围解析（3.7d 真实化）：服务目标只来自 CMDB 已验证观测别名层，
// region 只来自账号登记——任何一层缺失都如实记 timeline/显式失败，不得臆造。

// inspectionServiceTargetCap 是单次 run 的服务目标数上限：check × service
// 组合放大查询量，超限截断并记 timeline（由调用方通过返回长度差感知）。
const inspectionServiceTargetCap = 8

// resolveRegion 解析巡检 region：账号登记的首个 region；无登记或查询失败
// 返回空串（provider 语义各自处理，华为 CES 会自然失败并如实记录）。
func (s *RunService) resolveRegion(ctx context.Context, accountID string) string {
	if s.accounts == nil || strings.TrimSpace(accountID) == "" {
		return ""
	}
	region, err := s.accounts.DefaultRegion(ctx, accountID)
	if err != nil {
		logger.From(ctx).Warn("inspection scope region resolution failed",
			logger.String("account_id", accountID), logger.Error(err))
		return ""
	}
	return region
}

// resolveServiceTargets 汇总范围内全部应用的已验证观测服务名（去重、保序、
// 上限截断）。未验证别名层按 asset 域契约不参与；应用查询失败只记日志，
// 不阻断其他应用的解析。
func (s *RunService) resolveServiceTargets(ctx context.Context, applicationIDs []string) []string {
	ordered, _ := s.resolveServiceTargetsWithOwner(ctx, applicationIDs)
	return ordered
}

// resolveServiceTargetsWithOwner 单遍产出保序服务列表与 service→applicationID
// 归属映射（3.6d 拓扑富化按应用解析拓扑边；保序是采集确定性要求）。
func (s *RunService) resolveServiceTargetsWithOwner(ctx context.Context, applicationIDs []string) ([]string, map[string]string) {
	ordered, owner, _ := s.resolveServiceTargetsWithOwnerMeta(ctx, applicationIDs)
	return ordered, owner
}

// resolveServiceTargetsWithOwnerMeta 在应用已验证观测别名之外，经可选
// serviceResolver 补充应用名/依赖候选（只读取证，保留来源可信级别），
// 返回是否使用了回退候选供时间线记录。
func (s *RunService) resolveServiceTargetsWithOwnerMeta(ctx context.Context, applicationIDs []string) ([]string, map[string]string, bool) {
	ordered := []string{}
	owner := map[string]string{}
	if s.catalog != nil {
		for _, appID := range applicationIDs {
			info, err := s.catalog.GetByID(ctx, appID)
			if err != nil {
				logger.From(ctx).Warn("inspection scope application resolution failed",
					logger.String("application_id", appID), logger.Error(err))
				continue
			}
			if info == nil {
				continue
			}
			for _, name := range info.ObservabilityServiceNames {
				name = strings.TrimSpace(name)
				if name == "" {
					continue
				}
				if _, dup := owner[name]; dup {
					continue
				}
				owner[name] = appID
				ordered = append(ordered, name)
				if len(ordered) >= inspectionServiceTargetCap {
					return ordered, owner, false
				}
			}
		}
	}
	fallbackUsed := false
	if s.serviceResolver != nil && len(applicationIDs) > 0 && len(ordered) < inspectionServiceTargetCap {
		candidates, err := s.serviceResolver.ResolveServiceCandidates(ctx, ServiceResolutionQuery{ApplicationIDs: applicationIDs})
		if err != nil {
			logger.From(ctx).Warn("inspection service candidate resolution failed", logger.Error(err))
		} else {
			for _, candidate := range candidates {
				name := strings.TrimSpace(candidate.Name)
				if name == "" {
					continue
				}
				if _, dup := owner[name]; dup {
					continue
				}
				owner[name] = candidate.ApplicationID
				ordered = append(ordered, name)
				fallbackUsed = true
				if len(ordered) >= inspectionServiceTargetCap {
					break
				}
			}
		}
	}
	return ordered, owner, fallbackUsed
}

// isServiceDependentCheck 判定检查项是否需要服务归因目标。
func isServiceDependentCheck(check string) bool {
	return strings.HasPrefix(check, "traces.") || strings.HasPrefix(check, "logs.")
}

// serviceLabel 时间线中的服务标签（空目标可读化）。
func serviceLabel(service string) string {
	if service == "" {
		return "-"
	}
	return service
}

// --- 批次 N7：metrics dimensions 真实化 ---

// inspectionDimensionTargetCap 是单 check 维度目标数上限：维度 × check 组合
// 放大采集量，超限截断（防爆语义与 service target cap 一致）。
const inspectionDimensionTargetCap = 8

// cesNamespaceForResourceType 资源类型→华为 CES namespace 映射。未登记的
// 类型返回空串——调用方按兼容语义回退 SYS.ECS 并如实记 timeline。
var cesNamespaceForResourceType = map[string]string{
	"host":     "SYS.ECS",
	"database": "SYS.RDS",
}

// cesDimensionKeyForNamespace 维度键按 namespace 派生（ECS/RDS 实例键名不同）。
func cesDimensionKeyForNamespace(namespace string) string {
	switch namespace {
	case "SYS.RDS":
		return "rds_instance_id"
	default:
		return "instance_id"
	}
}

// namespaceForResourceTypes 按策略 resource_types 解析 metrics namespace：
// 首个命中映射表的类型生效；空集/未命中默认 SYS.ECS（兼容既有行为）。
func namespaceForResourceTypes(resourceTypes []string) string {
	for _, rt := range resourceTypes {
		if ns, ok := cesNamespaceForResourceType[strings.TrimSpace(rt)]; ok {
			return ns
		}
	}
	return "SYS.ECS"
}

// metricDimensionTarget 一个 metrics 维度采集目标。
type metricDimensionTarget struct {
	Dimensions map[string]string
	Label      string // cloud_resource_id，归因与 timeline 用
}

// resolveMetricTargets 按 CMDB 应用关联资源解析 metrics 维度目标：
//   - 只取 cloud_resource_id 非空的资源（空者无法定位云侧实体，不参与）；
//   - 策略 resource_types 非空时按类型过滤；
//   - 去重、保序、上限截断；无资源仓储或全部缺席时返回空集——
//     调用方打 no_dimension_resources 诚实缺失，不回退 namespace 级聚合。
func (s *RunService) resolveMetricTargets(ctx context.Context, applicationIDs, resourceTypes []string, namespace string) []metricDimensionTarget {
	targets := []metricDimensionTarget{}
	if s.resources == nil {
		return targets
	}
	typeFilter := map[string]bool{}
	for _, rt := range resourceTypes {
		if rt = strings.TrimSpace(rt); rt != "" {
			typeFilter[rt] = true
		}
	}
	dimKey := cesDimensionKeyForNamespace(namespace)
	seen := map[string]bool{}
	for _, appID := range applicationIDs {
		resources, err := s.resources.ListResources(ctx, appID)
		if err != nil {
			logger.From(ctx).Warn("inspection scope resource resolution failed",
				logger.String("application_id", appID), logger.Error(err))
			continue
		}
		for _, r := range resources {
			cloudID := strings.TrimSpace(r.CloudResourceID)
			if cloudID == "" || seen[cloudID] {
				continue
			}
			if len(typeFilter) > 0 && !typeFilter[strings.TrimSpace(r.ResourceType)] {
				continue
			}
			seen[cloudID] = true
			targets = append(targets, metricDimensionTarget{
				Dimensions: map[string]string{dimKey: cloudID},
				Label:      cloudID,
			})
			if len(targets) >= inspectionDimensionTargetCap {
				return targets
			}
		}
	}
	return targets
}
