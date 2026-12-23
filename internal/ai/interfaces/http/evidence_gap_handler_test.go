package http

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"testing"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	"github.com/734965549/aiops/internal/ai/evidence"
)

type fakeEvidenceGapUseCase struct {
	summaryWindow int
	detailCode    string
	detailLimit   int
	detailOffset  int
	summaryErr    error
	detailErr     error
}

func (f *fakeEvidenceGapUseCase) Summary(_ context.Context, windowHours int) (*aiapp.EvidenceGapSummary, error) {
	f.summaryWindow = windowHours
	if f.summaryErr != nil {
		return nil, f.summaryErr
	}
	return &aiapp.EvidenceGapSummary{
		WindowHours: windowHours, ScannedRows: 3,
		Items: []aiapp.EvidenceGapSummaryItem{{
			GapCode: evidence.GapLTSNotConfigured, AlertCount: 2, OccurrenceCount: 3,
			Remediation: evidence.GapRemediation{GapCode: evidence.GapLTSNotConfigured, Action: "配置 LTS", Category: "config", Priority: "p1", Owner: "cloud_ops"},
		}},
	}, nil
}

func (f *fakeEvidenceGapUseCase) Details(_ context.Context, gapCode string, windowHours, limit, offset int) ([]aiapp.EvidenceGapOccurrence, int64, error) {
	f.detailCode = gapCode
	f.detailLimit = limit
	f.detailOffset = offset
	if f.detailErr != nil {
		return nil, 0, f.detailErr
	}
	return []aiapp.EvidenceGapOccurrence{{OutputID: "o-1", AlertID: "a-1", Evidence: "application_log"}}, 7, nil
}

func (f *fakeEvidenceGapUseCase) ProbeTargets(_ context.Context, gapCode string) ([]aiapp.EvidenceGapProbeTarget, error) {
	if f.detailErr != nil {
		return nil, f.detailErr
	}
	return []aiapp.EvidenceGapProbeTarget{{TargetKey: "rds:acc1/inst-1", ProbeType: "rds_parameters", Status: "gap"}}, nil
}

func TestEvidenceGapHandlerSummary(t *testing.T) {
	usecase := &fakeEvidenceGapUseCase{}
	h := NewEvidenceGapHandler(usecase)
	c, w := newChatHandlerTestContext(http.MethodGet, "/ai/evidence-gaps/summary?window_hours=72", nil, nil, "admin")

	h.Summary(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if usecase.summaryWindow != 72 {
		t.Fatalf("window not propagated: %d", usecase.summaryWindow)
	}
	if !bytes.Contains(w.Body.Bytes(), []byte(`"gap_code":"lts_not_configured"`)) ||
		!bytes.Contains(w.Body.Bytes(), []byte(`"owner":"cloud_ops"`)) {
		t.Fatalf("unexpected body: %s", w.Body.String())
	}
}

func TestEvidenceGapHandlerSummaryDefaultWindow(t *testing.T) {
	usecase := &fakeEvidenceGapUseCase{}
	h := NewEvidenceGapHandler(usecase)
	c, w := newChatHandlerTestContext(http.MethodGet, "/ai/evidence-gaps/summary", nil, nil, "admin")

	h.Summary(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if usecase.summaryWindow != 168 {
		t.Fatalf("default window should be 168, got %d", usecase.summaryWindow)
	}
}

func TestEvidenceGapHandlerSummaryRejectsBadWindow(t *testing.T) {
	h := NewEvidenceGapHandler(&fakeEvidenceGapUseCase{})
	c, w := newChatHandlerTestContext(http.MethodGet, "/ai/evidence-gaps/summary?window_hours=abc", nil, nil, "admin")

	h.Summary(c)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
}

func TestEvidenceGapHandlerDetails(t *testing.T) {
	usecase := &fakeEvidenceGapUseCase{}
	h := NewEvidenceGapHandler(usecase)
	c, w := newChatHandlerTestContext(http.MethodGet, "/ai/evidence-gaps/details?gap_code=lts_not_configured&limit=20&offset=40", nil, nil, "admin")

	h.Details(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if usecase.detailCode != "lts_not_configured" || usecase.detailLimit != 20 || usecase.detailOffset != 40 {
		t.Fatalf("params not propagated: %+v", usecase)
	}
	if !bytes.Contains(w.Body.Bytes(), []byte(`"total":7`)) {
		t.Fatalf("total missing: %s", w.Body.String())
	}
	if !bytes.Contains(w.Body.Bytes(), []byte(`"probe_targets"`)) || !bytes.Contains(w.Body.Bytes(), []byte(`"rds:acc1/inst-1"`)) {
		t.Fatalf("probe targets missing: %s", w.Body.String())
	}
}

func TestEvidenceGapHandlerDetailsRequiresGapCode(t *testing.T) {
	h := NewEvidenceGapHandler(&fakeEvidenceGapUseCase{})
	c, w := newChatHandlerTestContext(http.MethodGet, "/ai/evidence-gaps/details", nil, nil, "admin")

	h.Details(c)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
}

func TestEvidenceGapHandlerDetailsUnknownCode(t *testing.T) {
	usecase := &fakeEvidenceGapUseCase{detailErr: errors.New("unknown evidence gap code")}
	h := NewEvidenceGapHandler(usecase)
	c, w := newChatHandlerTestContext(http.MethodGet, "/ai/evidence-gaps/details?gap_code=made_up", nil, nil, "admin")

	h.Details(c)

	// fake 直接返回包裹错误文本；真实服务经 errEvidenceGapUnknownCode 判定。
	// 这里用未包裹的文本错误验证非闭集错误走 500 而非 panic。
	if w.Code == http.StatusOK {
		t.Fatalf("expected error response, got 200")
	}
}

func TestEvidenceGapHandlerUnavailable(t *testing.T) {
	h := NewEvidenceGapHandler(nil)
	c, w := newChatHandlerTestContext(http.MethodGet, "/ai/evidence-gaps/summary", nil, nil, "admin")

	h.Summary(c)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", w.Code)
	}
}

type fakeNarrativeUseCase struct {
	gotWindow int
	result    *aiapp.EvidenceGapNarrative
	err       error
}

func (f *fakeNarrativeUseCase) Generate(_ context.Context, windowHours int) (*aiapp.EvidenceGapNarrative, error) {
	f.gotWindow = windowHours
	if f.err != nil {
		return nil, f.err
	}
	if f.result != nil {
		return f.result, nil
	}
	return &aiapp.EvidenceGapNarrative{
		WindowHours: windowHours,
		Items:       []aiapp.EvidenceGapNarrativeItem{{GapCode: "lts_not_configured", Priority: "high", Narrative: "n", FactBasis: "f"}},
	}, nil
}

func TestEvidenceGapHandlerNarrative(t *testing.T) {
	narrative := &fakeNarrativeUseCase{}
	h := NewEvidenceGapHandler(&fakeEvidenceGapUseCase{})
	h.SetNarrativeUseCase(narrative)
	c, w := newChatHandlerTestContext(http.MethodGet, "/ai/evidence-gaps/narrative?window_hours=72", nil, nil, "admin")

	h.Narrative(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if narrative.gotWindow != 72 {
		t.Fatalf("window not propagated: %d", narrative.gotWindow)
	}
	if !bytes.Contains(w.Body.Bytes(), []byte(`"gap_code":"lts_not_configured"`)) {
		t.Fatalf("unexpected body: %s", w.Body.String())
	}
}

func TestEvidenceGapHandlerNarrativeNotWired(t *testing.T) {
	h := NewEvidenceGapHandler(&fakeEvidenceGapUseCase{})
	c, w := newChatHandlerTestContext(http.MethodGet, "/ai/evidence-gaps/narrative", nil, nil, "admin")

	h.Narrative(c)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("unwired narrative port should be 503, got %d", w.Code)
	}
}

func TestEvidenceGapHandlerNarrativeDegradedPassthrough(t *testing.T) {
	narrative := &fakeNarrativeUseCase{result: &aiapp.EvidenceGapNarrative{
		WindowHours: 168, Items: []aiapp.EvidenceGapNarrativeItem{}, Degraded: true, Reason: "no_enabled_chat_model",
	}}
	h := NewEvidenceGapHandler(&fakeEvidenceGapUseCase{})
	h.SetNarrativeUseCase(narrative)
	c, w := newChatHandlerTestContext(http.MethodGet, "/ai/evidence-gaps/narrative", nil, nil, "admin")

	h.Narrative(c)

	if w.Code != http.StatusOK {
		t.Fatalf("degraded narrative is still 200, got %d", w.Code)
	}
	if !bytes.Contains(w.Body.Bytes(), []byte(`"reason":"no_enabled_chat_model"`)) {
		t.Fatalf("degradation reason must reach the client: %s", w.Body.String())
	}
}

// ---- 批次 F5：一键转执行端点 ----

type fakeRemediationUseCase struct {
	gotUserID string
	gotInput  aiapp.CreateRemediationExecutionInput
	out       *aiapp.CreateRemediationExecutionResult
	err       error
}

func (f *fakeRemediationUseCase) CreateExecution(_ context.Context, actorUserID string, in aiapp.CreateRemediationExecutionInput) (*aiapp.CreateRemediationExecutionResult, error) {
	f.gotUserID = actorUserID
	f.gotInput = in
	if f.err != nil {
		return nil, f.err
	}
	if f.out != nil {
		return f.out, nil
	}
	return &aiapp.CreateRemediationExecutionResult{TaskID: "task-9", Status: "pending_confirm", RiskLevel: "medium"}, nil
}

func TestEvidenceGapHandlerCreateRemediationExecution(t *testing.T) {
	remediation := &fakeRemediationUseCase{}
	h := NewEvidenceGapHandler(&fakeEvidenceGapUseCase{})
	h.SetRemediationUseCase(remediation)
	c, w := newChatHandlerTestContext(http.MethodPost, "/ai/evidence-gaps/remediation-executions", map[string]any{
		"gap_code":    "rds_log_disconnections_off",
		"target_keys": []string{"rds:acct-1/inst-9"},
	}, nil, "admin")

	h.CreateRemediationExecution(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if remediation.gotUserID != "admin" {
		t.Fatalf("actor not propagated: %q", remediation.gotUserID)
	}
	if remediation.gotInput.GapCode != "rds_log_disconnections_off" || len(remediation.gotInput.TargetKeys) != 1 {
		t.Fatalf("input not propagated: %+v", remediation.gotInput)
	}
	if !bytes.Contains(w.Body.Bytes(), []byte(`"task_id":"task-9"`)) {
		t.Fatalf("task id missing in response: %s", w.Body.String())
	}
}

func TestEvidenceGapHandlerCreateRemediationExecutionRequiresGapCode(t *testing.T) {
	h := NewEvidenceGapHandler(&fakeEvidenceGapUseCase{})
	h.SetRemediationUseCase(&fakeRemediationUseCase{})
	c, w := newChatHandlerTestContext(http.MethodPost, "/ai/evidence-gaps/remediation-executions", map[string]any{
		"target_keys": []string{"rds:a/b"},
	}, nil, "admin")

	h.CreateRemediationExecution(c)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
}

func TestEvidenceGapHandlerCreateRemediationExecutionPropagatesError(t *testing.T) {
	remediation := &fakeRemediationUseCase{err: errors.New("open remediation task already exists for this gap: task-1")}
	h := NewEvidenceGapHandler(&fakeEvidenceGapUseCase{})
	h.SetRemediationUseCase(remediation)
	c, w := newChatHandlerTestContext(http.MethodPost, "/ai/evidence-gaps/remediation-executions", map[string]any{
		"gap_code": "rds_log_disconnections_off",
	}, nil, "admin")

	h.CreateRemediationExecution(c)

	if w.Code == http.StatusOK {
		t.Fatalf("error must propagate, got 200: %s", w.Body.String())
	}
}

func TestEvidenceGapHandlerCreateRemediationExecutionUnavailableWhenUnset(t *testing.T) {
	h := NewEvidenceGapHandler(&fakeEvidenceGapUseCase{})
	c, w := newChatHandlerTestContext(http.MethodPost, "/ai/evidence-gaps/remediation-executions", map[string]any{
		"gap_code": "rds_log_disconnections_off",
	}, nil, "admin")

	h.CreateRemediationExecution(c)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when remediation usecase unset, got %d: %s", w.Code, w.Body.String())
	}
}
