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
	enterpriseProjectID string,
	hints NativeScanHints,
) (NativeTypeResult, error) {
	ep := enterpriseProjectID
	switch resourceType {
	case "ecs":
		return c.listECS(ctx, cred, projectID, region, budget, ep)
	case "rds":
		return c.listRDS(ctx, cred, projectID, region, budget, ep)
	case "elb":
		return c.listELB(ctx, cred, projectID, region, budget, ep)
	case "cce":
		// cce 集群/节点无 EP 概念（EP 透明类型，见 ADR N4b 能力矩阵），不消费 ep。
		return c.listCCE(ctx, cred, projectID, region, budget)
	case "evs":
		return c.listEVS(ctx, cred, projectID, region, budget, ep)
	case "obs":
		return c.listOBS(ctx, cred, projectID, region, budget)
	case "nat":
		return c.listNAT(ctx, cred, projectID, region, budget, ep)
	case "vpcep":
		// vpcep 无 EP 概念（EP 透明类型），不消费 ep。
		return c.listVPCEP(ctx, cred, projectID, region, budget)
	case "cbr":
		return c.listCBR(ctx, cred, projectID, region, budget, ep)
	case "vpc":
		return c.listVPC(ctx, cred, projectID, region, budget, ep)
	case "eip":
		return c.listEIP(ctx, cred, projectID, region, budget, ep)
	case "bandwidth":
		return c.listBandwidth(ctx, cred, projectID, region, budget, ep)
	case "subnet":
		// subnet 无独立 EP（继承 VPC 归属但不携带），EP 透明类型，不消费 ep。
		return c.listSubnet(ctx, cred, projectID, region, budget)
	case "peering":
		return c.listPeering(ctx, cred, projectID, region, budget)
	case "dcs":
		return c.listDCS(ctx, cred, projectID, region, budget, ep)
	case "dms":
		return c.listDMS(ctx, cred, projectID, region, budget, ep)
	case "sfsturbo":
		return c.listSFSTurbo(ctx, cred, projectID, region, budget, ep)
	case "gaussdb_mysql":
		return c.listGaussDBMySQL(ctx, cred, projectID, region, budget, ep)
	case "gaussdb_nosql":
		return c.listGaussDBNoSQL(ctx, cred, projectID, region, budget, ep)
	case "gaussdb_opengauss":
		return c.listGaussDBOpenGauss(ctx, cred, projectID, region, budget, ep)
	case "dds":
		return c.listDDS(ctx, cred, projectID, region, budget, ep)
	case "css":
		return c.listCSS(ctx, cred, projectID, region, budget, ep)
	case "ddm":
		return c.listDDM(ctx, cred, projectID, region, budget, ep)
	case "mrs":
		return c.listMRS(ctx, cred, projectID, region, budget, ep)
	case "vpn":
		return c.listVPN(ctx, cred, projectID, region, budget, ep)
	case "dns":
		return c.listDNS(ctx, cred, projectID, region, budget, ep, hints)
	case "cloudtable":
		return c.listCloudTable(ctx, cred, projectID, region, budget, ep)
	case "er":
		return c.listER(ctx, cred, projectID, region, budget, ep)
	case "smn":
		return c.listSMN(ctx, cred, projectID, region, budget, ep)
	default:
		return NativeTypeResult{}, apperr.New(apperr.CodeInvalidArgument, "unsupported cloud resource type")
	}
}
