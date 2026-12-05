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
	ordered := []string{}
	owner := map[string]string{}
	if s.catalog == nil {
		return ordered, owner
	}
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
				return ordered, owner
			}
		}
	}
	return ordered, owner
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
