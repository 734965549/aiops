package huawei

// OBS 原生只读采集（批次 H2）。OBS 不在华为云统一 SDK 包内，
// 使用独立的 huaweicloud-sdk-go-obs：endpoint 走 OBS 域名、按 AK/SK 直连，
// 无 projectID 概念。ListBuckets 是账号级接口——返回所有区域的桶，
// 区域归属以 bucket.Location 为准，客户端按 Location==region 过滤，
// 保证多区域轮询时桶只在归属区域被发现一次。

import (
	"context"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/observability/domain"
	"github.com/huaweicloud/huaweicloud-sdk-go-obs/obs"
)

const obsListPageSize = 100

func newOBSClient(cred AKSKCredential, region string) (*obs.ObsClient, error) {
	endpoint := "https://obs." + strings.TrimSpace(region) + ".myhuaweicloud.com"
	return obs.New(strings.TrimSpace(cred.AccessKey), strings.TrimSpace(cred.SecretKey), endpoint)
}

func (c *ResourceClient) listOBS(ctx context.Context, cred AKSKCredential, projectID, region string, limit int) ([]domain.CloudResource, error) {
	client, err := newOBSClient(cred, region)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	out := make([]domain.CloudResource, 0, limit)
	marker := ""
	for len(out) < limit {
		input := &obs.ListBucketsInput{MaxKeys: obsListPageSize}
		if marker != "" {
			input.Marker = marker
		}
		output, err := client.ListBuckets(input)
		if err != nil {
			logResourceError(ctx, "obs", region, err)
			return nil, mapHuaweiAPIError(err)
		}
		if output == nil || len(output.Buckets) == 0 {
			break
		}
		for _, bucket := range output.Buckets {
			if strings.TrimSpace(bucket.Location) != region {
				continue
			}
			out = append(out, mapOBSBucket(bucket))
			if len(out) >= limit {
				break
			}
		}
		if !output.IsTruncated {
			break
		}
		marker = strings.TrimSpace(output.NextMarker)
		if marker == "" {
			break
		}
	}
	return out, nil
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
