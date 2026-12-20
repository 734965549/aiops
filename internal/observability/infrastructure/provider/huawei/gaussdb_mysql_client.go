package huawei

// GaussDB MySQL 实例原生只读采集。ProviderRef=实例 id。
// 该 API 无 EP 请求参数；EP 过滤使用响应 enterprise_project_id 在客户端完成。

import (
	"context"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
	gaussdb "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/gaussdb/v3"
	gaussdbmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/gaussdb/v3/model"
)

func newGaussDBMySQLClient(cred AKSKCredential, projectID, region string) (*gaussdb.GaussDBClient, error) {
	auth := basic.NewCredentialsBuilder().
		WithAk(cred.AccessKey).
		WithSk(cred.SecretKey).
		WithProjectId(projectID).
		Build()
	endpoint, err := resourceEndpointBuilder("gaussdb", region)
	if err != nil {
		return nil, err
	}
	client := gaussdb.NewGaussDBClient(
		gaussdb.GaussDBClientBuilder().
			WithEndpoints([]string{endpoint}).
			WithHttpConfig(config.DefaultHttpConfig().WithTimeout(defaultResourceTimeout)).
			WithCredential(auth).
			Build(),
	)
	if client == nil {
		return nil, apperr.New(apperr.CodeInternal, "create huawei gaussdb mysql client failed")
	}
	return client, nil
}

// listGaussDBMySQL 列举 GaussDB MySQL 实例。分页审计：offset/limit（页上限 100），
// 短页即拉到底；截断探测内置，见 §13.1。
func (c *ResourceClient) listGaussDBMySQL(ctx context.Context, cred AKSKCredential, projectID, region string, budget int, epID string) (NativeTypeResult, error) {
	client, err := newGaussDBMySQLClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	pageLimit := int32(min(budget+1, 100))
	offset := int32(0)
	out := make([]domain.CloudResource, 0, budget+1)
	for len(out) <= budget {
		req := &gaussdbmodel.ListGaussMySqlInstancesRequest{Offset: &offset, Limit: &pageLimit}
		resp, err := callNativeListWithRetry(ctx, region, "gaussdb mysql list instances page", func() (*gaussdbmodel.ListGaussMySqlInstancesResponse, error) {
			return client.ListGaussMySqlInstances(req)
		})
		if err != nil {
			logResourceError(ctx, "gaussdb_mysql", region, err)
			return NativeTypeResult{}, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.Instances == nil || len(*resp.Instances) == 0 {
			break
		}
		instances := *resp.Instances
		for _, inst := range instances {
			if !epClientSideMatch(trimStringPtr(inst.EnterpriseProjectId), epID) {
				continue
			}
			out = append(out, mapGaussDBMySQLInstance(region, inst))
			if len(out) > budget {
				break
			}
		}
		if len(out) > budget || int32(len(instances)) < pageLimit {
			break
		}
		offset += int32(len(instances))
	}
	return trimNativeTypeResult(out, budget), nil
}

func mapGaussDBMySQLInstance(region string, inst gaussdbmodel.MysqlInstanceListInfo) domain.CloudResource {
	id := inst.Id
	name := firstNonEmpty(inst.Name, id)
	labels := map[string]string{}
	if v := trimStringPtr(inst.VpcId); v != "" {
		labels["vpc_id"] = v
	}
	if v := trimStringPtr(inst.SubnetId); v != "" {
		labels["subnet_id"] = v
	}
	if v := trimStringPtr(inst.SecurityGroupId); v != "" {
		labels["security_group_id"] = v
	}
	if v := trimStringPtr(inst.Type); v != "" {
		labels["instance_type"] = v
	}
	if v := trimStringPtr(inst.Port); v != "" {
		labels["port"] = v
	}
	if v := trimStringPtr(inst.FlavorRef); v != "" {
		labels["flavor_ref"] = v
	}
	if v := joinStringPtrList(inst.PrivateIps); v != "" {
		labels["private_ips"] = v
	}
	if v := joinStringPtrList(inst.PublicIps); v != "" {
		labels["public_ips"] = v
	}
	if inst.Datastore != nil {
		if inst.Datastore.Type != "" {
			labels["datastore_type"] = inst.Datastore.Type
		}
		if inst.Datastore.Version != "" {
			labels["datastore_version"] = inst.Datastore.Version
		}
		if inst.Datastore.KernelVersion != "" {
			labels["kernel_version"] = inst.Datastore.KernelVersion
		}
	}
	if v := trimStringPtr(inst.EnterpriseProjectId); v != "" {
		labels["enterprise_project_id"] = v
	}
	if v := trimStringPtr(inst.Created); v != "" {
		labels["created_at"] = v
	}
	if v := trimStringPtr(inst.Updated); v != "" {
		labels["updated_at"] = v
	}
	return domain.CloudResource{
		ResourceID:  "gaussdb-mysql-" + id,
		Name:        name,
		Type:        "gaussdb_mysql",
		Region:      region,
		Status:      trimStringPtr(inst.Status),
		ProviderRef: id,
		Labels:      labels,
	}
}
