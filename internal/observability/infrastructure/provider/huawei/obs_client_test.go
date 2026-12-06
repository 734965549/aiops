package huawei

import (
	"context"
	"testing"
	"time"

	obsapp "github.com/734965549/aiops/internal/observability/application"
	"github.com/734965549/aiops/internal/observability/domain"
	"github.com/huaweicloud/huaweicloud-sdk-go-obs/obs"
)

func TestMapOBSBucket(t *testing.T) {
	bucket := obs.Bucket{
		Name:         "my-backup-bucket",
		Location:     "cn-south-1",
		BucketType:   "OBJECT",
		CreationDate: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}
	res := mapOBSBucket(bucket)
	if res.ResourceID != "obs-my-backup-bucket" || res.Type != "obs" || res.Region != "cn-south-1" {
		t.Fatalf("unexpected mapping: %+v", res)
	}
	// ProviderRef=桶名，与 CES SYS.OBS dim_name=bucket_name 直接对齐。
	if res.ProviderRef != "my-backup-bucket" {
		t.Fatalf("ProviderRef = %q, want bucket name", res.ProviderRef)
	}
	if res.Labels["bucket_type"] != "OBJECT" || res.Labels["created_at"] != "2026-01-02T03:04:05Z" {
		t.Fatalf("labels = %+v", res.Labels)
	}
}

func TestMapOBSBucketSparseFields(t *testing.T) {
	// 缺省字段不产生空 label——诚实表达列举接口的字段边界。
	res := mapOBSBucket(obs.Bucket{Name: "b", Location: "cn-north-4"})
	if _, ok := res.Labels["bucket_type"]; ok {
		t.Fatalf("empty bucket_type must not be emitted: %+v", res.Labels)
	}
	if _, ok := res.Labels["created_at"]; ok {
		t.Fatalf("zero creation date must not be emitted: %+v", res.Labels)
	}
}

// TestAdapterHybridEnrichmentOBSMatch 验证 H2 后 OBS hybrid 增强命中：
// CES ProviderRef=bucket_name 与原生桶名直接一致。
func TestAdapterHybridEnrichmentOBSMatch(t *testing.T) {
	provider, repo, vault := newTestCredentialProvider(t)
	const accountID = "acc-hybrid-obs"
	seedAKSKCredential(t, provider, repo, vault, accountID)
	cesMock := &mockCESDiscovery{result: &CESResourceDiscoveryResult{
		Resources: []domain.CloudResource{
			{ResourceID: "ces:r:SYS.OBS:o1", Name: "backup-bkt", Type: "obs", Region: "cn-south-1", ProviderRef: "backup-bkt",
				Labels: map[string]string{"namespace": "SYS.OBS", "dim_name": "bucket_name"}},
		},
		Summary: CESResourceDiscoverySummary{Region: "cn-south-1", CESTotal: 1, Discovered: 1, ResourceGroupName: "全部资源"},
	}}
	resMock := &mockResourceDiscoveryByType{
		byType: map[string][]domain.CloudResource{
			"obs": {{ResourceID: "obs-backup-bkt", Type: "obs", ProviderRef: "backup-bkt",
				Labels: map[string]string{"bucket_type": "OBJECT", "created_at": "2026-01-02T03:04:05Z"}}},
		},
	}
	adapter := NewAdapter(provider, nil, resMock).WithCESResourceDiscovery(cesMock)
	pctx := domain.ProviderContext{
		Account: domain.AccountSnapshot{
			AccountID: accountID, AuthType: "ak_sk", ProjectID: "p1", Regions: []string{"cn-south-1"},
			CredentialRefID: "ref-obs",
			ExtraConfig:     []byte(`{"sync_mode":"hybrid"}`),
		},
	}
	resources, _, err := adapter.ListAllResources(context.Background(), pctx,
		obsapp.AssetFullSyncQuery{AccountID: accountID, Provider: "huawei_cloud", Region: "cn-south-1", MaxResources: 100})
	if err != nil {
		t.Fatalf("ListAllResources: %v", err)
	}
	if len(resources) != 1 {
		t.Fatalf("resource count = %d, want 1", len(resources))
	}
	enrichQ := obsapp.AssetFullSyncQuery{AccountID: accountID, Provider: "huawei_cloud", Region: "cn-south-1", MaxResources: 100, Account: &pctx.Account}
	enrichResult, err := adapter.EnrichAllResources(context.Background(), obsapp.Actor{}, enrichQ, resources)
	if err != nil {
		t.Fatalf("EnrichAllResources: %v", err)
	}
	if resources[0].Labels["bucket_type"] != "OBJECT" {
		t.Fatalf("OBS should be enriched, got labels=%+v", resources[0].Labels)
	}
	if enrichResult.Summary.EnrichedCount != 1 {
		t.Fatalf("EnrichedCount = %d, want 1", enrichResult.Summary.EnrichedCount)
	}
}
