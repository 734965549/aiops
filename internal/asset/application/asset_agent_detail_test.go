package application

import (
	"context"
	"testing"

	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// 批次 J5a：GetAssetDetailsForAgent 用例测试（ops/ai-contract.md §10.12.1）。

func seedAssetDetailFixture() (*fakeAppRepo, *fakeResRepo) {
	apps := &fakeAppRepo{apps: map[string]domain.Application{}}
	apps.apps["payment-service"] = domain.Application{
		ID: "app-pay", Name: "payment-service", Environment: "prod",
		Description: "支付核心", Origin: domain.ApplicationOriginManual,
		ObservabilityServiceNames: []string{"payment-service"},
	}
	resources := &fakeResRepo{rows: []domain.Resource{
		{
			ID: "res-pay-db", ApplicationID: "app-pay", Name: "payment-db",
			ResourceType: "database", Source: domain.ResourceSourceCloudSync,
			IntegrationAccountID: "acc-1", CloudResourceID: "rds-001",
			CloudResourceType: "rds", Region: "cn-north-4", Verified: true,
		},
		{
			ID: "res-manual-host", ApplicationID: "app-pay", Name: "payment-jumpbox",
			ResourceType: "host", Source: domain.ResourceSourceManual, Verified: true,
		},
	}}
	return apps, resources
}

func TestGetAssetDetailsByIDResource(t *testing.T) {
	apps, resources := seedAssetDetailFixture()
	svc := NewAssetService(apps, resources, nil, nil, nil, nil, nil)
	authz := &fakeResourceAuthz{allowed: true}
	svc.SetDataScope(authz, &fakeAccountScope{ownerTeam: "sre"})

	items, err := svc.GetAssetDetailsForAgent(context.Background(), "u-1", AgentAssetDetailQuery{AssetID: "res-pay-db"})
	if err != nil {
		t.Fatalf("get by id: %v", err)
	}
	if len(items) != 1 || items[0].AssetType != "resource" || items[0].AssetID != "res-pay-db" {
		t.Fatalf("items = %+v", items)
	}
	if items[0].ApplicationName != "payment-service" {
		t.Fatalf("application name not resolved: %+v", items[0])
	}
	if items[0].CloudID != "rds-001" || items[0].Region != "cn-north-4" {
		t.Fatalf("cloud linkage missing: %+v", items[0])
	}
	// 数据范围授权确实发生（账号关联资源对象级校验）。
	if authz.input.ObjectTeam != "sre" || authz.input.ObjectRegion != "cn-north-4" {
		t.Fatalf("authz input = %+v", authz.input)
	}
}

func TestGetAssetDetailsByIDApplication(t *testing.T) {
	apps, resources := seedAssetDetailFixture()
	svc := NewAssetService(apps, resources, nil, nil, nil, nil, nil)
	svc.SetDataScope(&fakeResourceAuthz{allowed: true}, &fakeAccountScope{ownerTeam: "sre"})

	items, err := svc.GetAssetDetailsForAgent(context.Background(), "u-1", AgentAssetDetailQuery{AssetID: "app-pay"})
	if err != nil {
		t.Fatalf("get app by id: %v", err)
	}
	if len(items) != 1 || items[0].AssetType != "application" {
		t.Fatalf("items = %+v", items)
	}
	if items[0].ResourceCount != 2 {
		t.Fatalf("resource count = %d, want 2", items[0].ResourceCount)
	}
	if len(items[0].ServiceNames) != 1 || items[0].ServiceNames[0] != "payment-service" {
		t.Fatalf("service names = %+v", items[0].ServiceNames)
	}
}

func TestGetAssetDetailsByIDNotFound(t *testing.T) {
	apps, resources := seedAssetDetailFixture()
	svc := NewAssetService(apps, resources, nil, nil, nil, nil, nil)
	svc.SetDataScope(&fakeResourceAuthz{allowed: true}, &fakeAccountScope{})

	items, err := svc.GetAssetDetailsForAgent(context.Background(), "u-1", AgentAssetDetailQuery{AssetID: "nonexistent"})
	if err != nil {
		t.Fatalf("not found must not error: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("expected empty, got %+v", items)
	}
}

func TestGetAssetDetailsByIDScopeDenied(t *testing.T) {
	apps, resources := seedAssetDetailFixture()
	svc := NewAssetService(apps, resources, nil, nil, nil, nil, nil)
	svc.SetDataScope(&fakeResourceAuthz{allowed: false}, &fakeAccountScope{ownerTeam: "sre"})

	_, err := svc.GetAssetDetailsForAgent(context.Background(), "u-1", AgentAssetDetailQuery{AssetID: "res-pay-db"})
	if err == nil || apperr.CodeOf(err) != apperr.CodePermissionDenied {
		t.Fatalf("scope denied must propagate PERMISSION_DENIED, got %v", err)
	}
}

func TestGetAssetDetailsKeywordMixedAndScoped(t *testing.T) {
	apps, resources := seedAssetDetailFixture()
	svc := NewAssetService(apps, resources, nil, nil, nil, nil, nil)
	// 账号关联资源范围拒绝、手工资源放行——keyword 模式剔除而非报错。
	svc.SetDataScope(&fakeResourceAuthz{allowed: false}, &fakeAccountScope{ownerTeam: "sre"})

	items, err := svc.GetAssetDetailsForAgent(context.Background(), "u-1", AgentAssetDetailQuery{Keyword: "payment", Limit: 10})
	if err != nil {
		t.Fatalf("keyword search: %v", err)
	}
	// 应用命中排前；手工资源（无账号归属）放行；云资源被剔除。
	if len(items) != 2 {
		t.Fatalf("expected 2 items (app + manual resource), got %+v", items)
	}
	if items[0].AssetType != "application" {
		t.Fatalf("application must sort first: %+v", items)
	}
	if items[1].AssetID != "res-manual-host" {
		t.Fatalf("manual resource must survive scope filtering: %+v", items)
	}
}

func TestGetAssetDetailsKeywordLimitRespected(t *testing.T) {
	apps, resources := seedAssetDetailFixture()
	svc := NewAssetService(apps, resources, nil, nil, nil, nil, nil)
	svc.SetDataScope(&fakeResourceAuthz{allowed: true}, &fakeAccountScope{ownerTeam: "sre"})

	items, err := svc.GetAssetDetailsForAgent(context.Background(), "u-1", AgentAssetDetailQuery{Keyword: "payment", Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) > 2 {
		t.Fatalf("limit not respected: %d items", len(items))
	}
}
