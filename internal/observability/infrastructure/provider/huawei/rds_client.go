package huawei

// RDS 实例原生只读采集（native-first N1 从 resource_client.go 迁出）。
// 分页审计结论（N1）：offset/limit 分页（页上限 100），短页即拉到底；
// 截断探测内置——按 budget+1 拉取，超出 budget 判定 Truncated 并裁剪，见 §13.1。

import (
	"context"
	"strings"
	"sync"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
	rds "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/rds/v3"
	rdsmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/rds/v3/model"
)

func (c *ResourceClient) listRDS(ctx context.Context, cred AKSKCredential, projectID, region string, budget int, epID string) (NativeTypeResult, error) {
	client, err := newRDSClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	pageLimit := int32(min(budget+1, 100))
	offset := int32(0)
	out := make([]domain.CloudResource, 0, budget+1)
	for len(out) <= budget {
		req := &rdsmodel.ListInstancesRequest{
			Limit:  &pageLimit,
			Offset: &offset,
		}
		resp, err := callNativeListWithRetry(ctx, region, "rds list instances page", func() (*rdsmodel.ListInstancesResponse, error) {
			return client.ListInstances(req)
		})
		if err != nil {
			logResourceError(ctx, "rds", region, err)
			return NativeTypeResult{}, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.Instances == nil || len(*resp.Instances) == 0 {
			break
		}
		pageInstances := make([]rdsmodel.InstanceResponse, 0, len(*resp.Instances))
		for _, inst := range *resp.Instances {
			// N4b：SDK 请求无 EP 参数，客户端过滤——预算按命中行计额，翻页按原始页推进。
			if !epClientSideMatch(inst.EnterpriseProjectId, epID) {
				continue
			}
			pageInstances = append(pageInstances, inst)
			out = append(out, mapRDSInstance(region, inst))
			if len(out) > budget {
				break
			}
		}
		// 步骤 14.2 断点 7：MySQL 实例补充数据库代理地址（读写分离地址/内网域名），
		// 供 trace server.address 域名标签唯一解析；best-effort 失败不影响同步。
		attachRDSProxyLabels(ctx, client, pageInstances, out)
		if len(out) > budget || int32(len(*resp.Instances)) < pageLimit {
			break
		}
		offset += pageLimit
	}
	return trimNativeTypeResult(out, budget), nil
}

func newRDSClient(cred AKSKCredential, projectID, region string) (*rds.RdsClient, error) {
	auth := basic.NewCredentialsBuilder().
		WithAk(cred.AccessKey).
		WithSk(cred.SecretKey).
		WithProjectId(projectID).
		Build()
	endpoint, err := resourceEndpointBuilder("rds", region)
	if err != nil {
		return nil, err
	}
	client := rds.NewRdsClient(
		rds.RdsClientBuilder().
			WithEndpoints([]string{endpoint}).
			WithHttpConfig(config.DefaultHttpConfig().WithTimeout(defaultResourceTimeout)).
			WithCredential(auth).
			Build(),
	)
	if client == nil {
		return nil, apperr.New(apperr.CodeInternal, "create huawei rds client failed")
	}
	return client, nil
}

// attachRDSProxyLabels 为 MySQL 实例补充数据库代理地址标签（proxy_addresses / proxy_dns_names）。
// 只读 ListRdSforMySqlProxy；并发上限 6，失败静默跳过（best-effort，不阻断资产同步）。
func attachRDSProxyLabels(ctx context.Context, client *rds.RdsClient, instances []rdsmodel.InstanceResponse, resources []domain.CloudResource) {
	if client == nil || len(instances) == 0 || len(resources) == 0 {
		return
	}
	type proxyLabels struct {
		addresses []string
		dnsNames  []string
	}
	targets := make([]rdsmodel.InstanceResponse, 0, len(instances))
	for _, inst := range instances {
		engine := ""
		if inst.Datastore != nil {
			engine = strings.ToLower(strings.TrimSpace(inst.Datastore.Type.Value()))
		}
		if engine != "mysql" {
			continue
		}
		targets = append(targets, inst)
	}
	if len(targets) == 0 {
		return
	}
	sem := make(chan struct{}, 6)
	var mu sync.Mutex
	var wg sync.WaitGroup
	infos := map[string]*proxyLabels{}
	for _, inst := range targets {
		wg.Add(1)
		go func(inst rdsmodel.InstanceResponse) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			instanceID := strings.TrimSpace(inst.Id)
			if instanceID == "" {
				return
			}
			resp, err := client.ListRdSforMySqlProxy(&rdsmodel.ListRdSforMySqlProxyRequest{InstanceId: instanceID})
			if err != nil || resp == nil || resp.ProxyQueryInfoList == nil {
				return
			}
			collected := &proxyLabels{}
			for _, pool := range *resp.ProxyQueryInfoList {
				if pool.Proxy == nil {
					continue
				}
				if addr := ptrString(pool.Proxy.Address); addr != "" {
					collected.addresses = append(collected.addresses, addr)
				}
				if dnsName := strings.ToLower(ptrString(pool.Proxy.DnsName)); dnsName != "" {
					collected.dnsNames = append(collected.dnsNames, dnsName)
				}
			}
			if len(collected.addresses) == 0 && len(collected.dnsNames) == 0 {
				return
			}
			mu.Lock()
			infos[instanceID] = collected
			mu.Unlock()
		}(inst)
	}
	wg.Wait()
	for i := range resources {
		collected := infos[strings.TrimSpace(resources[i].ProviderRef)]
		if collected == nil {
			continue
		}
		if resources[i].Labels == nil {
			resources[i].Labels = map[string]string{}
		}
		if joined := strings.Join(dedupeStrings(collected.addresses), ","); joined != "" {
			resources[i].Labels["proxy_addresses"] = joined
		}
		if joined := strings.Join(dedupeStrings(collected.dnsNames), ","); joined != "" {
			resources[i].Labels["proxy_dns_names"] = joined
		}
	}
}
