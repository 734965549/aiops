package asset

import (
	"context"
	"testing"

	assetdomain "github.com/734965549/aiops/internal/asset/domain"
	"github.com/734965549/aiops/internal/inspection/application"
)

type fakeApplicationRepo struct {
	assetdomain.ApplicationRepository
	apps map[string]*assetdomain.Application
}

func (f *fakeApplicationRepo) GetByID(_ context.Context, id string) (*assetdomain.Application, error) {
	return f.apps[id], nil
}

type fakeResourceRepo struct {
	assetdomain.ResourceRepository
	byApp map[string][]assetdomain.Resource
	byID  map[string]assetdomain.Resource
}

func (f *fakeResourceRepo) ListByApplicationID(_ context.Context, applicationID string) ([]assetdomain.Resource, error) {
	return f.byApp[applicationID], nil
}

func (f *fakeResourceRepo) GetByID(_ context.Context, id string) (*assetdomain.Resource, error) {
	if res, ok := f.byID[id]; ok {
		copied := res
		return &copied, nil
	}
	return nil, nil
}

type fakeRelationRepo struct {
	assetdomain.ResourceRelationRepository
	relations []assetdomain.ResourceRelation
}

func (f *fakeRelationRepo) ListByResourceIDs(_ context.Context, _ []string) ([]assetdomain.ResourceRelation, error) {
	return f.relations, nil
}

func TestResolveServiceCandidatesIncludesDependencyCandidates(t *testing.T) {
	apps := &fakeApplicationRepo{apps: map[string]*assetdomain.Application{
		"app-payment": {ID: "app-payment", Name: "payment-service", ObservabilityServiceNames: []string{"svc-payment"}},
		"app-order":   {ID: "app-order", Name: "order-service", ObservabilityServiceNames: []string{"svc-order"}},
		"cloud-acc":   {ID: "cloud-acc", Name: "acc-cloud"},
	}}
	resources := &fakeResourceRepo{
		byApp: map[string][]assetdomain.Resource{
			"app-payment": {{ID: "res-db", ApplicationID: "app-payment", Name: "payment-rds"}},
			"cloud-acc":   {{ID: "res-acc", ApplicationID: "cloud-acc", Name: "acc-vpc"}},
		},
		byID: map[string]assetdomain.Resource{
			"res-order": {ID: "res-order", ApplicationID: "app-order", Name: "order-gateway"},
			"res-cloud": {ID: "res-cloud", ApplicationID: "cloud-acc", Name: "acc-src"},
		},
	}
	relations := &fakeRelationRepo{relations: []assetdomain.ResourceRelation{
		{SourceResourceID: "res-order", TargetResourceID: "res-db", RelationType: assetdomain.RelationDependsOn, Origin: assetdomain.RelationOriginManual, TrustLevel: assetdomain.TrustT4},
		// T0 假设边不参与候选。
		{SourceResourceID: "res-cloud", TargetResourceID: "res-db", RelationType: assetdomain.RelationDependsOn, Origin: assetdomain.RelationOriginAIWeave, TrustLevel: assetdomain.TrustT0},
	}}
	adapter := NewApplicationCatalogAdapter(apps)
	adapter.SetResources(resources)
	adapter.SetRelations(relations)

	got, err := adapter.ResolveServiceCandidates(context.Background(), application.ServiceResolutionQuery{ApplicationIDs: []string{"app-payment"}})
	if err != nil {
		t.Fatalf("resolve candidates: %v", err)
	}
	want := []struct {
		name, source, trust string
	}{
		{"svc-payment", "cmdb_alias", "T3"},
		{"payment-service", "cmdb_application", "T2"},
		{"svc-order", "cmdb_alias", "T4"},
		{"order-service", "cmdb_application", "T4"},
		{"order-gateway", "cmdb_resource", "T4"},
	}
	if len(got) != len(want) {
		t.Fatalf("candidate count = %d, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		if got[i].Name != w.name || got[i].Source != w.source || got[i].TrustLevel != w.trust {
			t.Fatalf("candidate[%d] = %+v, want %+v", i, got[i], w)
		}
	}
}

func TestResolveServiceCandidatesCloudAppSelfSkippedButDependencyTraversed(t *testing.T) {
	apps := &fakeApplicationRepo{apps: map[string]*assetdomain.Application{
		"cloud-acc": {ID: "cloud-acc", Name: "acc-cloud"},
		"app-order": {ID: "app-order", Name: "order-service"},
	}}
	resources := &fakeResourceRepo{
		byApp: map[string][]assetdomain.Resource{
			"cloud-acc": {{ID: "res-acc", ApplicationID: "cloud-acc", Name: "acc-vpc"}},
		},
		byID: map[string]assetdomain.Resource{
			"res-order": {ID: "res-order", ApplicationID: "app-order", Name: "order-gateway"},
		},
	}
	relations := &fakeRelationRepo{relations: []assetdomain.ResourceRelation{
		{SourceResourceID: "res-order", TargetResourceID: "res-acc", RelationType: assetdomain.RelationDependsOn, Origin: assetdomain.RelationOriginCloudSync},
	}}
	adapter := NewApplicationCatalogAdapter(apps)
	adapter.SetResources(resources)
	adapter.SetRelations(relations)

	got, err := adapter.ResolveServiceCandidates(context.Background(), application.ServiceResolutionQuery{ApplicationIDs: []string{"cloud-acc"}})
	if err != nil {
		t.Fatalf("resolve candidates: %v", err)
	}
	if len(got) != 2 || got[0].Name != "order-service" || got[0].TrustLevel != assetdomain.TrustT3 {
		t.Fatalf("unexpected candidates: %+v", got)
	}
	for _, c := range got {
		if c.Name == "acc-cloud" {
			t.Fatalf("cloud container app must not be a service candidate: %+v", got)
		}
	}
}
