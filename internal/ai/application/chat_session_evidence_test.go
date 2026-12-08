package application

import (
	"context"
	"testing"

	"github.com/734965549/aiops/internal/ai/domain"
)

type fakeSessionEvidenceReader struct {
	result *SessionEvidenceReuseResult
	err    error
	calls  int
}

func (f *fakeSessionEvidenceReader) ListBySession(_ context.Context, _, _ string, _ int) (*SessionEvidenceReuseResult, error) {
	f.calls++
	return f.result, f.err
}

func reusableSessionEvidence() *SessionEvidenceReuseResult {
	alert := &AlertContext{
		ID: "a1", Name: "HighCPU", Severity: "p1", Status: "firing",
		ApplicationID: "app-1", ApplicationName: "payment-service",
		ResourceID: "res-1", ResourceName: "ecs-1", ResourceType: "ecs",
		Labels: map[string]string{"namespace": "SYS.ECS"},
	}
	snapshot := alertSnapshot(alert)
	snapshot["evidence_id"] = "ev-alert-reuse"
	alertEvidence := &AlertSnapshotEvidenceResult{
		SchemaVersion: AlertSnapshotEvidenceSchemaV1, EvidenceID: "ev-alert-reuse",
		CollectedAt: 1700000700, Status: EvidenceStatusOK, AlertID: "a1",
		ApplicationID: "app-1", ResourceID: "res-1", Alert: snapshot,
	}
	metricEvidence := &MetricEvidenceResult{
		Status: EvidenceStatusOK, EvidenceID: "ev-metric-reuse", SchemaVersion: metricEvidenceSchemaVersion,
		ResourceID: "res-1", WindowStart: 1700000000, WindowEnd: 1700000600, CollectedAt: 1700000601,
		OriginalCount: 1, RetainedCount: 1,
		Metrics: []MetricEvidence{{Namespace: "SYS.ECS", Metric: "cpu_util", EvidenceID: "ev-metric-reuse", Points: [][2]float64{{1700000600, 97.4}}}},
	}
	return &SessionEvidenceReuseResult{Envelopes: []EvidenceEnvelope{
		{EvidenceID: alertEvidence.EvidenceID, Type: "alert_snapshot", Subject: "res-1", CollectedAt: alertEvidence.CollectedAt, Status: alertEvidence.Status, Payload: alertEvidence},
		{EvidenceID: metricEvidence.EvidenceID, Type: "metrics", Subject: "res-1", WindowStart: metricEvidence.WindowStart, WindowEnd: metricEvidence.WindowEnd, CollectedAt: metricEvidence.CollectedAt, Status: metricEvidence.Status, Payload: metricEvidence},
	}}
}

func TestDiagnosisSubjectChanged(t *testing.T) {
	before := domain.SessionContext{Page: "alerts", AlertID: "a1", ResourceID: "r1", ApplicationID: "app1", TimeRange: "30m", ProviderID: "p1"}
	same := before
	same.Page = "assets"
	same.ProviderID = "p2"
	if diagnosisSubjectChanged(before, same) {
		t.Fatal("page/provider changes must not refresh diagnosis subject")
	}
	for _, mutate := range []func(*domain.SessionContext){
		func(c *domain.SessionContext) { c.AlertID = "a2" },
		func(c *domain.SessionContext) { c.ResourceID = "r2" },
		func(c *domain.SessionContext) { c.ApplicationID = "app2" },
		func(c *domain.SessionContext) { c.TimeRange = "1h" },
	} {
		changed := before
		mutate(&changed)
		if !diagnosisSubjectChanged(before, changed) {
			t.Fatalf("expected subject change: %+v", changed)
		}
	}
}

func TestSendMessageFollowupReusesSessionEvidenceWithoutPrefetch(t *testing.T) {
	svc, repo, _, _, audit, evidence := newChatTestService(t)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1", TimeRange: "30m"})
	if _, err := svc.SendMessage(context.Background(), SendChatMessageInput{UserID: "u-1", SessionID: "s-1", Content: "帮我分析这个告警"}); err != nil {
		t.Fatalf("first send: %v", err)
	}
	if evidence.calls == 0 {
		t.Fatal("first turn must prefetch metric evidence")
	}

	reader := &fakeSessionEvidenceReader{result: reusableSessionEvidence()}
	svc.SetSessionEvidenceReader(reader)
	evidence.calls = 0
	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{UserID: "u-1", SessionID: "s-1", Content: "为什么会出现这种情况？"})
	if err != nil {
		t.Fatalf("followup send: %v", err)
	}
	if result.Status != chatStatusOK {
		t.Fatalf("status = %q", result.Status)
	}
	if reader.calls != 1 {
		t.Fatalf("reader calls = %d", reader.calls)
	}
	if evidence.calls != 0 {
		t.Fatalf("reuse followup must not prefetch metrics, calls = %d", evidence.calls)
	}
	for _, call := range result.ToolCalls {
		if call.ToolCode == chatToolMetricsQuery || call.ToolCode == chatToolPostgresActivity || call.ToolCode == chatToolAccountsList {
			t.Fatalf("reuse followup unexpectedly prefetched tool: %+v", call)
		}
	}
	foundMetricRef := false
	for _, ref := range result.References {
		if ref.Type == "observability_evidence" && ref.ID == "ev-metric-reuse" {
			foundMetricRef = true
		}
	}
	if !foundMetricRef {
		t.Fatalf("reused metric evidence reference missing: %+v", result.References)
	}
	last := audit.rows[len(audit.rows)-1]
	if last.Payload["intent"] != "reuse" {
		t.Fatalf("audit intent = %v", last.Payload["intent"])
	}
}

func TestSendMessageFollowupFallsBackToRefreshWithoutReusableEvidence(t *testing.T) {
	svc, repo, _, _, audit, evidence := newChatTestService(t)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1", TimeRange: "30m"})
	if _, err := svc.SendMessage(context.Background(), SendChatMessageInput{UserID: "u-1", SessionID: "s-1", Content: "帮我分析这个告警"}); err != nil {
		t.Fatalf("first send: %v", err)
	}
	reader := &fakeSessionEvidenceReader{result: &SessionEvidenceReuseResult{}}
	svc.SetSessionEvidenceReader(reader)
	evidence.calls = 0
	if _, err := svc.SendMessage(context.Background(), SendChatMessageInput{UserID: "u-1", SessionID: "s-1", Content: "继续分析"}); err != nil {
		t.Fatalf("followup send: %v", err)
	}
	if evidence.calls == 0 {
		t.Fatal("empty reuse result must fall back to refresh prefetch")
	}
	last := audit.rows[len(audit.rows)-1]
	if last.Payload["intent"] != "refresh" || last.Payload["evidence_reuse_fallback"] != "no_reusable_evidence" {
		t.Fatalf("fallback audit mismatch: %+v", last.Payload)
	}
}

func TestLoadReusedSessionEvidenceDropsExpiredCurrentState(t *testing.T) {
	svc, _, _, _, _, _ := newChatTestService(t)
	pg := &PostgresEvidenceResult{
		Status: EvidenceStatusOK, EvidenceID: "ev-pg-stale", CollectedAt: 100,
		WindowStart: 1, WindowEnd: 2, ResourceID: "res-1",
	}
	reader := &fakeSessionEvidenceReader{result: &SessionEvidenceReuseResult{Envelopes: []EvidenceEnvelope{{
		EvidenceID: pg.EvidenceID, Type: "postgres_activity", Subject: "res-1",
		WindowStart: 1, WindowEnd: 2, CollectedAt: 100, Status: EvidenceStatusOK, Payload: pg,
	}}}}
	svc.SetSessionEvidenceReader(reader)
	data := &chatContextData{}
	if svc.loadReusedSessionEvidence(context.Background(), "u-1", &domain.Session{SessionID: "s-1"}, data) {
		t.Fatal("expired current-state evidence must not be reusable")
	}
	if len(data.EvidenceItems) != 0 || len(data.Observations) != 0 || data.EvidenceReuseSkipped != 1 {
		t.Fatalf("expired evidence leaked into context: %+v observations=%+v", data.EvidenceItems, data.Observations)
	}
}
