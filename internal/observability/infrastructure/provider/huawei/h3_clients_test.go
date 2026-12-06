package huawei

import (
	"context"
	"testing"

	obsapp "github.com/734965549/aiops/internal/observability/application"
	"github.com/734965549/aiops/internal/observability/domain"
	natmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/nat/v2/model"
)

func strptr(v string) *string { return &v }

func TestMapNATGateway(t *testing.T) {
	specEnum := natmodel.GetNatGatewayResponseBodySpecEnum().E_1
	statusEnum := natmodel.GetNatGatewayResponseBodyStatusEnum().ACTIVE
	gw := natmodel.NatGatewayResponseBody{
		Id: strptr("ng-1"), Name: strptr("prod-nat"),
		Spec: &specEnum, Status: &statusEnum,
		RouterId: strptr("vpc-1"), InternalNetworkId: strptr("subnet-1"),
	}
	res := mapNATGateway("cn-south-1", gw)
	if res.ResourceID != "nat-ng-1" || res.ProviderRef != "ng-1" || res.Type != "nat" {
		t.Fatalf("unexpected mapping: %+v", res)
	}
	// ProviderRef=网关 id，与 CES nat_gateway_id 直接对齐。
	if res.Labels["router_id"] != "vpc-1" || res.Labels["internal_network_id"] != "subnet-1" {
		t.Fatalf("labels = %+v", res.Labels)
	}
	if res.Labels["spec"] == "" || res.Labels["status"] == "" {
		t.Fatalf("enum labels must be emitted via Value(): %+v", res.Labels)
	}
}

func TestMapNATGatewaySparseFields(t *testing.T) {
	res := mapNATGateway("cn-south-1", natmodel.NatGatewayResponseBody{Id: strptr("ng-2")})
	if res.Name != "ng-2" {
		t.Fatalf("name must fall back to id: %+v", res)
	}
	if len(res.Labels) != 0 {
		t.Fatalf("sparse fields must not emit empty labels: %+v", res.Labels)
	}
}

// TestAdapterHybridEnrichmentH3Match 验证 H3 三类型 hybrid 增强命中：
// CES dim 值（nat_gateway_id/vpcep_id/instance_id）与原生 id 直接对齐。
func TestAdapterHybridEnrichmentH3Match(t *testing.T) {
	provider, repo, vault := newTestCredentialProvider(t)
	const accountID = "acc-hybrid-h3"
	seedAKSKCredential(t, provider, repo, vault, accountID)
	cesMock := &mockCESDiscovery{result: &CESResourceDiscoveryResult{
		Resources: []domain.CloudResource{
			{ResourceID: "ces:r:SYS.NAT:n1", Name: "nat-x", Type: "nat", Region: "cn-south-1", ProviderRef: "ng-1",
				Labels: map[string]string{"namespace": "SYS.NAT", "dim_name": "nat_gateway_id"}},
			{ResourceID: "ces:r:SYS.VPCEP:v1", Name: "ep-x", Type: "vpcep", Region: "cn-south-1", ProviderRef: "ep-1",
				Labels: map[string]string{"namespace": "SYS.VPCEP", "dim_name": "vpcep_id"}},
			{ResourceID: "ces:r:SYS.CBR:c1", Name: "vault-x", Type: "cbr", Region: "cn-south-1", ProviderRef: "vault-1",
				Labels: map[string]string{"namespace": "SYS.CBR", "dim_name": "instance_id"}},
		},
		Summary: CESResourceDiscoverySummary{Region: "cn-south-1", CESTotal: 3, Discovered: 3, ResourceGroupName: "全部资源"},
	}}
	resMock := &mockResourceDiscoveryByType{
		byType: map[string][]domain.CloudResource{
			"nat":   {{ResourceID: "nat-ng-1", Type: "nat", ProviderRef: "ng-1", Labels: map[string]string{"router_id": "vpc-1", "spec": "1"}}},
			"vpcep": {{ResourceID: "vpcep-ep-1", Type: "vpcep", ProviderRef: "ep-1", Labels: map[string]string{"vpc_id": "vpc-1", "service_type": "interface"}}},
			"cbr":   {{ResourceID: "cbr-vault-1", Type: "cbr", ProviderRef: "vault-1", Labels: map[string]string{"vault_name": "backup", "protected_resource_count": "3"}}},
		},
	}
	adapter := NewAdapter(provider, nil, resMock).WithCESResourceDiscovery(cesMock)
	pctx := domain.ProviderContext{
		Account: domain.AccountSnapshot{
			AccountID: accountID, AuthType: "ak_sk", ProjectID: "p1", Regions: []string{"cn-south-1"},
			CredentialRefID: "ref-h3",
			ExtraConfig:     []byte(`{"sync_mode":"hybrid"}`),
		},
	}
	resources, _, err := adapter.ListAllResources(context.Background(), pctx,
		obsapp.AssetFullSyncQuery{AccountID: accountID, Provider: "huawei_cloud", Region: "cn-south-1", MaxResources: 100})
	if err != nil {
		t.Fatalf("ListAllResources: %v", err)
	}
	if len(resources) != 3 {
		t.Fatalf("resource count = %d, want 3", len(resources))
	}
	enrichQ := obsapp.AssetFullSyncQuery{AccountID: accountID, Provider: "huawei_cloud", Region: "cn-south-1", MaxResources: 100, Account: &pctx.Account}
	enrichResult, err := adapter.EnrichAllResources(context.Background(), obsapp.Actor{}, enrichQ, resources)
	if err != nil {
		t.Fatalf("EnrichAllResources: %v", err)
	}
	if resources[0].Labels["router_id"] != "vpc-1" {
		t.Fatalf("NAT should be enriched: %+v", resources[0].Labels)
	}
	if resources[1].Labels["service_type"] != "interface" {
		t.Fatalf("VPCEP should be enriched: %+v", resources[1].Labels)
	}
	if resources[2].Labels["protected_resource_count"] != "3" {
		t.Fatalf("CBR should be enriched: %+v", resources[2].Labels)
	}
	if enrichResult.Summary.EnrichedCount != 3 {
		t.Fatalf("EnrichedCount = %d, want 3", enrichResult.Summary.EnrichedCount)
	}
}
