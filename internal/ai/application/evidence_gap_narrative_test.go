package application

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/ai/evidence"
)

// 批次 G5：缺口整改 AI 叙述增强（证据完备性 P2-1 增强）。
// 钉值：降级语义五类与 ai-focus 对齐；反臆造——引用闭集外缺口码的条目必须被丢弃；
// 窗口内无缺口时跳过模型调用返回非降级空叙述。

type fakeNarrativeModel struct {
	available    bool
	output       string
	err          error
	calls        int
	gotSystem    string
	gotUser      string
}

func (f *fakeNarrativeModel) Available() bool { return f.available }

func (f *fakeNarrativeModel) CompleteAnalysis(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	f.calls++
	f.gotSystem = systemPrompt
	f.gotUser = userPrompt
	return f.output, f.err
}

func narrativeTestSummary(t *testing.T) *EvidenceGapService {
	t.Helper()
	now := time.Now()
	scanner := &fakeCoverageScanner{rows: []AnalysisOutputCoverageRow{
		{OutputID: "o1", AlertID: "a1", RunType: "analyze_alert", CreatedAt: now.Add(-time.Hour), Coverage: coverageJSON(t, []map[string]string{
			gapItem("application_log", "missing", evidence.GapLTSNotConfigured),
		})},
		{OutputID: "o2", AlertID: "a2", RunType: "analyze_alert", CreatedAt: now.Add(-2*time.Hour), Coverage: coverageJSON(t, []map[string]string{
			gapItem("application_log", "missing", evidence.GapLTSNotConfigured),
			gapItem("workload_resolution", "missing", evidence.GapCCERBACDenied),
		})},
	}}
	return NewEvidenceGapService(scanner, nil, nil)
}

func TestEvidenceGapNarrativeHappyPath(t *testing.T) {
	model := &fakeNarrativeModel{available: true, output: `{"overview":"窗口内日志类缺口占主导","items":[
		{"gap_code":"lts_not_configured","priority":"high","narrative":"LTS 未配置导致 2 条告警缺应用日志","fact_basis":"alert_count=2, occurrence_count=2"},
		{"gap_code":"cce_rbac_denied","priority":"medium","narrative":"CCE RBAC 拒绝影响 1 条告警","fact_basis":"alert_count=1"}
	]}`}
	svc := NewEvidenceGapNarrativeService(narrativeTestSummary(t), model)
	out, err := svc.Generate(context.Background(), 168)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if out.Degraded {
		t.Fatalf("expected non-degraded, got reason=%s", out.Reason)
	}
	if len(out.Items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(out.Items))
	}
	if out.Items[0].GapCode != evidence.GapLTSNotConfigured {
		t.Fatalf("unexpected first gap code: %s", out.Items[0].GapCode)
	}
	if out.Overview == "" {
		t.Fatal("expected overview text")
	}
	if out.WindowHours != 168 {
		t.Fatalf("window hours not propagated: %d", out.WindowHours)
	}
	if model.calls != 1 {
		t.Fatalf("expected exactly one model call, got %d", model.calls)
	}
	// 输入必须只含聚合事实：user prompt 含缺口码与整改映射，且不含告警 ID 等明细。
	if !strings.Contains(model.gotUser, evidence.GapLTSNotConfigured) || !strings.Contains(model.gotUser, "remediation") {
		t.Fatal("user prompt should carry aggregated facts and remediation mapping")
	}
	if strings.Contains(model.gotUser, "a1") || strings.Contains(model.gotUser, `"output_id"`) {
		t.Fatal("user prompt must not contain raw alert/output identifiers")
	}
}

func TestEvidenceGapNarrativeDropsHallucinatedGapCodes(t *testing.T) {
	model := &fakeNarrativeModel{available: true, output: `{"overview":"o","items":[
		{"gap_code":"lts_not_configured","priority":"high","narrative":"valid","fact_basis":"f"},
		{"gap_code":"invented_gap_code","priority":"high","narrative":"hallucinated","fact_basis":"f"}
	]}`}
	svc := NewEvidenceGapNarrativeService(narrativeTestSummary(t), model)
	out, err := svc.Generate(context.Background(), 168)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if out.Degraded {
		t.Fatalf("partial valid output should not degrade, got %s", out.Reason)
	}
	if len(out.Items) != 1 || out.Items[0].GapCode != evidence.GapLTSNotConfigured {
		t.Fatalf("hallucinated item must be dropped: %+v", out.Items)
	}
}

func TestEvidenceGapNarrativeAllHallucinatedDegrades(t *testing.T) {
	model := &fakeNarrativeModel{available: true, output: `{"overview":"o","items":[
		{"gap_code":"invented_gap","priority":"high","narrative":"x","fact_basis":"y"}
	]}`}
	svc := NewEvidenceGapNarrativeService(narrativeTestSummary(t), model)
	out, err := svc.Generate(context.Background(), 168)
	if err != nil {
		t.Fatalf("endpoint must not fail: %v", err)
	}
	if !out.Degraded || out.Reason != "output_parse_failed" {
		t.Fatalf("fully hallucinated output must degrade as output_parse_failed, got %+v", out)
	}
	if len(out.Items) != 0 {
		t.Fatal("degraded output carries no items")
	}
}

func TestEvidenceGapNarrativeDegradationMatrix(t *testing.T) {
	cases := []struct {
		name    string
		model   *fakeNarrativeModel
		summary *EvidenceGapService
		reason  string
	}{
		{name: "no model", model: &fakeNarrativeModel{available: false}, summary: narrativeTestSummary(t), reason: "no_enabled_chat_model"},
		{name: "model call failure", model: &fakeNarrativeModel{available: true, err: errors.New("boom")}, summary: narrativeTestSummary(t), reason: "model_call_failed"},
		{name: "unparseable output", model: &fakeNarrativeModel{available: true, output: "not json at all"}, summary: narrativeTestSummary(t), reason: "output_parse_failed"},
		{name: "nil summary source", model: &fakeNarrativeModel{available: true, output: "{}"}, summary: nil, reason: "service_disabled"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := NewEvidenceGapNarrativeService(tc.summary, tc.model)
			out, err := svc.Generate(context.Background(), 168)
			if err != nil {
				t.Fatalf("endpoint must not fail: %v", err)
			}
			if !out.Degraded || out.Reason != tc.reason {
				t.Fatalf("expected degraded reason %s, got %+v", tc.reason, out)
			}
		})
	}
}

func TestEvidenceGapNarrativeSkipsModelWhenNoGaps(t *testing.T) {
	scanner := &fakeCoverageScanner{rows: nil}
	summarySvc := NewEvidenceGapService(scanner, nil, nil)
	model := &fakeNarrativeModel{available: true, output: `{"overview":"x","items":[]}`}
	svc := NewEvidenceGapNarrativeService(summarySvc, model)
	out, err := svc.Generate(context.Background(), 168)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if out.Degraded {
		t.Fatalf("empty window is a valid fact state, not degradation: %s", out.Reason)
	}
	if len(out.Items) != 0 {
		t.Fatal("no gaps means no items")
	}
	if model.calls != 0 {
		t.Fatalf("model must not be called for empty facts, got %d calls", model.calls)
	}
}

func TestEvidenceGapNarrativeCapsItemsAtFive(t *testing.T) {
	var sb strings.Builder
	sb.WriteString(`{"overview":"o","items":[`)
	for i := 0; i < 8; i++ {
		if i > 0 {
			sb.WriteString(",")
		}
		sb.WriteString(`{"gap_code":"lts_not_configured","priority":"low","narrative":"n","fact_basis":"f"}`)
	}
	sb.WriteString(`]}`)
	model := &fakeNarrativeModel{available: true, output: sb.String()}
	svc := NewEvidenceGapNarrativeService(narrativeTestSummary(t), model)
	out, err := svc.Generate(context.Background(), 168)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if len(out.Items) != 5 {
		t.Fatalf("items must cap at 5, got %d", len(out.Items))
	}
}
