package main

import (
	"context"
	"testing"

	assetdomain "github.com/734965549/aiops/internal/asset/domain"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
)

type fakeGapProbeAccountLister struct {
	accounts []obsdomain.AccountSnapshot
	err      error
}

func (f *fakeGapProbeAccountLister) ListAssetAccounts(ctx context.Context) ([]obsdomain.AccountSnapshot, error) {
	return f.accounts, f.err
}

type fakeGapProbeResourceLister struct {
	rowsByAccount map[string][]assetdomain.Resource
	filters       []assetdomain.CloudResourceFilter
}

func (f *fakeGapProbeResourceLister) ListCloudResourcesPaged(ctx context.Context, filter assetdomain.CloudResourceFilter) ([]assetdomain.Resource, error) {
	f.filters = append(f.filters, filter)
	return f.rowsByAccount[filter.IntegrationAccountID+"\x00"+filter.Region], nil
}

func TestGapProbeRDSInstanceAdapterScopesResourceQueriesByAccount(t *testing.T) {
	resources := &fakeGapProbeResourceLister{rowsByAccount: map[string][]assetdomain.Resource{
		"acc-1\x00cn-test-a": {
			{IntegrationAccountID: "acc-1", CloudResourceType: "rds", CloudResourceID: "rds-active", Region: "cn-test-a", SyncStatus: assetdomain.SyncStatusActive},
			{IntegrationAccountID: "acc-1", CloudResourceType: "rds", CloudResourceID: "rds-stale", Region: "cn-test-a", SyncStatus: assetdomain.SyncStatusStale},
			{IntegrationAccountID: "acc-1", CloudResourceType: "rds", CloudResourceID: "", Region: "cn-test-a", SyncStatus: assetdomain.SyncStatusActive},
		},
		"acc-2\x00": {
			{IntegrationAccountID: "acc-2", CloudResourceType: "rds", CloudResourceID: "rds-no-region-config", Region: "cn-test-b", SyncStatus: assetdomain.SyncStatusActive},
		},
	}}
	adapter := &gapProbeRDSInstanceAdapter{
		accounts: &fakeGapProbeAccountLister{accounts: []obsdomain.AccountSnapshot{
			{AccountID: "acc-1", Provider: "huawei_cloud", AuthType: "ak_sk", Regions: []string{"cn-test-a"}},
			{AccountID: "acc-2", Provider: "huawei_cloud", AuthType: "ak_sk"},
			{AccountID: "acc-3", Provider: "huawei_cloud", AuthType: "agency"},
			{AccountID: "acc-4", Provider: "signoz", AuthType: "ak_sk"},
		}},
		resources: resources,
	}
	got, err := adapter.ListRDSInstances(context.Background())
	if err != nil {
		t.Fatalf("list rds instances: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected active instances only, got %+v", got)
	}
	if got[0].AccountID != "acc-1" || got[0].InstanceID != "rds-active" || got[0].Region != "cn-test-a" {
		t.Fatalf("first instance wrong: %+v", got[0])
	}
	if got[1].AccountID != "acc-2" || got[1].InstanceID != "rds-no-region-config" || got[1].Region != "cn-test-b" {
		t.Fatalf("second instance wrong: %+v", got[1])
	}
	if len(resources.filters) != 2 {
		t.Fatalf("only huawei ak_sk accounts may be queried: %+v", resources.filters)
	}
	for i, filter := range resources.filters {
		if filter.IntegrationAccountID == "" {
			t.Fatalf("filter %d must carry IntegrationAccountID: %+v", i, filter)
		}
		if filter.CloudResourceType != "rds" || filter.Limit != gapProbeRDSInstanceLimit {
			t.Fatalf("filter %d wrong: %+v", i, filter)
		}
	}
	if resources.filters[0].IntegrationAccountID != "acc-1" || resources.filters[0].Region != "cn-test-a" {
		t.Fatalf("first account filter wrong: %+v", resources.filters[0])
	}
	if resources.filters[1].IntegrationAccountID != "acc-2" || resources.filters[1].Region != "" {
		t.Fatalf("second account filter wrong: %+v", resources.filters[1])
	}
}
