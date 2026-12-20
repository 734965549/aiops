package application

// 云资源类型 -> 资产 resource_type/instance 的纯映射（契约 ops/huawei-ces-sync-contract.md §9.3）。
// 2026-12-20 从 sync_service.go 拆出：同步编排文件已超架构基线，纯映射职责独立演进。

import (
	"strings"

	obsdomain "github.com/734965549/aiops/internal/observability/domain"
)

func mapCloudResourceToAssetFields(cloud obsdomain.CloudResource) (resourceType, instance string) {
	switch strings.ToLower(strings.TrimSpace(cloud.Type)) {
	case "ecs":
		return "host", cloudProviderRef(cloud)
	case "evs", "obs", "sfs", "sfsturbo":
		return "storage", cloudProviderRef(cloud)
	case "vpc", "vpcep", "nat", "vpn", "dns", "er", "eip", "bandwidth", "subnet", "peering":
		// eip/bandwidth/subnet/peering 是 SYS.VPC 按 dim_name 拆出的网络子资源（契约 §9.3），
		// 2026-12-20 前缺省落入 default service，live 数据 eip=189/bandwidth=191/subnet=23/peering=51 全部误分类。
		return "network", cloudProviderRef(cloud)
	case "rds", "gaussdb_mysql", "gaussdb_nosql", "gaussdb_opengauss", "dds", "cloudtable":
		// SYS.RDS -> database，对齐 docs/huawei-ces-asset-sync-plan.md §9.3 namespace 映射表。
		return "database", cloudProviderRef(cloud)
	case "elb", "cce", "apm":
		return "service", cloudProviderRef(cloud)
	case "dcs", "dms", "css", "ddm", "mrs", "smn":
		return "middleware", cloudProviderRef(cloud)
	case "cbr":
		return "backup", cloudProviderRef(cloud)
	case "ces":
		return "monitor", cloudProviderRef(cloud)
	default:
		return "service", cloudProviderRef(cloud)
	}
}

func cloudProviderRef(cloud obsdomain.CloudResource) string {
	if cloud.Labels != nil {
		if v := strings.TrimSpace(cloud.Labels["instance_id"]); v != "" {
			return v
		}
	}
	if ref := strings.TrimSpace(cloud.ProviderRef); ref != "" {
		return ref
	}
	return strings.TrimSpace(cloud.ResourceID)
}
