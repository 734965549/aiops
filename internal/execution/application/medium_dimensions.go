package application

import (
	"strings"

	"github.com/734965549/aiops/internal/execution/domain"
)

// 批次 J4：介体维度组合匹配（ops/execution-contract.md §5.1）。
//
// 逐维度规则（environment/region/network_zone 同构）：
//   - 约束为空：该维度不过滤；
//   - 约束非空、介体同名字段为空：通配命中（维度未标注的存量介体保持历史行为，运维补标后获得隔离）；
//   - 约束非空、介体非空：必须精确相等，否则排除。
//
// exactMatches 统计双方非空且相等的维度数，用于排序——显式标注且精确命中的介体优先于通配介体。

// mediumDimensionMatch 评估单介体对一组维度约束的相干性。
// 返回 compatible=false 时 conflict 指明首个冲突维度（如实排除原因用）。
func mediumDimensionMatch(medium *domain.ExecutionMedium, environment, region, networkZone string) (compatible bool, exactMatches int, conflict string) {
	type dim struct {
		name       string
		constraint string
		mediumVal  string
	}
	dims := []dim{
		{"environment", strings.TrimSpace(environment), strings.TrimSpace(medium.Environment)},
		{"region", strings.TrimSpace(region), strings.TrimSpace(medium.Region)},
		{"network_zone", strings.TrimSpace(networkZone), strings.TrimSpace(medium.NetworkZone)},
	}
	compatible = true
	for _, d := range dims {
		if d.constraint == "" {
			continue
		}
		if d.mediumVal == "" {
			continue // 通配：不计精确命中也不冲突
		}
		if d.mediumVal != d.constraint {
			return false, exactMatches, d.name
		}
		exactMatches++
	}
	return compatible, exactMatches, ""
}
