package application

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/inspection/domain"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
)

// metricObservabilityPort 返回真实指标形状的 fake 观测端口，
// 供采集链路产出非空证据（驱动 AI 分析路径）。
type metricObservabilityPort struct {
	nilObservabilityPort
}

func (metricObservabilityPort) QueryMetrics(_ context.Context, _ obsapp.Actor, _ obsdomain.MetricQuery) (*obsapp.MetricQueryResult, error) {
	return &obsapp.MetricQueryResult{
		EvidenceID: "ev-cpu",
		Series: []obsdomain.MetricSeries{{
			Metric: "cpu_util",
			Points: []obsdomain.MetricPoint{{TS: 1, Value: 91.5}},
		}},
	}, nil
}

func newAITestRunService(t *testing.T, model *fakeAnalysisModel, audit *testAuditRecorder) (*RunService, *testRunRepo) {
	t.Helper()
	runRepo := &testRunRepo{}
	ruleAnalyzer := NewEvidenceAnalyzer(metricObservabilityPort{})
	analyzer := NewAIAnalyzer(ruleAnalyzer, model, true)
	svc := NewRunService(&testPolicyRepo{policy: aiRunTestPolicy()}, runRepo, &testFindingRepo{}, &testRecRepo{}, analyzer, audit, nil, nil, nil, nil, nil)
	// 批次 N7：metrics 证据需要 CMDB 维度资源，否则按诚实缺失不采集。
	svc.SetResourceCatalog(&fakeResourceCatalog{byApp: cloudResources("ecs-1")})
	return svc, runRepo
}

func aiRunTestPolicy() *domain.InspectionPolicy {
	p := enabledTestPolicy()
	p.Checks = []string{"metrics.cpu"}
	// 批次 N7：dimensions 来自 CMDB 应用关联资源，测试策略须声明应用范围。
	p.Scope.ApplicationIDs = []string{"app-1"}
	return p
}

func timelineHas(run *domain.InspectionRun, event, detailSubstr string) bool {
	for _, ev := range run.Timeline {
		if ev.Event == event && strings.Contains(ev.Detail, detailSubstr) {
			return true
		}
	}
	return false
}

func finishAuditPayload(audit *testAuditRecorder) map[string]any {
	for i := len(audit.records) - 1; i >= 0; i-- {
		if audit.records[i].Action == AuditRunFinish {
			return audit.records[i].Payload
		}
	}
	return nil
}

func TestRunAISuccessRecordsAnalysisMode(t *testing.T) {
	model := &fakeAnalysisModel{available: true, content: `{"findings":[{
		"category":"metrics.cpu","risk_level":"high",
		"summary":"CPU 峰值越限","detail":"d",
		"evidence_refs":["ev-cpu"],
		"confidence":0.8,"uncertainty":"窗口局限",
		"recommendations":[{"title":"t","reason":"r","suggested_action":"a"}]
	}]}`}
	audit := &testAuditRecorder{}
	svc, runRepo := newAITestRunService(t, model, audit)

	dto, err := svc.TriggerRun(context.Background(), Actor{UserID: "u-1"}, aiRunTestPolicy().PolicyID, domain.TriggerManual)
	if err != nil {
		t.Fatalf("trigger: %v", err)
	}
	if dto.Status != string(domain.RunStatusSuccess) {
		t.Fatalf("expected success, got %s", dto.Status)
	}
	run := runRepo.items[dto.RunID]
	if !timelineHas(run, "analysis_completed", "mode=ai") {
		t.Fatalf("timeline must record analysis mode ai: %+v", run.Timeline)
	}
	payload := finishAuditPayload(audit)
	if payload == nil || payload["analysis_mode"] != "ai" {
		t.Fatalf("finish audit must carry analysis_mode=ai: %+v", payload)
	}
	if _, ok := payload["ai_fallback_reason"]; ok {
		t.Fatalf("ai success must not carry fallback reason: %+v", payload)
	}
}

func TestRunAIFallbackRecordsReasonAndRuleFindings(t *testing.T) {
	model := &fakeAnalysisModel{available: true, err: errors.New("boom")}
	audit := &testAuditRecorder{}
	svc, runRepo := newAITestRunService(t, model, audit)

	dto, err := svc.TriggerRun(context.Background(), Actor{UserID: "u-1"}, aiRunTestPolicy().PolicyID, domain.TriggerManual)
	if err != nil {
		t.Fatalf("trigger: %v", err)
	}
	run := runRepo.items[dto.RunID]
	if !timelineHas(run, "analysis_completed", "mode=rule_fallback") {
		t.Fatalf("timeline must record fallback mode: %+v", run.Timeline)
	}
	if !timelineHas(run, "analysis_completed", "reason=model_invoke_failed") {
		t.Fatalf("timeline must record fallback reason: %+v", run.Timeline)
	}
	payload := finishAuditPayload(audit)
	if payload["analysis_mode"] != "rule_fallback" || payload["ai_fallback_reason"] != "model_invoke_failed" {
		t.Fatalf("finish audit must carry fallback metadata: %+v", payload)
	}
	// 规则兜底仍产出 cpu high finding（峰值 91.5 ≥ 80）。
	if dto.Status != string(domain.RunStatusSuccess) {
		t.Fatalf("fallback run must still succeed, got %s", dto.Status)
	}
}

func TestRunRuleModeWhenNoModel(t *testing.T) {
	model := &fakeAnalysisModel{available: false}
	audit := &testAuditRecorder{}
	svc, runRepo := newAITestRunService(t, model, audit)

	dto, err := svc.TriggerRun(context.Background(), Actor{UserID: "u-1"}, aiRunTestPolicy().PolicyID, domain.TriggerManual)
	if err != nil {
		t.Fatalf("trigger: %v", err)
	}
	run := runRepo.items[dto.RunID]
	if !timelineHas(run, "analysis_completed", "mode=rule") {
		t.Fatalf("timeline must record rule mode: %+v", run.Timeline)
	}
	payload := finishAuditPayload(audit)
	if payload["analysis_mode"] != "rule" {
		t.Fatalf("finish audit must carry rule mode: %+v", payload)
	}
	if _, ok := payload["ai_fallback_reason"]; ok {
		t.Fatalf("plain rule mode must not carry fallback reason: %+v", payload)
	}
	if model.calls != 0 {
		t.Fatalf("unavailable model must not be called")
	}
}
