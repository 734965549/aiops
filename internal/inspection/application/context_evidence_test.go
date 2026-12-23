package application

import (
	"context"
	"strings"
	"testing"

	"github.com/734965549/aiops/pkg/metricstats"
)

type fakeServiceResolver struct {
	candidates []ServiceCandidate
	called     bool
}

func (f *fakeServiceResolver) ResolveServiceCandidates(_ context.Context, _ ServiceResolutionQuery) ([]ServiceCandidate, error) {
	f.called = true
	return f.candidates, nil
}

func TestResolveServiceTargetsFallsBackToServiceCandidates(t *testing.T) {
	resolver := &fakeServiceResolver{candidates: []ServiceCandidate{
		{Name: "order-svc", Source: "cmdb_application", TrustLevel: "T2", ApplicationID: "app-1"},
	}}
	svc := &RunService{
		catalog: &fakeCatalog{apps: map[string]*ApplicationInfo{
			"app-1": {ApplicationID: "app-1", Name: "订单", ObservabilityServiceNames: nil},
		}},
		serviceResolver: resolver,
	}
	services, owner, fallback := svc.resolveServiceTargetsWithOwnerMeta(context.Background(), []string{"app-1"})
	if !resolver.called || !fallback {
		t.Fatalf("fallback resolver not used: called=%v fallback=%v", resolver.called, fallback)
	}
	if len(services) != 1 || services[0] != "order-svc" || owner["order-svc"] != "app-1" {
		t.Fatalf("unexpected services/owner: %v %v", services, owner)
	}
}

func TestCollectCMDBTopologyEvidenceFormat(t *testing.T) {
	svc := &RunService{topology: &fakeTopology{edges: map[string][]TopologyEdgeView{
		"app-1": {
			{SourceType: "elb", SourceName: "lb-1", RelationType: "routes_to", TargetType: "ecs", TargetName: "vm-1", Origin: "cloud_sync", TrustLevel: "T3"},
			{SourceType: "ecs", SourceName: "vm-1", RelationType: "depends_on", TargetType: "rds", TargetName: "db-1", Origin: "ai_weave", TrustLevel: "T1"},
		},
	}}}
	evs := svc.collectCMDBTopologyEvidence(context.Background(), []string{"app-1"})
	if len(evs) != 1 {
		t.Fatalf("expected 1 cmdb topology evidence, got %d", len(evs))
	}
	if evs[0].Type != "cmdb_topology" || evs[0].EvidenceID != "" {
		t.Fatalf("unexpected evidence header: %+v", evs[0])
	}
	if !strings.Contains(evs[0].Context, "elb/lb-1 routes_to ecs/vm-1[cloud_sync/T3]") {
		t.Fatalf("context missing edge detail: %s", evs[0].Context)
	}
	if !strings.Contains(evs[0].Context, "ecs/vm-1 depends_on rds/db-1[ai_weave/T1]") {
		t.Fatalf("context missing weave edge: %s", evs[0].Context)
	}
}

func TestBuildEvidenceDetailsPreservesCurveAndStats(t *testing.T) {
	ev := EvidenceSummary{
		Check: "metrics.cpu_trend", Type: "metrics", EvidenceID: "ev-1",
		Metric: "cpu_util", Unit: "%", DimensionTarget: "ecs-1",
		Threshold: 70, Operator: ">",
		Stats:  &metricstats.Stats{PointCount: 3, Peak: 80, Trend: "rising"},
		Series: []metricstats.Point{{TS: 1, Value: 40}, {TS: 2, Value: 60}, {TS: 3, Value: 80}},
	}
	details := buildEvidenceDetails([]EvidenceSummary{ev}, []string{"ev-1", "ev-missing"})
	if len(details) != 1 {
		t.Fatalf("expected 1 detail, got %d", len(details))
	}
	d := details[0]
	if d.EvidenceID != "ev-1" || d.Metric != "cpu_util" || len(d.Series) != 3 || d.Stats == nil || d.Threshold != 70 {
		t.Fatalf("detail snapshot wrong: %+v", d)
	}
}
