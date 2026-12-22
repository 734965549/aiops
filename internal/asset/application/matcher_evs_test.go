package application

import (
	"context"
	"testing"

	"github.com/734965549/aiops/internal/asset/domain"
)

func TestMatcherServiceCloudResourceEVSVolumeIDLabelFallback(t *testing.T) {
	apps, resources, relations := cloudMatcherFixture()
	resources.rows = append(resources.rows,
		domain.Resource{
			ID: "res-evs-active", ApplicationID: "cloud-account-x", Name: "pvc-volume-1",
			Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-cloud", Region: "cn-south-1",
			CloudResourceType: "evs", CloudResourceID: "pvc-volume-1", SyncStatus: domain.SyncStatusActive,
			Labels: map[string]string{"volume_id": "vol-1"},
		},
		domain.Resource{
			ID: "res-evs-stale", ApplicationID: "cloud-account-x", Name: "pvc-volume-1",
			Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-cloud", Region: "cn-south-1",
			CloudResourceType: "evs", CloudResourceID: "server-1-sdal", SyncStatus: domain.SyncStatusStale,
			Labels: map[string]string{"volume_id": "vol-1"},
		},
	)
	svc := NewMatcherService(apps, resources, nil, relations)
	out, err := svc.Match(context.Background(), MatchInput{
		SourceType:   "huawei_ces",
		ResourceType: "evs",
		Labels: map[string]string{
			"cloud_resource_id": "vol-1",
			"account_id":        "acc-cloud",
			"region":            "cn-south-1",
			"resource_type":     "evs",
		},
	})
	if err != nil {
		t.Fatalf("match evs alert: %v", err)
	}
	if out.ResourceID != "res-evs-active" || out.ResourceName != "pvc-volume-1" {
		t.Fatalf("evs volume_id label fallback must resolve active asset: %+v", out)
	}
}
