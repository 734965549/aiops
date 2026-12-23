package application

import (
	"context"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/evidence"
)

type fakeELBBackendHealthPort struct {
	result *evidence.ELBBackendHealthResult
	query  ELBBackendHealthQuery
}

func (f *fakeELBBackendHealthPort) Collect(_ context.Context, _ string, q ELBBackendHealthQuery) (*evidence.ELBBackendHealthResult, error) {
	f.query = q
	return f.result, nil
}

type fakeELBBackendHealthStore struct {
	saved *evidence.ELBBackendHealthResult
}

func (f *fakeELBBackendHealthStore) SaveELBBackendHealth(_ context.Context, _ ELBBackendHealthQuery, result *evidence.ELBBackendHealthResult) error {
	f.saved = result
	return nil
}

func elbBackendHealthAlert() *AlertContext {
	return &AlertContext{
		ID: "alert-elb", ResourceID: "res-elb", ResourceName: "elb-ops01", ResourceType: "elb",
		Labels: map[string]string{
			"ces_namespace": "SYS.ELB", "metric_name": "m9_abnormal_servers",
			"cloud_resource_id": "lb-1", "account_id": "acc-1", "region": "cn-south-1",
			"project_id": "proj-1", "lbaas_pool_id": "pool-1",
		},
	}
}

func TestCollectScenarioELBBackendHealthEvidence(t *testing.T) {
	port := &fakeELBBackendHealthPort{result: &evidence.ELBBackendHealthResult{
		Status: EvidenceStatusOK, PoolID: "pool-1", PoolName: "k8s_solarai-test_prd-review-platform-17787-3000_TCP-3000",
		ListenerName: "k8s_TCP_3000", ListenerPort: 3000, HealthyCount: 0, UnhealthyCount: 1,
		Backends: []evidence.ELBBackendHealthMember{{
			MemberID: "m-1", Address: "10.51.3.168", ProtocolPort: 30744,
			InstanceID: "ecs-1", ResourceName: "gf-ops-pw8eq", ResourceStatus: "active",
			OperatingStatus: "OFFLINE", ReasonCode: "CONNECT_FAILED",
		}},
	}}
	store := &fakeELBBackendHealthStore{}
	out := collectScenarioELBBackendHealthEvidence(context.Background(), "u-1", elbBackendHealthAlert(), scenarioELBBackendHealthInputs{
		Port: port, Store: store,
	})
	if out.Health == nil || out.Envelope == nil || out.Observation == nil {
		t.Fatalf("evidence assembly incomplete: %+v", out)
	}
	if out.Envelope.Type != EvidenceTypeELBBackendHealth || out.Envelope.Status != EvidenceStatusOK || out.Envelope.EvidenceID != "ev-"+out.Health.EvidenceID[3:] {
		t.Fatalf("envelope wrong: %+v", out.Envelope)
	}
	if store.saved == nil || store.saved.EvidenceID == "" {
		t.Fatalf("snapshot was not persisted: %+v", store.saved)
	}
	if port.query.PoolID != "pool-1" || port.query.CloudResourceID != "lb-1" || port.query.ProjectID != "proj-1" {
		t.Fatalf("query extraction wrong: %+v", port.query)
	}
	if !strings.Contains(out.Observation.Summary, "gf-ops-pw8eq") || !strings.Contains(out.Observation.Summary, "CONNECT_FAILED") {
		t.Fatalf("observation summary must name unhealthy resource: %s", out.Observation.Summary)
	}
}
