package huawei

// CBR 存储库原生只读采集（批次 H3）。ProviderRef=存储库 id——
// 与 CES SYS.CBR dim_name=instance_id 的对齐基于「CBR 监控实例即存储库」
// 语义假设，未经真实云账号验收（留 dev 实测）。

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
	cbr "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/cbr/v1"
	cbrmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/cbr/v1/model"
)

func newCBRClient(cred AKSKCredential, projectID, region string) (*cbr.CbrClient, error) {
	auth := basic.NewCredentialsBuilder().
		WithAk(cred.AccessKey).
		WithSk(cred.SecretKey).
		WithProjectId(projectID).
		Build()
	endpoint, err := resourceEndpointBuilder("cbr", region)
	if err != nil {
		return nil, err
	}
	client := cbr.NewCbrClient(
		cbr.CbrClientBuilder().
			WithEndpoints([]string{endpoint}).
			WithHttpConfig(config.DefaultHttpConfig().WithTimeout(defaultResourceTimeout)).
			WithCredential(auth).
			Build(),
	)
	if client == nil {
		return nil, apperr.New(apperr.CodeInternal, "create huawei cbr client failed")
	}
	return client, nil
}

// listCBR 列举 CBR 存储库。分页审计结论（native-first N1）：offset/limit 分页
// （页上限 100），短页即拉到底；截断探测内置，见 §13.1。
func (c *ResourceClient) listCBR(ctx context.Context, cred AKSKCredential, projectID, region string, budget int, epID string) (NativeTypeResult, error) {
	client, err := newCBRClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	pageLimit := int32(min(budget+1, 100))
	offset := int32(0)
	out := make([]domain.CloudResource, 0, budget+1)
	for len(out) <= budget {
		req := &cbrmodel.ListVaultRequest{Limit: &pageLimit, Offset: &offset, EnterpriseProjectId: epFilterPtr(epID)}
		resp, err := callNativeListWithRetry(ctx, region, "cbr list vaults page", func() (*cbrmodel.ListVaultResponse, error) {
			return client.ListVault(req)
		})
		if err != nil {
			logResourceError(ctx, "cbr", region, err)
			return NativeTypeResult{}, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.Vaults == nil || len(*resp.Vaults) == 0 {
			break
		}
		vaults := *resp.Vaults
		for _, vault := range vaults {
			out = append(out, mapCBRVault(region, vault))
			if len(out) > budget {
				break
			}
		}
		if len(out) > budget || int32(len(vaults)) < pageLimit {
			break
		}
		offset += pageLimit
	}
	return trimNativeTypeResult(out, budget), nil
}

// mapCBRVault 已验证字段（SDK model_vault）：id/name/description/resources。
// 保护资源数来自 resources 数组长度（存储库容量/用量在 billing 子结构，
// 字段口径未经真实云验证不展开）。
func mapCBRVault(region string, vault cbrmodel.Vault) domain.CloudResource {
	id := strings.TrimSpace(vault.Id)
	name := strings.TrimSpace(vault.Name)
	if name == "" {
		name = id
	}
	labels := map[string]string{}
	if v := strings.TrimSpace(vault.Name); v != "" {
		labels["vault_name"] = v
	}
	if v := strings.TrimSpace(natStr(vault.Description)); v != "" {
		labels["description"] = v
	}
	if len(vault.Resources) > 0 {
		labels["protected_resource_count"] = strconvI32(int32(len(vault.Resources)))
	}
	return domain.CloudResource{
		ResourceID:  "cbr-" + id,
		Name:        name,
		Type:        "cbr",
		Region:      region,
		ProviderRef: id,
		Labels:      labels,
	}
}
