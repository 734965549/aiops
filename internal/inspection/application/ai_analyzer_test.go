package application

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// fakeAnalysisModel 实现 AnalysisModelPort 的测试替身。
type fakeAnalysisModel struct {
	available bool
	content   string
	err       error
	calls     int
	lastUser  string
}

func (f *fakeAnalysisModel) Available() bool { return f.available }

func (f *fakeAnalysisModel) CompleteAnalysis(_ context.Context, _, userPrompt string) (string, error) {
	f.calls++
	f.lastUser = userPrompt
	if f.err != nil {
		return "", f.err
	}
	return f.content, nil
}

func aiTestEvidence() []EvidenceSummary {
	return []EvidenceSummary{
		{Check: "metrics.cpu", Type: "metrics", EvidenceID: "ev-cpu", Metric: "cpu_util", MaxValue: 91.5},
		{Check: "traces.error_rate", Type: "traces", EvidenceID: "ev-trace", Service: "payment-svc", SpanCount: 40, ErrorSpans: 3},
	}
}

func aiTestChecks() []string {
	return []string{"metrics.cpu", "traces.error_rate"}
}

func newTestAIAnalyzer(model *fakeAnalysisModel, enabled bool) *AIAnalyzer {
	return NewAIAnalyzer(NewEvidenceAnalyzer(nilObservabilityPort{}), model, enabled)
}

const validAIOutput = `{"findings":[{
	"category":"metrics.cpu","risk_level":"high",
	"summary":"CPU 峰值 91.5% 且伴随链路错误","detail":"cpu_util 峰值越限，同时 payment-svc 检出错误 Span",
	"affected_services":["payment-svc"],"evidence_refs":["ev-cpu","ev-trace"],
	"confidence":0.82,"uncertainty":"未关联变更事件，窗口仅 1 小时",
	"recommendations":[{"title":"采集进程快照","reason":"定位热点进程","suggested_action":"创建只读诊断任务"}]
}]}`

func TestAIAnalyzerUsesModelOutputWhenValid(t *testing.T) {
	model := &fakeAnalysisModel{available: true, content: validAIOutput}
	analyzer := newTestAIAnalyzer(model, true)

	outcome, err := analyzer.Analyze(context.Background(), aiTestChecks(), aiTestEvidence())
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if outcome.Mode != AnalysisModeAI {
		t.Fatalf("expected mode ai, got %q", outcome.Mode)
	}
	if model.calls != 1 {
		t.Fatalf("expected 1 model call, got %d", model.calls)
	}
	if !strings.Contains(model.lastUser, "ev-cpu") || !strings.Contains(model.lastUser, "payment-svc") {
		t.Fatalf("user prompt must carry evidence ids and services: %s", model.lastUser)
	}
	if len(outcome.Results) != 1 {
		t.Fatalf("expected 1 finding, got %d", len(outcome.Results))
	}
	finding := outcome.Results[0]
	if finding.RiskLevel != "high" || finding.Summary == "" || finding.Confidence != 0.82 {
		t.Fatalf("unexpected finding: %+v", finding)
	}
	if len(finding.EvidenceRefs) != 2 || len(finding.AffectedResources) != 1 {
		t.Fatalf("unexpected refs/affected: %+v", finding)
	}
	if finding.AffectedResources[0].Type != "service" || finding.AffectedResources[0].ID != "payment-svc" {
		t.Fatalf("affected resource must be service type: %+v", finding.AffectedResources)
	}
	// 平台派生执行语义：metrics.cpu 可转执行，high 发现建议降级 medium。
	if len(finding.Recommendations) != 1 {
		t.Fatalf("expected 1 recommendation, got %d", len(finding.Recommendations))
	}
	rec := finding.Recommendations[0]
	if !rec.CanCreateExecution || rec.RiskLevel != "medium" {
		t.Fatalf("platform-derived rec semantics wrong: %+v", rec)
	}
}

func TestAIAnalyzerFallsBackOnInvokeError(t *testing.T) {
	model := &fakeAnalysisModel{available: true, err: errors.New("provider timeout")}
	analyzer := newTestAIAnalyzer(model, true)

	outcome, err := analyzer.Analyze(context.Background(), aiTestChecks(), aiTestEvidence())
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if outcome.Mode != AnalysisModeRuleFallback || outcome.FallbackReason != "model_invoke_failed" {
		t.Fatalf("unexpected mode: %+v", outcome)
	}
	// 规则兜底产出与纯规则路径一致：cpu 91.5 触发 high。
	if len(outcome.Results) == 0 || outcome.Results[0].Category != "metrics.cpu" {
		t.Fatalf("rule fallback results missing: %+v", outcome.Results)
	}
}

func TestAIAnalyzerFallsBackOnInvalidJSON(t *testing.T) {
	model := &fakeAnalysisModel{available: true, content: "not json at all"}
	analyzer := newTestAIAnalyzer(model, true)

	outcome, err := analyzer.Analyze(context.Background(), aiTestChecks(), aiTestEvidence())
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if outcome.Mode != AnalysisModeRuleFallback || outcome.FallbackReason != "model_output_invalid" {
		t.Fatalf("unexpected mode: %+v", outcome)
	}
}

func TestAIAnalyzerFallsBackOnHallucinatedEvidenceRef(t *testing.T) {
	output := strings.Replace(validAIOutput, "ev-cpu", "ev-invented", 1)
	model := &fakeAnalysisModel{available: true, content: output}
	analyzer := newTestAIAnalyzer(model, true)

	outcome, err := analyzer.Analyze(context.Background(), aiTestChecks(), aiTestEvidence())
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if outcome.Mode != AnalysisModeRuleFallback || outcome.FallbackReason != "model_output_invalid" {
		t.Fatalf("hallucinated evidence ref must invalidate output: %+v", outcome)
	}
}

func TestAIAnalyzerFallsBackOnHallucinatedService(t *testing.T) {
	output := strings.Replace(validAIOutput, `"affected_services":["payment-svc"]`, `"affected_services":["invented-svc"]`, 1)
	model := &fakeAnalysisModel{available: true, content: output}
	analyzer := newTestAIAnalyzer(model, true)

	outcome, err := analyzer.Analyze(context.Background(), aiTestChecks(), aiTestEvidence())
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if outcome.Mode != AnalysisModeRuleFallback {
		t.Fatalf("hallucinated service must invalidate output: %+v", outcome)
	}
}

func TestAIAnalyzerRuleModeWhenModelUnavailable(t *testing.T) {
	model := &fakeAnalysisModel{available: false, content: validAIOutput}
	analyzer := newTestAIAnalyzer(model, true)

	outcome, err := analyzer.Analyze(context.Background(), aiTestChecks(), aiTestEvidence())
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if outcome.Mode != AnalysisModeRule || outcome.FallbackReason != "" {
		t.Fatalf("expected plain rule mode, got %+v", outcome)
	}
	if model.calls != 0 {
		t.Fatalf("model must not be called when unavailable")
	}
}

func TestAIAnalyzerRuleModeWhenDisabled(t *testing.T) {
	model := &fakeAnalysisModel{available: true, content: validAIOutput}
	analyzer := newTestAIAnalyzer(model, false)

	outcome, err := analyzer.Analyze(context.Background(), aiTestChecks(), aiTestEvidence())
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if outcome.Mode != AnalysisModeRule || model.calls != 0 {
		t.Fatalf("disabled analyzer must not invoke model: mode=%s calls=%d", outcome.Mode, model.calls)
	}
}

func TestAIAnalyzerRuleModeWhenEvidenceEmpty(t *testing.T) {
	model := &fakeAnalysisModel{available: true, content: validAIOutput}
	analyzer := newTestAIAnalyzer(model, true)

	outcome, err := analyzer.Analyze(context.Background(), aiTestChecks(), nil)
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if outcome.Mode != AnalysisModeRule || model.calls != 0 {
		t.Fatalf("empty evidence must not invoke model: mode=%s calls=%d", outcome.Mode, model.calls)
	}
	if len(outcome.Results) != 0 {
		t.Fatalf("empty evidence must produce empty results")
	}
}

func TestAIAnalyzerNilModelPortUsesRules(t *testing.T) {
	analyzer := NewAIAnalyzer(NewEvidenceAnalyzer(nilObservabilityPort{}), nil, true)
	outcome, err := analyzer.Analyze(context.Background(), aiTestChecks(), aiTestEvidence())
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if outcome.Mode != AnalysisModeRule {
		t.Fatalf("nil model must use rules: %+v", outcome)
	}
}

// parse 层校验分支覆盖。
func TestParseAIAnalysisOutputValidation(t *testing.T) {
	checks := aiTestChecks()
	evidence := aiTestEvidence()
	cases := []struct {
		name    string
		mutate  func(string) string
		wantErr string
	}{
		{"bad json", func(string) string { return "{not valid json}" }, "decode"},
		{"no json object", func(string) string { return "plain text answer" }, "no json object"},
		{"missing findings", func(string) string { return `{"other":1}` }, "required"},
		{"bad risk", func(s string) string { return strings.Replace(s, `"high"`, `"severe"`, 1) }, "risk_level"},
		{"unknown category", func(s string) string { return strings.Replace(s, `"metrics.cpu"`, `"metrics.unknown"`, 1) }, "category"},
		{"empty summary", func(s string) string { return strings.Replace(s, `"summary":"CPU 峰值 91.5% 且伴随链路错误"`, `"summary":""`, 1) }, "summary"},
		{"empty uncertainty", func(s string) string { return strings.Replace(s, `"uncertainty":"未关联变更事件，窗口仅 1 小时"`, `"uncertainty":""`, 1) }, "uncertainty"},
		{"empty evidence refs", func(s string) string { return strings.Replace(s, `"evidence_refs":["ev-cpu","ev-trace"]`, `"evidence_refs":[]`, 1) }, "evidence_refs"},
		{"confidence out of range", func(s string) string { return strings.Replace(s, `"confidence":0.82`, `"confidence":1.5`, 1) }, "confidence"},
		{"empty recommendations", func(s string) string { return strings.Replace(s, `"recommendations":[{"title":"采集进程快照","reason":"定位热点进程","suggested_action":"创建只读诊断任务"}]`, `"recommendations":[]`, 1) }, "recommendations"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseAIAnalysisOutput(tc.mutate(validAIOutput), checks, evidence)
			if err == nil {
				t.Fatalf("expected error containing %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error %q must contain %q", err.Error(), tc.wantErr)
			}
		})
	}
}

func TestParseAIAnalysisOutputAcceptsEmptyFindings(t *testing.T) {
	results, err := parseAIAnalysisOutput(`{"findings":[]}`, aiTestChecks(), aiTestEvidence())
	if err != nil {
		t.Fatalf("empty findings is a legitimate analysis: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("expected 0 results")
	}
}

func TestParseAIAnalysisOutputTrimsFencesAndTruncatesLongText(t *testing.T) {
	longSummary := strings.Repeat("长", 600)
	output := "```json\n" + strings.Replace(validAIOutput, "CPU 峰值 91.5% 且伴随链路错误", longSummary, 1) + "\n```"
	results, err := parseAIAnalysisOutput(output, aiTestChecks(), aiTestEvidence())
	if err != nil {
		t.Fatalf("fenced output should parse: %v", err)
	}
	if len([]rune(results[0].Summary)) != aiFindingSummaryMaxLen {
		t.Fatalf("summary must be truncated to %d runes, got %d", aiFindingSummaryMaxLen, len([]rune(results[0].Summary)))
	}
}

// 非可执行类检查（traces.latency）即使高风险也不得派生可转执行建议。
func TestParseAIAnalysisOutputNonExecutableCheckKeepsManualRisk(t *testing.T) {
	output := `{"findings":[{
		"category":"traces.error_rate","risk_level":"critical",
		"summary":"错误率飙升","detail":"d",
		"affected_services":["payment-svc"],"evidence_refs":["ev-trace"],
		"confidence":0.9,"uncertainty":"采样窗口局限",
		"recommendations":[{"title":"t","reason":"r","suggested_action":"a"}]
	}]}`
	results, err := parseAIAnalysisOutput(output, aiTestChecks(), aiTestEvidence())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	rec := results[0].Recommendations[0]
	// traces.error_rate 在可执行表内（只读诊断），critical 降级 medium。
	if !rec.CanCreateExecution || rec.RiskLevel != "medium" {
		t.Fatalf("error_rate rec must be executable medium: %+v", rec)
	}
}

func TestParseAIAnalysisOutputLatencyCheckNotExecutable(t *testing.T) {
	checks := []string{"traces.latency"}
	evidence := []EvidenceSummary{
		{Check: "traces.latency", Type: "traces", EvidenceID: "ev-lat", Service: "payment-svc", SpanCount: 12},
	}
	output := `{"findings":[{
		"category":"traces.latency","risk_level":"medium",
		"summary":"延迟升高","detail":"d",
		"affected_services":["payment-svc"],"evidence_refs":["ev-lat"],
		"confidence":0.6,"uncertainty":"P99 基线缺失",
		"recommendations":[{"title":"t","reason":"r","suggested_action":"a"}]
	}]}`
	results, err := parseAIAnalysisOutput(output, checks, evidence)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	rec := results[0].Recommendations[0]
	if rec.CanCreateExecution {
		t.Fatalf("latency rec must not be executable: %+v", rec)
	}
	if rec.RiskLevel != "medium" {
		t.Fatalf("non-executable rec keeps finding risk: %+v", rec)
	}
}
