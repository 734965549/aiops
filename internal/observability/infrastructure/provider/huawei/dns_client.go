package huawei

// DNS 公网/内网域名原生只读采集，cloud_resource_type 统一为 dns。
// 公网与内网是独立子查询：任一失败不阻断另一个，失败 scope 记 warning 且结果标 Partial；
// 两者都失败才返回错误。
// 公网域名是华为云账号级全局资源（任意区域 endpoint 返回同一集合）：多区域扫描时仅在
// 规范区域（CanonicalGlobalRegion，账号配置区域按字典序最小者）入账；非规范区域整体跳过
// 公网子查询——既消除同 zone 多 region 副本，也避免公网子查询失败污染各区域 dns 类型
// complete 语义（stale 门控权威）。内网域名按区域入账（区域 VPC 关联资源）。

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
	dns "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/dns/v2"
	dnsmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/dns/v2/model"
)

func newDNSClient(cred AKSKCredential, projectID, region string) (*dns.DnsClient, error) {
	auth := basic.NewCredentialsBuilder().
		WithAk(cred.AccessKey).
		WithSk(cred.SecretKey).
		WithProjectId(projectID).
		Build()
	endpoint, err := resourceEndpointBuilder("dns", region)
	if err != nil {
		return nil, err
	}
	client := dns.NewDnsClient(
		dns.DnsClientBuilder().
			WithEndpoints([]string{endpoint}).
			WithHttpConfig(config.DefaultHttpConfig().WithTimeout(defaultResourceTimeout)).
			WithCredential(auth).
			Build(),
	)
	if client == nil {
		return nil, apperr.New(apperr.CodeInternal, "create huawei dns client failed")
	}
	return client, nil
}

func (c *ResourceClient) listDNS(ctx context.Context, cred AKSKCredential, projectID, region string, budget int, epID string, hints NativeScanHints) (NativeTypeResult, error) {
	// 多区域收口：非规范区域跳过账号级全局的公网域名子查询（含 API 调用本身），
	// 只扫描区域属性的内网域名。canonical 为空（无多区域上下文）时保持历史行为全量扫描。
	skipPublic := false
	if canonical := strings.TrimSpace(hints.CanonicalGlobalRegion); canonical != "" && !strings.EqualFold(strings.TrimSpace(region), canonical) {
		skipPublic = true
	}
	var publicRes NativeTypeResult
	var publicErr error
	if !skipPublic {
		publicRes, publicErr = c.listDNSPublicZones(ctx, cred, projectID, region, budget, epID)
	}
	privateRes, privateErr := c.listDNSPrivateZones(ctx, cred, projectID, region, budget, epID)
	if privateErr != nil && (skipPublic || publicErr != nil) {
		if publicErr != nil {
			return NativeTypeResult{}, publicErr
		}
		return NativeTypeResult{}, privateErr
	}
	result := NativeTypeResult{}
	if !skipPublic {
		if publicErr != nil {
			result.Warnings = append(result.Warnings, "dns.public")
			result.Partial = true
		} else {
			result.Resources = append(result.Resources, publicRes.Resources...)
			result.Truncated = result.Truncated || publicRes.Truncated
		}
	}
	if privateErr != nil {
		result.Warnings = append(result.Warnings, "dns.private")
		result.Partial = true
	} else {
		result.Resources = append(result.Resources, privateRes.Resources...)
		result.Truncated = result.Truncated || privateRes.Truncated
	}
	if len(result.Resources) > budget {
		result.Resources = result.Resources[:budget]
		result.Truncated = true
	}
	return result, nil
}

// listDNSPublicZones 列举公网域名。分页审计：limit/marker（页上限 500），
// 游标为上一页末条 zone id，短页即拉到底；截断探测内置，见 §13.1。
func (c *ResourceClient) listDNSPublicZones(ctx context.Context, cred AKSKCredential, projectID, region string, budget int, epID string) (NativeTypeResult, error) {
	client, err := newDNSClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	pageLimit := int32(min(budget+1, 500))
	zoneType := "public"
	marker := ""
	out := make([]domain.CloudResource, 0, budget+1)
	for len(out) <= budget {
		req := &dnsmodel.ListPublicZonesRequest{
			Type:                &zoneType,
			Limit:               &pageLimit,
			EnterpriseProjectId: epFilterPtr(epID),
		}
		if marker != "" {
			req.Marker = &marker
		}
		resp, err := callNativeListWithRetry(ctx, region, "dns list public zones page", func() (*dnsmodel.ListPublicZonesResponse, error) {
			return client.ListPublicZones(req)
		})
		if err != nil {
			logResourceError(ctx, "dns.public", region, err)
			return NativeTypeResult{}, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.Zones == nil || len(*resp.Zones) == 0 {
			break
		}
		zones := *resp.Zones
		for _, zone := range zones {
			out = append(out, mapDNSPublicZone(region, zone))
			if len(out) > budget {
				break
			}
		}
		if len(out) > budget || int32(len(zones)) < pageLimit {
			break
		}
		lastID := trimStringPtr(zones[len(zones)-1].Id)
		if lastID == "" {
			break
		}
		marker = lastID
	}
	return trimNativeTypeResult(out, budget), nil
}

// listDNSPrivateZones 列举内网域名。private 查询必须显式传 Type=private；
// 分页方式与公网域名一致。
func (c *ResourceClient) listDNSPrivateZones(ctx context.Context, cred AKSKCredential, projectID, region string, budget int, epID string) (NativeTypeResult, error) {
	client, err := newDNSClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	pageLimit := int32(min(budget+1, 500))
	marker := ""
	out := make([]domain.CloudResource, 0, budget+1)
	for len(out) <= budget {
		req := &dnsmodel.ListPrivateZonesRequest{
			Type:                "private",
			Limit:               &pageLimit,
			EnterpriseProjectId: epFilterPtr(epID),
		}
		if marker != "" {
			req.Marker = &marker
		}
		resp, err := callNativeListWithRetry(ctx, region, "dns list private zones page", func() (*dnsmodel.ListPrivateZonesResponse, error) {
			return client.ListPrivateZones(req)
		})
		if err != nil {
			logResourceError(ctx, "dns.private", region, err)
			return NativeTypeResult{}, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.Zones == nil || len(*resp.Zones) == 0 {
			break
		}
		zones := *resp.Zones
		for _, zone := range zones {
			out = append(out, mapDNSPrivateZone(region, zone))
			if len(out) > budget {
				break
			}
		}
		if len(out) > budget || int32(len(zones)) < pageLimit {
			break
		}
		lastID := trimStringPtr(zones[len(zones)-1].Id)
		if lastID == "" {
			break
		}
		marker = lastID
	}
	return trimNativeTypeResult(out, budget), nil
}

func mapDNSPublicZone(region string, zone dnsmodel.PublicZoneResp) domain.CloudResource {
	id := trimStringPtr(zone.Id)
	name := firstNonEmpty(trimStringPtr(zone.Name), id)
	labels := map[string]string{"kind": "public_zone"}
	putDNSZoneLabels(labels, zone.ZoneType, zone.Status, zone.RecordNum, zone.EnterpriseProjectId, zone.CreatedAt, zone.UpdatedAt)
	return domain.CloudResource{
		ResourceID:  "dns-public-" + id,
		Name:        name,
		Type:        "dns",
		Region:      region,
		Status:      trimStringPtr(zone.Status),
		ProviderRef: id,
		Labels:      labels,
	}
}

func mapDNSPrivateZone(region string, zone dnsmodel.PrivateZoneResp) domain.CloudResource {
	id := trimStringPtr(zone.Id)
	name := firstNonEmpty(trimStringPtr(zone.Name), id)
	labels := map[string]string{"kind": "private_zone"}
	putDNSZoneLabels(labels, zone.ZoneType, zone.Status, zone.RecordNum, zone.EnterpriseProjectId, zone.CreatedAt, zone.UpdatedAt)
	if v := trimStringPtr(zone.ProxyPattern); v != "" {
		labels["proxy_pattern"] = v
	}
	if zone.Routers != nil {
		routers := make([]string, 0, len(*zone.Routers))
		for _, router := range *zone.Routers {
			if v := trimStringPtr(router.RouterId); v != "" {
				routers = append(routers, v)
			}
		}
		if len(routers) > 0 {
			labels["router_ids"] = strings.Join(routers, ",")
		}
	}
	return domain.CloudResource{
		ResourceID:  "dns-private-" + id,
		Name:        name,
		Type:        "dns",
		Region:      region,
		Status:      trimStringPtr(zone.Status),
		ProviderRef: id,
		Labels:      labels,
	}
}

func putDNSZoneLabels(labels map[string]string, zoneType, status *string, recordNum *int32, ep, createdAt, updatedAt *string) {
	if v := trimStringPtr(zoneType); v != "" {
		labels["zone_type"] = v
	}
	if v := trimStringPtr(status); v != "" {
		labels["status"] = v
	}
	if recordNum != nil {
		labels["record_num"] = int32PtrLabel(recordNum)
	}
	if v := trimStringPtr(ep); v != "" {
		labels["enterprise_project_id"] = v
	}
	if v := trimStringPtr(createdAt); v != "" {
		labels["created_at"] = v
	}
	if v := trimStringPtr(updatedAt); v != "" {
		labels["updated_at"] = v
	}
}
