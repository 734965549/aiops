package application

import (
	"context"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/inspection/domain"
)

// 3.7d 范围真实化行为 oracle：region/服务目标只来自真实登记，服务依赖型
// 检查按服务逐份采集，无已验证服务显式失败而非伪造占位证据。

type spyAnalyzer struct {
	inputs []CheckEvidenceInput
}

func (s *spyAnalyzer) CollectEvidence(_ context.Context, _ Actor, input CheckEvidenceInput) (*EvidenceSummary, error) {
	s.inputs = append(s.inputs, input)
	return &EvidenceSummary{Check: input.Check, Type: "metrics", EvidenceID: "ev-x", Service: input.Service, MaxValue: 10}, nil
}
func (s *spyAnalyzer) Analyze(context.Context, []string, []EvidenceSummary) (*AnalysisOutcome, error) {
	return &AnalysisOutcome{Mode: AnalysisModeRule}, nil
}

type fakeCatalog struct {
	apps map[string]*ApplicationInfo
}

func (f *fakeCatalog) ExistsByID(_ context.Context, id string) (bool, error) {
	_, ok := f.apps[id]
	return ok, nil
}
func (f *fakeCatalog) GetByID(_ context.Context, id string) (*ApplicationInfo, error) {
	return f.apps[id], nil
}

// fakeResourceCatalog 批次 N7 维度目标测试替身。
type fakeResourceCatalog struct {
	byApp map[string][]ApplicationResourceView
}

func (f *fakeResourceCatalog) ListResources(_ context.Context, applicationID string) ([]ApplicationResourceView, error) {
	return f.byApp[applicationID], nil
}

func cloudResources(ids ...string) map[string][]ApplicationResourceView {
	out := make([]ApplicationResourceView, 0, len(ids))
	for _, id := range ids {
		out = append(out, ApplicationResourceView{ResourceID: "res-" + id, CloudResourceID: id, ResourceType: "host"})
	}
	return map[string][]ApplicationResourceView{"app-1": out}
}

type fakeAccountScope struct{ region string }

func (f fakeAccountScope) DefaultRegion(context.Context, string) (string, error) {
	return f.region, nil
}

func scopeTestPolicy(checks ...string) *domain.InspectionPolicy {
	return &domain.InspectionPolicy{
		PolicyID: "pol-1", Name: "policy", Enabled: true,
		Scope:  domain.PolicyScope{AccountID: "acc-1", Provider: "fake", ApplicationIDs: []string{"app-1"}},
		Checks: checks,
	}
}

func TestRunService_ResolvesRegionFromAccount(t *testing.T) {
	analyzer := &spyAnalyzer{}
	svc := NewRunService(&testPolicyRepo{policy: scopeTestPolicy("metrics.cpu")}, &testRunRepo{},
		&testFindingRepo{}, &testRecRepo{}, analyzer, nil, nil, nil,
		&fakeCatalog{}, fakeAccountScope{region: "cn-south-1"}, nil)
	svc.SetResourceCatalog(&fakeResourceCatalog{byApp: cloudResources("ecs-1")})
	if _, err := svc.TriggerRun(context.Background(), Actor{UserID: "u"}, "pol-1", domain.TriggerManual); err != nil {
		t.Fatal(err)
	}
	if len(analyzer.inputs) != 1 || analyzer.inputs[0].Region != "cn-south-1" {
		t.Fatalf("region must resolve from account, got %+v", analyzer.inputs)
	}
	// 批次 N7：维度与 namespace 真实化——ECS 资源产出 instance_id 维度。
	if analyzer.inputs[0].Dimensions["instance_id"] != "ecs-1" || analyzer.inputs[0].Namespace != "SYS.ECS" {
		t.Fatalf("dimension/namespace mismatch: %+v", analyzer.inputs[0])
	}
	if analyzer.inputs[0].DimensionTarget != "ecs-1" {
		t.Fatalf("dimension target attribution missing: %+v", analyzer.inputs[0])
	}
}

func TestRunService_MultiServiceEvidenceIteration(t *testing.T) {
	analyzer := &spyAnalyzer{}
	catalog := &fakeCatalog{apps: map[string]*ApplicationInfo{
		"app-1": {ApplicationID: "app-1", Name: "订单", ObservabilityServiceNames: []string{"order-svc", "order-worker"}},
	}}
	svc := NewRunService(&testPolicyRepo{policy: scopeTestPolicy("traces.error_rate", "metrics.cpu")}, &testRunRepo{},
		&testFindingRepo{}, &testRecRepo{}, analyzer, nil, nil, nil,
		catalog, fakeAccountScope{region: "r"}, nil)
	svc.SetResourceCatalog(&fakeResourceCatalog{byApp: cloudResources("ecs-1", "ecs-2")})
	if _, err := svc.TriggerRun(context.Background(), Actor{UserID: "u"}, "pol-1", domain.TriggerManual); err != nil {
		t.Fatal(err)
	}
	// traces 按两个服务各采一份；metrics 按维度目标逐份采集（批次 N7），
	// service 维度不参与 metrics 输入。
	var traceTargets, metricTargets []string
	for _, in := range analyzer.inputs {
		if in.Check == "traces.error_rate" {
			traceTargets = append(traceTargets, in.Service)
		}
		if in.Check == "metrics.cpu" {
			if in.Service != "" {
				t.Fatalf("metrics must stay service-less, got %q", in.Service)
			}
			metricTargets = append(metricTargets, in.DimensionTarget)
		}
	}
	if len(traceTargets) != 2 || traceTargets[0] != "order-svc" || traceTargets[1] != "order-worker" {
		t.Fatalf("traces must iterate verified services, got %v", traceTargets)
	}
	if len(metricTargets) != 2 || metricTargets[0] != "ecs-1" || metricTargets[1] != "ecs-2" {
		t.Fatalf("metrics must iterate dimension targets, got %v", metricTargets)
	}
}

// TestRunService_NoDimensionResourcesHonestGap 批次 N7 oracle：范围内无
// cloud_resource_id 资源时 metrics 检查不产生证据，timeline 打诚实缺失。
func TestRunService_NoDimensionResourcesHonestGap(t *testing.T) {
	analyzer := &spyAnalyzer{}
	runs := &testRunRepo{}
	svc := NewRunService(&testPolicyRepo{policy: scopeTestPolicy("metrics.cpu")}, runs,
		&testFindingRepo{}, &testRecRepo{}, analyzer, nil, nil, nil,
		&fakeCatalog{}, fakeAccountScope{region: "r"}, nil)
	svc.SetResourceCatalog(&fakeResourceCatalog{byApp: map[string][]ApplicationResourceView{
		"app-1": {{ResourceID: "res-1", CloudResourceID: "", ResourceType: "host"}},
	}})
	if _, err := svc.TriggerRun(context.Background(), Actor{UserID: "u"}, "pol-1", domain.TriggerManual); err != nil {
		t.Fatal(err)
	}
	for _, in := range analyzer.inputs {
		if in.Check == "metrics.cpu" {
			t.Fatalf("metrics must not be collected without dimension resources: %+v", in)
		}
	}
	found := false
	var timeline []domain.TimelineEvent
	for _, run := range runs.items {
		timeline = run.Timeline
		for _, ev := range run.Timeline {
			if strings.Contains(ev.Detail, "no_dimension_resources") {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("timeline missing no_dimension_resources gap: %+v", timeline)
	}
}

func TestRunService_NoVerifiedServicesFailsExplicitly(t *testing.T) {
	analyzer := &spyAnalyzer{}
	// 应用存在但无已验证别名——不得伪造服务目标。
	catalog := &fakeCatalog{apps: map[string]*ApplicationInfo{
		"app-1": {ApplicationID: "app-1", Name: "无别名应用"},
	}}
	runRepo := &testRunRepo{}
	svc := NewRunService(&testPolicyRepo{policy: scopeTestPolicy("logs.error_burst")}, runRepo,
		&testFindingRepo{}, &testRecRepo{}, analyzer, nil, nil, nil,
		catalog, fakeAccountScope{region: "r"}, nil)
	run, err := svc.TriggerRun(context.Background(), Actor{UserID: "u"}, "pol-1", domain.TriggerManual)
	if err != nil {
		t.Fatal(err)
	}
	// 采集以空目标触发，分析器显式失败语义进 timeline（spy 不失败，故此处
	// 验证的是空目标传入——真实分析器对空 service 返回 no_verified_service_names）。
	if len(analyzer.inputs) != 1 || analyzer.inputs[0].Service != "" {
		t.Fatalf("empty target must be passed through honestly, got %+v", analyzer.inputs)
	}
	_ = run
}

func TestRunService_ScopeGapTimelineWhenAppsLackAliases(t *testing.T) {
	runRepo := &testRunRepo{}
	catalog := &fakeCatalog{apps: map[string]*ApplicationInfo{
		"app-1": {ApplicationID: "app-1", Name: "无别名应用"},
	}}
	svc := NewRunService(&testPolicyRepo{policy: scopeTestPolicy("metrics.cpu")}, runRepo,
		&testFindingRepo{}, &testRecRepo{}, &spyAnalyzer{}, nil, nil, nil,
		catalog, fakeAccountScope{region: "r"}, nil)
	run, err := svc.TriggerRun(context.Background(), Actor{UserID: "u"}, "pol-1", domain.TriggerManual)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ev := range run.Timeline {
		if ev.Event == "evidence_scope_gap" {
			found = true
		}
	}
	if !found {
		t.Fatalf("scope gap must be recorded in timeline, got %+v", run.Timeline)
	}
}

func TestEvidenceAnalyzerRejectsEmptyServiceForServiceDependentChecks(t *testing.T) {
	analyzer := NewEvidenceAnalyzer(nilObservabilityPort{})
	for _, check := range []string{"traces.latency", "traces.error_rate", "logs.error_burst"} {
		_, err := analyzer.CollectEvidence(context.Background(), Actor{UserID: "u"}, CheckEvidenceInput{
			Check: check, AccountID: "acc-1", Provider: "fake",
		})
		if err == nil || !strings.Contains(err.Error(), "no_verified_service_names") {
			t.Fatalf("%s must fail explicitly without service, got %v", check, err)
		}
	}
	// metrics 检查无服务依赖，空 service 不得被该错误拒绝。
	_, err := analyzer.CollectEvidence(context.Background(), Actor{UserID: "u"}, CheckEvidenceInput{
		Check: "metrics.cpu", AccountID: "acc-1", Provider: "fake",
	})
	if err != nil && strings.Contains(err.Error(), "no_verified_service_names") {
		t.Fatalf("metrics check must not require service, got %v", err)
	}
}

// 3.6d 拓扑富化行为 oracle。
type fakeTopology struct {
	edges map[string][]TopologyEdgeView
}

func (f *fakeTopology) CloudTopologyEdges(_ context.Context, appID string) ([]TopologyEdgeView, error) {
	return f.edges[appID], nil
}

func TestEnrichTopologyContextAppendsDerivedEdges(t *testing.T) {
	svc := &RunService{topology: &fakeTopology{edges: map[string][]TopologyEdgeView{
		"app-1": {{SourceType: "elb", SourceName: "lb-1", RelationType: "routes_to", TargetType: "ecs", TargetName: "vm-1"}},
	}}}
	results := []AnalysisResult{{
		Category: "traces.error_rate", Detail: "窗口内检出 2 个错误 Span",
		AffectedResources: []AffectedResourceDTO{{Type: "service", ID: "order-svc", Name: "order-svc"}},
	}}
	out := svc.enrichTopologyContext(context.Background(), results, map[string]string{"order-svc": "app-1"})
	if !strings.Contains(out[0].Detail, "拓扑上下文") || !strings.Contains(out[0].Detail, "elb/lb-1 routes_to ecs/vm-1") {
		t.Fatalf("topology context missing: %s", out[0].Detail)
	}
}

func TestEnrichTopologyContextDegradesGracefully(t *testing.T) {
	svc := &RunService{topology: &fakeTopology{edges: map[string][]TopologyEdgeView{}}}
	original := []AnalysisResult{{
		Category: "metrics.cpu", Detail: "CPU 峰值 90%",
		AffectedResources: []AffectedResourceDTO{},
	}}
	out := svc.enrichTopologyContext(context.Background(), original, map[string]string{"order-svc": "app-1"})
	if out[0].Detail != "CPU 峰值 90%" {
		t.Fatalf("no-edge/metric finding must stay untouched: %s", out[0].Detail)
	}
	// 端口未装配：零 panic 零改动。
	bare := &RunService{}
	out = bare.enrichTopologyContext(context.Background(), original, map[string]string{"order-svc": "app-1"})
	if out[0].Detail != "CPU 峰值 90%" {
		t.Fatal("nil topology port must be a no-op")
	}
}
