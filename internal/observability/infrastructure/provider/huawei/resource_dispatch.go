package huawei

// 类型分发器（H3 从 resource_client.go 迁出——该文件持续触及架构基线，
// 分发 switch 随类型增长是主要膨胀源）。新增类型：注册 supportedCloudResourceTypes
// 并在本 switch 增加分支即可。

import (
	"context"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

func (c *ResourceClient) listByType(
	ctx context.Context,
	cred AKSKCredential,
	projectID, region, resourceType string,
	limit int,
) ([]domain.CloudResource, []string, error) {
	switch resourceType {
	case "ecs":
		items, err := c.listECS(ctx, cred, projectID, region, limit)
		return items, nil, err
	case "rds":
		items, err := c.listRDS(ctx, cred, projectID, region, limit)
		return items, nil, err
	case "elb":
		items, err := c.listELB(ctx, cred, projectID, region, limit)
		return items, nil, err
	case "cce":
		items, err := c.listCCE(ctx, cred, projectID, region, limit)
		return items, nil, err
	case "evs":
		items, err := c.listEVS(ctx, cred, projectID, region, limit)
		return items, nil, err
	case "obs":
		items, err := c.listOBS(ctx, cred, projectID, region, limit)
		return items, nil, err
	case "nat":
		items, err := c.listNAT(ctx, cred, projectID, region, limit)
		return items, nil, err
	case "vpcep":
		items, err := c.listVPCEP(ctx, cred, projectID, region, limit)
		return items, nil, err
	case "cbr":
		items, err := c.listCBR(ctx, cred, projectID, region, limit)
		return items, nil, err
	case "vpc":
		return c.listVPC(ctx, cred, projectID, region, limit)
	case "eip":
		items, err := c.listEIP(ctx, cred, projectID, region, limit)
		return items, nil, err
	case "bandwidth":
		items, err := c.listBandwidth(ctx, cred, projectID, region, limit)
		return items, nil, err
	case "subnet":
		items, err := c.listSubnet(ctx, cred, projectID, region, limit)
		return items, nil, err
	case "peering":
		items, err := c.listPeering(ctx, cred, projectID, region, limit)
		return items, nil, err
	case "dcs":
		items, err := c.listDCS(ctx, cred, projectID, region, limit)
		return items, nil, err
	case "dms":
		return c.listDMS(ctx, cred, projectID, region, limit)
	default:
		return nil, nil, apperr.New(apperr.CodeInvalidArgument, "unsupported cloud resource type")
	}
}
