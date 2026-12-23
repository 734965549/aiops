package main

import (
	"context"
	"testing"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	assetdomain "github.com/734965549/aiops/internal/asset/domain"
	integdomain "github.com/734965549/aiops/internal/integration/domain"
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
			{IntegrationAccountID: "acc-1", CloudResourceType: "rds", CloudResourceID: "rds-active", Region: "cn-test-a", SyncStatus: assetdomain.SyncStatusActive, Labels: map[string]string{"engine": "PostgreSQL"}},
			{IntegrationAccountID: "acc-1", CloudResourceType: "rds", CloudResourceID: "rds-stale", Region: "cn-test-a", SyncStatus: assetdomain.SyncStatusStale, Labels: map[string]string{"engine": "PostgreSQL"}},
			{IntegrationAccountID: "acc-1", CloudResourceType: "rds", CloudResourceID: "", Region: "cn-test-a", SyncStatus: assetdomain.SyncStatusActive, Labels: map[string]string{"engine": "PostgreSQL"}},
			{IntegrationAccountID: "acc-1", CloudResourceType: "rds", CloudResourceID: "rds-mysql", Region: "cn-test-a", SyncStatus: assetdomain.SyncStatusActive, Labels: map[string]string{"engine": "MySQL"}},
			{IntegrationAccountID: "acc-1", CloudResourceType: "rds", CloudResourceID: "rds-sqlserver", Region: "cn-test-a", SyncStatus: assetdomain.SyncStatusActive, Labels: map[string]string{"engine": "SQLServer"}},
			{IntegrationAccountID: "acc-1", CloudResourceType: "rds", CloudResourceID: "rds-no-engine", Region: "cn-test-a", SyncStatus: assetdomain.SyncStatusActive},
		},
		"acc-2\x00": {
			{IntegrationAccountID: "acc-2", CloudResourceType: "rds", CloudResourceID: "rds-no-region-config", Region: "cn-test-b", SyncStatus: assetdomain.SyncStatusActive, Labels: map[string]string{"Engine": "PostgreSQL"}},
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

type fakeGapProbeAccountRepo struct {
	accounts []integdomain.IntegrationAccount
	filter   integdomain.AccountFilter
}

func (f *fakeGapProbeAccountRepo) Create(ctx context.Context, account *integdomain.IntegrationAccount) error {
	return nil
}

func (f *fakeGapProbeAccountRepo) Update(ctx context.Context, account *integdomain.IntegrationAccount) error {
	return nil
}

func (f *fakeGapProbeAccountRepo) GetByID(ctx context.Context, accountID string) (*integdomain.IntegrationAccount, error) {
	for i := range f.accounts {
		if f.accounts[i].AccountID == accountID {
			return &f.accounts[i], nil
		}
	}
	return nil, nil
}

func (f *fakeGapProbeAccountRepo) List(ctx context.Context, filter integdomain.AccountFilter) ([]integdomain.IntegrationAccount, error) {
	f.filter = filter
	out := make([]integdomain.IntegrationAccount, 0, len(f.accounts))
	for _, account := range f.accounts {
		if filter.Provider != "" && string(account.Provider) != filter.Provider {
			continue
		}
		if filter.Enabled != nil && account.Enabled != *filter.Enabled {
			continue
		}
		out = append(out, account)
	}
	return out, nil
}

func (f *fakeGapProbeAccountRepo) Count(ctx context.Context, filter integdomain.AccountFilter) (int64, error) {
	return 0, nil
}

func (f *fakeGapProbeAccountRepo) SoftDelete(ctx context.Context, accountID string) error {
	return nil
}

func TestGapProbeLTSAdapterTreatsAutoDiscoveryAsConfigured(t *testing.T) {
	repo := &fakeGapProbeAccountRepo{accounts: []integdomain.IntegrationAccount{
		{AccountID: "auto-default", Provider: integdomain.ProviderHuaweiCloud, AuthType: integdomain.AuthAKSK, Enabled: true, ExtraConfig: []byte(`{}`)},
		{AccountID: "auto-enabled", Provider: integdomain.ProviderHuaweiCloud, AuthType: integdomain.AuthAKSK, Enabled: true, ExtraConfig: []byte(`{"lts_auto_discover":true}`)},
		{AccountID: "auto-disabled", Provider: integdomain.ProviderHuaweiCloud, AuthType: integdomain.AuthAKSK, Enabled: true, ExtraConfig: []byte(`{"lts_auto_discover":false}`)},
		{AccountID: "explicit", Provider: integdomain.ProviderHuaweiCloud, AuthType: integdomain.AuthAKSK, Enabled: true, ExtraConfig: []byte(`{"lts_log_group_id":"g","lts_log_stream_id":"s"}`)},
		{AccountID: "explicit-with-disable", Provider: integdomain.ProviderHuaweiCloud, AuthType: integdomain.AuthAKSK, Enabled: true, ExtraConfig: []byte(`{"lts_auto_discover":false,"lts_log_group_id":"g","lts_log_stream_id":"s"}`)},
		{AccountID: "non-aksk", Provider: integdomain.ProviderHuaweiCloud, AuthType: integdomain.AuthNone, Enabled: true, ExtraConfig: []byte(`{}`)},
	}}
	adapter := &gapProbeLTSAdapter{accounts: repo}
	got, err := adapter.ListLTSConfigStates(context.Background())
	if err != nil {
		t.Fatalf("list lts config states: %v", err)
	}
	states := map[string]bool{}
	for _, target := range got {
		states[target.AccountID] = target.Configured
	}
	if len(states) != 5 {
		t.Fatalf("non-ak_sk accounts must be skipped: %+v", got)
	}
	want := map[string]bool{
		"auto-default":          true,
		"auto-enabled":          true,
		"auto-disabled":         false,
		"explicit":              true,
		"explicit-with-disable": true,
	}
	for accountID, configured := range want {
		if gotValue, ok := states[accountID]; !ok || gotValue != configured {
			t.Fatalf("account %s configured=%v want %v (states=%+v)", accountID, gotValue, configured, states)
		}
	}
	if repo.filter.Provider != "huawei_cloud" || repo.filter.Enabled == nil || !*repo.filter.Enabled {
		t.Fatalf("lts adapter must filter enabled huawei_cloud accounts: %+v", repo.filter)
	}
}

type fakeGapProbeResourceLookup struct {
	byID    map[string]assetdomain.Resource
	byCloud map[string][]assetdomain.Resource
}

func (f *fakeGapProbeResourceLookup) GetByID(ctx context.Context, id string) (*assetdomain.Resource, error) {
	if row, ok := f.byID[id]; ok {
		return &row, nil
	}
	return nil, nil
}

func (f *fakeGapProbeResourceLookup) ListByCloudResourceID(ctx context.Context, cloudResourceID string) ([]assetdomain.Resource, error) {
	return f.byCloud[cloudResourceID], nil
}

func TestGapProbeTargetMetadataResolver(t *testing.T) {
	accounts := &fakeGapProbeAccountRepo{accounts: []integdomain.IntegrationAccount{
		{AccountID: "acc1", Name: "华为ces只读", Provider: integdomain.ProviderHuaweiCloud, Enabled: true},
		{AccountID: "acc-sg", Name: "signoz-prod", Provider: integdomain.ProviderSigNoz, Enabled: true},
	}}
	resources := &fakeGapProbeResourceLookup{
		byID: map[string]assetdomain.Resource{
			"cr-1": {ID: "cr-1", Name: "gz-dev-standard", CloudResourceID: "cloud-cce-1", CloudResourceType: "cce", Region: "cn-south-1", IntegrationAccountID: "acc1"},
		},
		byCloud: map[string][]assetdomain.Resource{
			"inst-1": {{Name: "bi_prd_pg_0001", CloudResourceID: "inst-1", CloudResourceType: "rds", Region: "cn-south-1", IntegrationAccountID: "acc1"}},
		},
	}
	resolver := &gapProbeTargetMetadataResolver{accounts: accounts, resources: resources}
	got := resolver.ResolveProbeTargets(context.Background(), []aiapp.EvidenceGapProbeTarget{
		{TargetKey: "rds:acc1/inst-1"},
		{TargetKey: "cce:acc1/cr-1"},
		{TargetKey: "lts:acc1"},
		{TargetKey: "signoz:default"},
	})
	if meta := got["rds:acc1/inst-1"]; meta.DisplayName != "bi_prd_pg_0001" || meta.AccountName != "华为ces只读" || meta.Region != "cn-south-1" || meta.ResourceID != "inst-1" {
		t.Fatalf("rds metadata wrong: %+v", meta)
	}
	if meta := got["cce:acc1/cr-1"]; meta.DisplayName != "gz-dev-standard" || meta.ResourceID != "cloud-cce-1" || meta.AccountName != "华为ces只读" {
		t.Fatalf("cce metadata wrong: %+v", meta)
	}
	if meta := got["lts:acc1"]; meta.DisplayName != "华为ces只读" || meta.ResourceID != "acc1" {
		t.Fatalf("lts metadata wrong: %+v", meta)
	}
	if meta := got["signoz:default"]; meta.DisplayName != "SigNoz 遥测数据源" || meta.AccountName != "signoz-prod" {
		t.Fatalf("signoz metadata wrong: %+v", meta)
	}
}
