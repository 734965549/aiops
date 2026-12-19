package huawei

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/huaweicloud/huaweicloud-sdk-go-obs/obs"
)

const defaultResourceTimeout = 30 * time.Second

var supportedCloudResourceTypes = []string{"ecs", "cce", "rds", "elb", "evs", "vpc", "dcs", "dms", "eip", "bandwidth", "subnet", "peering", "obs", "nat", "vpcep", "cbr"}

// ResourceDiscoveryClient 华为云资源只读发现客户端（native-first N1 重构）。
//
// ListTypeResources 按单资源类型分页拉取并返回逐类型结果 NativeTypeResult：
// 截断探测在客户端内部完成（按 budget+1 拉取），不再把多类型扁平合并进同一返回切片——
// 逐类型 complete/truncated/partial 语义是 stale 门控的权威输入，扁平合并会丢失该信息，
// 见 docs/adr-huawei-native-first-sync.md 决策 2 与 ops/huawei-ces-sync-contract.md §13.1。
type ResourceDiscoveryClient interface {
	ListTypeResources(ctx context.Context, cred AKSKCredential, projectID, region, resourceType string, budget int) (NativeTypeResult, error)
}

// ResourceClient 封装 ECS/CCE/RDS/ELB/EVS/OBS/NAT/VPCEP/CBR/VPC/EIP/Bandwidth/Subnet/Peering/DCS/DMS
// 原生只读 List API；逐类型实现分布在 ecs_client.go / elb_cce_client.go / vpc_client.go /
// dms_client.go 等按类型拆分的文件中。
type ResourceClient struct{}

func NewResourceClient() *ResourceClient {
	return &ResourceClient{}
}

var _ ResourceDiscoveryClient = (*ResourceClient)(nil)

func (c *ResourceClient) ListTypeResources(
	ctx context.Context,
	cred AKSKCredential,
	projectID, region, resourceType string,
	budget int,
) (NativeTypeResult, error) {
	if c == nil {
		return NativeTypeResult{}, apperr.New(apperr.CodeUnavailable, "huawei resource client is not configured")
	}
	projectID = strings.TrimSpace(projectID)
	region = strings.TrimSpace(region)
	if projectID == "" || region == "" {
		return NativeTypeResult{}, apperr.New(apperr.CodeInvalidArgument, "project_id and region are required")
	}
	if strings.TrimSpace(cred.AccessKey) == "" || strings.TrimSpace(cred.SecretKey) == "" {
		return NativeTypeResult{}, apperr.New(apperr.CodeFailedPrecondition, "huawei ak/sk credential is required")
	}
	if err := ctx.Err(); err != nil {
		return NativeTypeResult{}, mapHuaweiAPIError(err)
	}
	if budget <= 0 {
		budget = 100
	}
	resourceType = strings.ToLower(strings.TrimSpace(resourceType))
	if !isSupportedCloudResourceType(resourceType) {
		return NativeTypeResult{}, apperr.New(apperr.CodeInvalidArgument, "unsupported cloud resource type")
	}
	return c.listByType(ctx, cred, projectID, region, resourceType, budget)
}

func mapHuaweiAPIError(err error) error {
	// OBS 独立 SDK 的错误类型不参与统一 SDK ServiceResponseError 链，
	// 按 OBS 错误码映射认证/授权语义，其余回落通用不可用。
	// 批次 X10：errors.As 目标类型双修——SDK 实际返回 *obs.ObsError，
	// 值类型目标永不匹配导致认证语义与错误细节全丢（活体验收发现：OBS 失败仅见笼统 INTERNAL）。
	var obsErrPtr *obs.ObsError
	var obsErr obs.ObsError
	matched := errors.As(err, &obsErrPtr)
	if matched {
		obsErr = *obsErrPtr
	} else {
		matched = errors.As(err, &obsErr)
	}
	if matched {
		switch strings.ToUpper(strings.TrimSpace(obsErr.Code)) {
		case "ACCESSDENIED", "INVALIDACCESSKEYID", "SIGNATUREDOESNOTMATCH":
			return fmt.Errorf("%w: provider authentication failed", domain.ErrProviderUnavailable)
		}
		return fmt.Errorf("%w: huawei obs request failed", domain.ErrProviderUnavailable)
	}
	return mapCESError(err)
}

func isSupportedCloudResourceType(resourceType string) bool {
	for _, t := range supportedCloudResourceTypes {
		if t == resourceType {
			return true
		}
	}
	return false
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
