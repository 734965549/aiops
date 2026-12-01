package asset

import (
	"context"
	"testing"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	assetapp "github.com/734965549/aiops/internal/asset/application"
)

type fakeAlertAssetMatcher struct {
	in     assetapp.MatchInput
	result assetapp.MatchResult
}

func (f *fakeAlertAssetMatcher) Match(_ context.Context, in assetapp.MatchInput) (assetapp.MatchResult, error) {
	f.in = in
	return f.result, nil
}

func TestAlertAssetMatcherAdapterMapsAlertSnapshotToAssetMatchInput(t *testing.T) {
	inner := &fakeAlertAssetMatcher{result: assetapp.MatchResult{
		ApplicationID: "app-payment", ApplicationName: "payment-service",
		ResourceID: "res-rds", ResourceName: "shared-postgres",
	}}
	adapter := NewAlertAssetMatcherAdapter(inner)
	out, err := adapter.MatchAlertAsset(context.Background(), &aiapp.AlertContext{
		Source: "huawei_ces", ApplicationName: "", ResourceName: "rds-cloud-1", ResourceType: "rds", Environment: "prod",
		Labels: map[string]string{"cloud_resource_id": "rds-cloud-1", "account_id": "acc-cloud"},
	})
	if err != nil {
		t.Fatalf("match alert asset: %v", err)
	}
	if inner.in.SourceType != "huawei_ces" || inner.in.ResourceName != "rds-cloud-1" || inner.in.ResourceType != "rds" || inner.in.Environment != "prod" || inner.in.Labels["account_id"] != "acc-cloud" {
		t.Fatalf("adapter input mismatch: %+v", inner.in)
	}
	if out.ApplicationID != "app-payment" || out.ApplicationName != "payment-service" || out.ResourceID != "res-rds" || out.ResourceName != "shared-postgres" {
		t.Fatalf("adapter result mismatch: %+v", out)
	}
}
