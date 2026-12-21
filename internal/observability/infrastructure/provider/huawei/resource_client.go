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

var supportedCloudResourceTypes = []string{
	"ecs", "cce", "rds", "elb", "evs", "vpc", "dcs", "dms", "eip", "bandwidth", "subnet", "peering", "obs", "nat", "vpcep", "cbr",
	"sfsturbo", "gaussdb_mysql", "gaussdb_nosql", "gaussdb_opengauss", "dds", "css", "ddm", "mrs", "vpn", "dns", "cloudtable", "er", "smn",
}

// ResourceDiscoveryClient 华为云资源只读发现客户端（native-first N1 重构）。
//
// ListTypeResources 按单资源类型分页拉取并返回逐类型结果 NativeTypeResult：
// 截断探测在客户端内部完成（按 budget+1 拉取），不再把多类型扁平合并进同一返回切片——
// 逐类型 complete/truncated/partial 语义是 stale 门控的权威输入，扁平合并会丢失该信息，
// 见 docs/adr-huawei-native-first-sync.md 决策 2 与 ops/huawei-ces-sync-contract.md §13.1。
// NativeScanHints 透传扫描级上下文（多区域收口）。零值为默认行为：逐类型全量子查询，
// 与单区域/历史调用完全一致。
type NativeScanHints struct {
	// CanonicalGlobalRegion 账号级全局资源（当前仅 dns 公网域名）的规范入账区域。
	// 非空且当前扫描区域不等于它时，全局子查询整体跳过——同一全局资源不再按扫描
	// region 重复入账；等于它（或为空=无多区域上下文）时正常扫描。
	CanonicalGlobalRegion string
}

type ResourceDiscoveryClient interface {
	// enterpriseProjectID：EP 过滤配置 verbatim 透传（N4b）——空值不过滤（向后兼容），
	// all_granted_eps 按华为 EP 查询惯例透传；各类型按能力矩阵决定服务端/客户端/透明。
	ListTypeResources(ctx context.Context, cred AKSKCredential, projectID, region, resourceType string, budget int, enterpriseProjectID string, hints ...NativeScanHints) (NativeTypeResult, error)
}

// ResourceClient 封装 supportedCloudResourceTypes 中各类云资源的原生只读 List API；
// 逐类型实现分布在 ecs_client.go / elb_cce_client.go / vpc_client.go / dms_client.go /
// sfsturbo_client.go / gaussdb_*_client.go 等按类型拆分的文件中。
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
	enterpriseProjectID string,
	hints ...NativeScanHints,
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
	return c.listByType(ctx, cred, projectID, region, resourceType, budget, enterpriseProjectID, firstNativeScanHints(hints))
}

func firstNativeScanHints(hints []NativeScanHints) NativeScanHints {
	if len(hints) == 0 {
		return NativeScanHints{}
	}
	return hints[0]
}

// epFilterPtr 把 EP 配置透传为服务端过滤参数指针（N4b）：空值返回 nil（不传参=不过滤，
// 向后兼容）；all_granted_eps 与具体 EP id 均 verbatim 透传，语义由服务端定义。
func epFilterPtr(ep string) *string {
	ep = strings.TrimSpace(ep)
	if ep == "" {
		return nil
	}
	return &ep
}

// epClientSideMatch 客户端 EP 过滤判定（N4b——rds/dcs 的 SDK 请求无 EP 参数）：
// 空配置/all_granted_eps 不过滤（verbatim 语义对齐服务端口径）；具体 EP id 精确匹配
// 响应项携带的 EP 值。预算经济如实登记：逐类型预算按命中行计额，但翻页扫描按服务端
// 原始页推进——EP 外资源占比高的账号该类型扫描变慢，属客户端路径的固有代价。
func epClientSideMatch(itemEP, epFilter string) bool {
	f := strings.TrimSpace(epFilter)
	if f == "" || f == "all_granted_eps" {
		return true
	}
	return strings.TrimSpace(itemEP) == f
}

// epFilterListPtr 同 epFilterPtr，适配 ELB v3 等以数组承载 EP 过滤的 API 形态。
func epFilterListPtr(ep string) *[]string {
	ep = strings.TrimSpace(ep)
	if ep == "" {
		return nil
	}
	return &[]string{ep}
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
