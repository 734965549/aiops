package application

import (
	"context"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	"github.com/google/uuid"
)

type captureCCEUpserter struct {
	batch []*domain.Resource
	err   error
}

func (c *captureCCEUpserter) UpsertCCEObservedWorkloads(_ context.Context, resources []*domain.Resource) (int, error) {
	if c.err != nil {
		return 0, c.err
	}
	c.batch = append(c.batch, resources...)
	return len(resources), nil
}

func TestEnsureCCEWorkloadServicesRegistersUnderCloudApplication(t *testing.T) {
	apps := &fakeAppRepo{apps: map[string]domain.Application{}}
	upserter := &captureCCEUpserter{}
	svc := NewCCEWorkloadRegistrationService(apps, upserter)
	svc.now = func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC) }
	svc.newID = func() string { return "res-" + uuid.NewString() }

	workloads := []CCEWorkloadServiceInput{
		{AccountID: "acc-1", Provider: "huawei_cloud", Region: "cn-southwest-2", ClusterResourceID: "res-cluster", CloudClusterID: "cluster-1", Namespace: "prod", WorkloadKind: "Deployment", WorkloadName: "order"},
		// 重复项应去重。
		{AccountID: "acc-1", Provider: "huawei_cloud", Region: "cn-southwest-2", ClusterResourceID: "res-cluster", CloudClusterID: "cluster-1", Namespace: "prod", WorkloadKind: "Deployment", WorkloadName: "order"},
		// 缺必填字段跳过。
		{AccountID: "acc-1", Region: "r1", Namespace: "prod", WorkloadKind: "Deployment"},
	}
	if err := svc.EnsureCCEWorkloadServices(context.Background(), workloads); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	appID := cloudApplicationID("acc-1")
	app, ok := apps.apps["huawei_cloud-cloud-acc-1"]
	if !ok || app.ID != appID || app.Origin != domain.ApplicationOriginCloudSync {
		t.Fatalf("cloud application = %+v ok=%v", app, ok)
	}
	if len(upserter.batch) != 1 {
		t.Fatalf("upsert batch = %d, want 1", len(upserter.batch))
	}
	res := upserter.batch[0]
	if res.ApplicationID != appID || res.Name != "order" || res.ResourceType != "service" || res.Namespace != "prod" {
		t.Fatalf("resource identity = %+v", res)
	}
	if res.Source != domain.ResourceSourceCCEObservation || res.CloudResourceType != "cce_workload" || res.CloudResourceID != "cluster-1/prod/Deployment/order" {
		t.Fatalf("resource source/key = %+v", res)
	}
	if !res.Verified || res.VerificationSource != domain.VerificationSourceCCEKubeAPI || res.TrustLevel != domain.TrustT3 || res.SyncStatus != domain.SyncStatusActive {
		t.Fatalf("resource verification = %+v", res)
	}
	if res.Labels["cluster_id"] != "cluster-1" || res.Labels["cluster_resource_id"] != "res-cluster" ||
		res.Labels["workload_kind"] != "Deployment" || res.Labels["workload_name"] != "order" {
		t.Fatalf("resource labels = %+v", res.Labels)
	}
}

func TestEnsureCCEWorkloadServicesReusesExistingCloudApplication(t *testing.T) {
	appID := cloudApplicationID("acc-2")
	apps := &fakeAppRepo{apps: map[string]domain.Application{
		"huawei-cloud-acc-2": {ID: appID, Name: "huawei-cloud-acc-2"},
	}}
	upserter := &captureCCEUpserter{}
	svc := NewCCEWorkloadRegistrationService(apps, upserter)
	if err := svc.EnsureCCEWorkloadServices(context.Background(), []CCEWorkloadServiceInput{{
		AccountID: "acc-2", Region: "r1", CloudClusterID: "c1", Namespace: "ns", WorkloadKind: "StatefulSet", WorkloadName: "mysql",
	}}); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if len(apps.apps) != 1 || len(upserter.batch) != 1 || upserter.batch[0].ApplicationID != appID {
		t.Fatalf("apps=%d batch=%d", len(apps.apps), len(upserter.batch))
	}
	if upserter.batch[0].CloudResourceID != "c1/ns/StatefulSet/mysql" {
		t.Fatalf("cloud_resource_id = %q", upserter.batch[0].CloudResourceID)
	}
}
