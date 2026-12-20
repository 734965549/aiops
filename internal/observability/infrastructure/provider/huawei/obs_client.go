package huawei

// OBS 原生只读采集（批次 H2）。OBS 不在华为云统一 SDK 包内，
// 使用独立的 huaweicloud-sdk-go-obs：endpoint 走 OBS 域名、按 AK/SK 直连，
// 无 projectID 概念。ListBuckets 是账号级接口——返回所有区域的桶，
// 区域归属以 bucket.Location 为准，客户端按 Location==region 过滤，
// 保证多区域轮询时桶只在归属区域被发现一次。
//
// 分页审计结论（native-first N1）：不发送 MaxKeys——真机实测华为 OBS 对该参数
// 稳定返回 500；必须设置 QueryLocation=true，否则 Location 为空会导致区域过滤误杀全部桶。
// 若个别桶仍缺 Location，逐桶 GetBucketLocation 兜底。响应带 IsTruncated/NextMarker 时
// 仍按 Marker 防御性翻页；区域过滤在客户端侧进行，分页拉取不受过滤影响。
// 截断探测内置——按 budget+1 累计归属本区域的桶，超出 budget 判定 Truncated 并裁剪，见 §13.1。

import (
	"context"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/observability/domain"
	"github.com/huaweicloud/huaweicloud-sdk-go-obs/obs"
)

func newOBSClient(cred AKSKCredential, region string) (*obs.ObsClient, error) {
	endpoint, err := resourceEndpointBuilder("obs", region)
	if err != nil {
		return nil, err
	}
	return obs.New(strings.TrimSpace(cred.AccessKey), strings.TrimSpace(cred.SecretKey), endpoint)
}

func (c *ResourceClient) listOBS(ctx context.Context, cred AKSKCredential, projectID, region string, budget int) (NativeTypeResult, error) {
	client, err := newOBSClient(cred, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	defer client.Close()
	out := make([]domain.CloudResource, 0, budget+1)
	marker := ""
	for len(out) <= budget {
		input := &obs.ListBucketsInput{QueryLocation: true}
		if marker != "" {
			input.Marker = marker
		}
		output, err := callNativeListWithRetry(ctx, region, "obs list buckets page", func() (*obs.ListBucketsOutput, error) {
			return client.ListBuckets(input)
		})
		if err != nil {
			logResourceError(ctx, "obs", region, err)
			return NativeTypeResult{}, mapHuaweiAPIError(err)
		}
		if output == nil || len(output.Buckets) == 0 {
			break
		}
		for _, bucket := range output.Buckets {
			location := strings.TrimSpace(bucket.Location)
			if location == "" {
				location, err = resolveOBSBucketLocation(ctx, client, region, bucket.Name)
				if err != nil {
					logResourceError(ctx, "obs", region, err)
					return NativeTypeResult{}, mapHuaweiAPIError(err)
				}
			}
			if location != region {
				continue
			}
			bucket.Location = location
			out = append(out, mapOBSBucket(bucket))
			if len(out) > budget {
				break
			}
		}
		if len(out) > budget || !output.IsTruncated {
			break
		}
		marker = strings.TrimSpace(output.NextMarker)
		if marker == "" {
			break
		}
	}
	return trimNativeTypeResult(out, budget), nil
}

// resolveOBSBucketLocation 查询缺失的桶区域。ListBuckets+QueryLocation 真机已能返回
// Location，该路径只作兼容性兜底；失败必须使 obs 类型查询失败，不能静默丢弃归属未知的桶。
func resolveOBSBucketLocation(ctx context.Context, client *obs.ObsClient, region, bucketName string) (string, error) {
	bucketName = strings.TrimSpace(bucketName)
	if bucketName == "" {
		return "", nil
	}
	output, err := callNativeListWithRetry(ctx, region, "obs get bucket location", func() (*obs.GetBucketLocationOutput, error) {
		return client.GetBucketLocation(bucketName)
	})
	if err != nil {
		return "", err
	}
	if output == nil {
		return "", nil
	}
	return strings.TrimSpace(output.Location), nil
}

// mapOBSBucket 将 obs.Bucket 映射为 CloudResource。ProviderRef=桶名，
// 与 CES SYS.OBS dim_name=bucket_name 直接对齐（无需 EVS 式别名键）。
// ListBuckets 已验证字段：name/location/creation_date/bucket_type；
// 存储类别/版本控制在列举接口不可见（需逐桶 GetBucketStoragePolicy 等），
// 不为增强虚构字段。OBS 桶无状态机概念，Status 留空。
func mapOBSBucket(bucket obs.Bucket) domain.CloudResource {
	name := strings.TrimSpace(bucket.Name)
	region := strings.TrimSpace(bucket.Location)
	labels := map[string]string{}
	if bt := strings.TrimSpace(bucket.BucketType); bt != "" {
		labels["bucket_type"] = bt
	}
	if !bucket.CreationDate.IsZero() {
		labels["created_at"] = bucket.CreationDate.UTC().Format(time.RFC3339)
	}
	return domain.CloudResource{
		ResourceID:  "obs-" + name,
		Name:        name,
		Type:        "obs",
		Region:      region,
		ProviderRef: name,
		Labels:      labels,
	}
}
