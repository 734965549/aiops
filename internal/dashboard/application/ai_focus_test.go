package application

import (
	"context"
	"errors"
	"strings"
	"testing"

	alertdomain "github.com/734965549/aiops/internal/alert/domain"
)

type fakeFocusModel struct {
	available bool
	output    string
	err       error
	calls     int
}

func (f *fakeFocusModel) Available() bool { return f.available }

func (f *fakeFocusModel) CompleteAnalysis(_ context.Context, _, _ string) (string, error) {
	f.calls++
	if f.err != nil {
		return "", f.err
	}
	return f.output, nil
}

const validFocusOutput = `{"items":[{"title":"P0 支付网关告警持续活跃","severity":"high","rationale":"P0 告警 支付网关超时 仍处活跃","suggested_action":"立即处理告警","link":"/alerts"}]}`

func focusStats() *fakeDashboardStats {
	return &fakeDashboardStats{
		alertCounts: map[string]int64{"p0": 1, "p1": 2},
		alerts:      []alertdomain.Alert{{Name: "支付网关超时"}},
		recentIncidents: []IncidentHint{
			{IncidentID: "inc-1", Title: "数据库抖动", Status: "mitigating", Severity: "p1"},
		},
		recentChanges: []ChangeHint{
			{ChangeID: "chg-1", Title: "订单服务发布", Status: "releasing", RiskLevel: "high"},
		},
	}
}

func TestAIFocusHappyPath(t *testing.T) {
	model := &fakeFocusModel{available: true, output: validFocusOutput}
	svc := NewAIFocusService(focusStats(), model)
	out, err := svc.GetFocus(context.Background(), "", DimensionFilter{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Degraded {
		t.Fatalf("must not degrade on happy path, reason=%s", out.Reason)
	}
	if len(out.Items) != 1 || out.Items[0].Severity != "high" {
		t.Fatalf("items wrong: %+v", out.Items)
	}
}

func TestAIFocusNoModelDegrades(t *testing.T) {
	svc := NewAIFocusService(focusStats(), &fakeFocusModel{available: false})
	out, _ := svc.GetFocus(context.Background(), "", DimensionFilter{})
	if !out.Degraded || out.Reason != "no_enabled_chat_model" {
		t.Fatalf("want no_enabled_chat_model degradation, got %+v", out)
	}
	if len(out.Items) != 0 {
		t.Fatalf("degraded must return empty items")
	}
}

func TestAIFocusModelErrorDegrades(t *testing.T) {
	model := &fakeFocusModel{available: true, err: errors.New("timeout")}
	svc := NewAIFocusService(focusStats(), model)
	out, _ := svc.GetFocus(context.Background(), "", DimensionFilter{})
	if !out.Degraded || out.Reason != "model_call_failed" {
		t.Fatalf("want model_call_failed, got %+v", out)
	}
}

func TestAIFocusParseFailureDegrades(t *testing.T) {
	model := &fakeFocusModel{available: true, output: "这不是 JSON"}
	svc := NewAIFocusService(focusStats(), model)
	out, _ := svc.GetFocus(context.Background(), "", DimensionFilter{})
	if !out.Degraded || out.Reason != "output_parse_failed" {
		t.Fatalf("want output_parse_failed, got %+v", out)
	}
}

func TestAIFocusCacheHit(t *testing.T) {
	model := &fakeFocusModel{available: true, output: validFocusOutput}
	svc := NewAIFocusService(focusStats(), model)
	first, _ := svc.GetFocus(context.Background(), "", DimensionFilter{})
	second, _ := svc.GetFocus(context.Background(), "", DimensionFilter{})
	if model.calls != 1 {
		t.Fatalf("cache must prevent second model call, got %d calls", model.calls)
	}
	if first.Cached {
		t.Fatalf("first call must not be cached")
	}
	if !second.Cached {
		t.Fatalf("second call must be cached")
	}
}

func TestAIFocusInputFailureDegrades(t *testing.T) {
	stats := focusStats()
	stats.alertErr = errors.New("db down")
	model := &fakeFocusModel{available: true, output: validFocusOutput}
	svc := NewAIFocusService(stats, model)
	out, _ := svc.GetFocus(context.Background(), "", DimensionFilter{})
	if !out.Degraded || out.Reason != "input_collection_failed" {
		t.Fatalf("want input_collection_failed, got %+v", out)
	}
	if model.calls != 0 {
		t.Fatalf("model must not be called when input incomplete")
	}
}

func TestParseFocusItemsNormalization(t *testing.T) {
	// 包裹多余文字的输出仍可提取 JSON；非法 severity 归一 medium；空标题丢弃；上限 3 条。
	raw := `前置说明文字 {"items":[
		{"title":"a","severity":"critical","rationale":"r","suggested_action":"s","link":"/alerts"},
		{"title":"","severity":"high"},
		{"title":"b","severity":"low","rationale":"r","suggested_action":"s","link":"/incidents"},
		{"title":"c","severity":"medium","rationale":"r","suggested_action":"s","link":"/changes"},
		{"title":"d","severity":"high","rationale":"r","suggested_action":"s","link":"/executions"}
	]} 后置废话`
	items, err := parseFocusItems(raw)
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("want 3 items (empty title dropped, cap 3), got %d", len(items))
	}
	if items[0].Severity != "medium" {
		t.Fatalf("invalid severity must normalize to medium, got %s", items[0].Severity)
	}
}

func TestFocusPromptGroundsInFacts(t *testing.T) {
	input := &focusInput{ActiveP0: 2, PendingConfirm: 3}
	sys, user := buildFocusPrompts(input)
	if !strings.Contains(sys, "不得臆造") {
		t.Fatalf("system prompt must forbid fabrication")
	}
	if !strings.Contains(user, `"active_p0_alerts":2`) {
		t.Fatalf("user prompt must carry facts, got %s", user)
	}
}
