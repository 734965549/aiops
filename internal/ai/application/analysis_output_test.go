package application

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
)

type fakeAnalysisOutputRepo struct {
	saved   *domain.AnalysisOutput
	bytes   int64
	expired []domain.AnalysisOutputCandidate
	oldest  []domain.AnalysisOutputCandidate
	purged  []string
	reasons []string
}

func (f *fakeAnalysisOutputRepo) Save(_ context.Context, output *domain.AnalysisOutput) error {
	f.saved = output
	return nil
}
func (f *fakeAnalysisOutputRepo) ContentBytes(context.Context) (int64, error) { return f.bytes, nil }
func (f *fakeAnalysisOutputRepo) ListExpiredOutputs(context.Context, time.Time, int) ([]domain.AnalysisOutputCandidate, error) {
	return f.expired, nil
}
func (f *fakeAnalysisOutputRepo) ListOldestOutputs(context.Context, int) ([]domain.AnalysisOutputCandidate, error) {
	out := make([]domain.AnalysisOutputCandidate, 0, len(f.oldest))
	for _, candidate := range f.oldest {
		purged := false
		for _, id := range f.purged {
			if id == candidate.OutputID {
				purged = true
				break
			}
		}
		if !purged {
			out = append(out, candidate)
		}
	}
	return out, nil
}
func (f *fakeAnalysisOutputRepo) PurgeOutputs(_ context.Context, ids []string, reason string, _ time.Time) (int, error) {
	f.purged = append(f.purged, ids...)
	f.reasons = append(f.reasons, reason)
	for _, id := range ids {
		for _, candidate := range f.oldest {
			if candidate.OutputID == id {
				f.bytes -= candidate.Bytes
			}
		}
	}
	return len(ids), nil
}

func TestAnalysisOutputRecordPreservesRawHashAndWindow(t *testing.T) {
	repo := &fakeAnalysisOutputRepo{}
	svc := NewAnalysisOutputService(repo, 1024)
	raw := json.RawMessage(`{"summary":"模型结论","evidence":["ev-1"]}`)
	err := svc.Record(context.Background(), AnalysisOutputInput{
		RunType: domain.AnalysisOutputRunChatMessage, RunID: "msg-1", UserID: "u1", SessionID: "s1", MessageID: "msg-1",
		ProviderID: "p1", ProviderName: "provider", Model: "model", PromptVersion: "v1", Status: "ok",
		WindowStart: 1700000000, WindowEnd: 1700003600,
		RawOutput: raw, FinalAnswer: map[string]any{"summary": "最终回答"},
		Validation: map[string]any{"status": "passed"}, EvidenceRefs: []map[string]string{{"evidence_id": "ev-1", "status": "ok"}},
	})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if repo.saved == nil || repo.saved.OutputID == "" || repo.saved.RunType != domain.AnalysisOutputRunChatMessage {
		t.Fatalf("saved = %+v", repo.saved)
	}
	wantRaw := compactJSON(raw)
	if string(repo.saved.RawOutput) != string(wantRaw) || repo.saved.RawOutputHash != sha256Hex(wantRaw) {
		t.Fatalf("raw/hash = %s/%s", repo.saved.RawOutput, repo.saved.RawOutputHash)
	}
	if repo.saved.WindowStart == nil || repo.saved.WindowStart.Unix() != 1700000000 || repo.saved.WindowEnd == nil {
		t.Fatalf("window = %+v/%+v", repo.saved.WindowStart, repo.saved.WindowEnd)
	}
	if len(repo.saved.FinalAnswer) == 0 || len(repo.saved.Validation) == 0 || len(repo.saved.EvidenceRefs) == 0 {
		t.Fatalf("metadata not persisted: %+v", repo.saved)
	}
}

func TestAnalysisOutputRecordTruncationKeepsOriginalHashAndFinalAnswer(t *testing.T) {
	repo := &fakeAnalysisOutputRepo{}
	svc := NewAnalysisOutputService(repo, 80)
	raw := json.RawMessage(`{"summary":"` + strings.Repeat("raw", 80) + `"}`)
	err := svc.Record(context.Background(), AnalysisOutputInput{
		RunType: domain.AnalysisOutputRunAnalyzeAlert, RunID: "run-1", RawOutput: raw,
		FinalAnswer: map[string]any{"summary": "final"},
	})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if repo.saved == nil || !repo.saved.Truncated || len(repo.saved.RawOutput) != 0 {
		t.Fatalf("expected raw dropped with truncation marker: %+v", repo.saved)
	}
	if repo.saved.RawOutputHash != sha256Hex(compactJSON(raw)) || len(repo.saved.FinalAnswer) == 0 {
		t.Fatalf("hash/final not preserved: %+v", repo.saved)
	}
}

func TestAnalysisOutputRetentionPurgesExpiredAndBudget(t *testing.T) {
	repo := &fakeAnalysisOutputRepo{
		bytes:   300,
		expired: []domain.AnalysisOutputCandidate{{OutputID: "ao-old", Bytes: 10}},
		oldest:  []domain.AnalysisOutputCandidate{{OutputID: "ao-1", Bytes: 150}, {OutputID: "ao-2", Bytes: 100}},
	}
	svc := NewAnalysisOutputRetentionService(repo, NoopAuditRecorder{}, 24*time.Hour, 200)
	expired, budget := svc.RunOnce(context.Background())
	if expired != 1 || budget != 1 {
		t.Fatalf("purged=%d/%d", expired, budget)
	}
	if len(repo.purged) != 2 || repo.purged[0] != "ao-old" || repo.purged[1] != "ao-1" {
		t.Fatalf("purged=%+v", repo.purged)
	}
	if repo.reasons[0] != AnalysisOutputPurgeReasonRetentionExpired || repo.reasons[1] != AnalysisOutputPurgeReasonStorageBudget {
		t.Fatalf("reasons=%+v", repo.reasons)
	}
}

func TestChatAnalysisOutputCaptureMapsRunAndEvidence(t *testing.T) {
	repo := &fakeAnalysisOutputRepo{}
	svc := &ChatService{analysisOutputs: NewAnalysisOutputService(repo, 4096)}
	session := &domain.Session{SessionID: "session-1", Context: domain.SessionContext{AlertID: "alert-1"}}
	data := withEvidenceEnvelopes(&chatContextData{Evidence: &MetricEvidenceResult{
		Status: EvidenceStatusOK, EvidenceID: "ev-1", WindowStart: 1700000000, WindowEnd: 1700003600,
	}})
	generation := &chatGeneration{
		Answer: ChatAnswer{Summary: "final", Analysis: &ChatAnalysisMeta{ProviderName: "p", Model: "m", PromptVersion: "chat.system.v1"}},
		Status: chatStatusOK, ProviderID: "provider-1", RawOutput: []byte(`{"summary":"raw"}`),
		Validation: map[string]any{"status": "passed"},
	}
	svc.recordChatAnalysisOutput(context.Background(), "user-1", session, "message-1", data, generation)
	if repo.saved == nil {
		t.Fatal("analysis output not saved")
	}
	if repo.saved.RunType != domain.AnalysisOutputRunChatMessage || repo.saved.RunID != "message-1" || repo.saved.SessionID != "session-1" || repo.saved.AlertID != "alert-1" {
		t.Fatalf("run linkage incorrect: %+v", repo.saved)
	}
	if repo.saved.ProviderName != "p" || repo.saved.Model != "m" || len(repo.saved.RawOutput) == 0 || len(repo.saved.EvidenceRefs) == 0 {
		t.Fatalf("output metadata incomplete: %+v", repo.saved)
	}
	if repo.saved.WindowStart == nil || repo.saved.WindowEnd == nil {
		t.Fatalf("event window missing: %+v", repo.saved)
	}

	repo.saved = nil
	data = &chatContextData{ResourceEvidence: &MetricEvidenceResult{
		Status: EvidenceStatusOK, WindowStart: 1700000100, WindowEnd: 1700003700,
		Metrics: []MetricEvidence{{Metric: "rds001_cpu_util", EvidenceID: "ev-cpu"}},
	}}
	svc.recordChatAnalysisOutput(context.Background(), "user-1", session, "message-2", data, generation)
	if repo.saved == nil || repo.saved.WindowStart == nil || repo.saved.WindowStart.Unix() != 1700000100 {
		t.Fatalf("resource saturation window fallback missing: %+v", repo.saved)
	}
}
