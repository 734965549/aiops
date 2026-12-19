package huawei

// 类型分发器（H3 从 resource_client.go 迁出——该文件持续触及架构基线，
// 分发 switch 随类型增长是主要膨胀源）。新增类型：注册 supportedCloudResourceTypes
// 并在本 switch 增加分支即可。
//
// native-first N1：所有分支统一返回 NativeTypeResult（逐类型分页/截断/子服务失败语义），
// 见 docs/adr-huawei-native-first-sync.md 决策 2。

import (
	"context"

	apperr "github.com/734965549/aiops/pkg/errors"
)

func (c *ResourceClient) listByType(
	ctx context.Context,
	cred AKSKCredential,
	projectID, region, resourceType string,
	budget int,
) (NativeTypeResult, error) {
	switch resourceType {
	case "ecs":
		return c.listECS(ctx, cred, projectID, region, budget)
	case "rds":
		return c.listRDS(ctx, cred, projectID, region, budget)
	case "elb":
		return c.listELB(ctx, cred, projectID, region, budget)
	case "cce":
		return c.listCCE(ctx, cred, projectID, region, budget)
	case "evs":
		return c.listEVS(ctx, cred, projectID, region, budget)
	case "obs":
		return c.listOBS(ctx, cred, projectID, region, budget)
	case "nat":
		return c.listNAT(ctx, cred, projectID, region, budget)
	case "vpcep":
		return c.listVPCEP(ctx, cred, projectID, region, budget)
	case "cbr":
		return c.listCBR(ctx, cred, projectID, region, budget)
	case "vpc":
		return c.listVPC(ctx, cred, projectID, region, budget)
	case "eip":
		return c.listEIP(ctx, cred, projectID, region, budget)
	case "bandwidth":
		return c.listBandwidth(ctx, cred, projectID, region, budget)
	case "subnet":
		return c.listSubnet(ctx, cred, projectID, region, budget)
	case "peering":
		return c.listPeering(ctx, cred, projectID, region, budget)
	case "dcs":
		return c.listDCS(ctx, cred, projectID, region, budget)
	case "dms":
		return c.listDMS(ctx, cred, projectID, region, budget)
	default:
		return NativeTypeResult{}, apperr.New(apperr.CodeInvalidArgument, "unsupported cloud resource type")
	}
}
