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

func TestLoadReusedSessionEvidenceReattachesIndependentPostgresEvidence(t *testing.T) {
	svc, _, _, _, _, _ := newChatTestService(t)
	now := svc.now().Unix()
	activity := &PostgresEvidenceResult{
		Status: EvidenceStatusOK, EvidenceID: "ev-activity", TraceID: "trace-1", SchemaVersion: PostgresEvidenceSchemaV2,
		ResourceID: "res-1", WindowStart: now - 300, WindowEnd: now, CollectedAt: now,
	}
	topSQL := &PostgresTopSQLEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-top", SourceEvidenceID: activity.EvidenceID, CollectedAt: now}
	waitEvents := &PostgresWaitEventEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-wait", SourceEvidenceID: activity.EvidenceID, CollectedAt: now}
	lock := &PostgresLockEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-lock", SourceEvidenceID: activity.EvidenceID, CollectedAt: now}
	dbLog := &PostgresDBLogEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-db-log", TraceID: activity.TraceID, CollectedAt: now}
	appLog := &ApplicationLogEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-app-log", TraceID: activity.TraceID, CollectedAt: now}
	trace := &TraceEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-trace", SourceEvidenceID: activity.EvidenceID, CollectedAt: now}
	envelope := func(id, evidenceType string, payload any) EvidenceEnvelope {
		return EvidenceEnvelope{EvidenceID: id, Type: evidenceType, Subject: "res-1", CollectedAt: now, Status: EvidenceStatusOK, Payload: payload}
	}
	reader := &fakeSessionEvidenceReader{result: &SessionEvidenceReuseResult{Envelopes: []EvidenceEnvelope{
		envelope(activity.EvidenceID, "postgres_activity", activity),
		envelope(topSQL.EvidenceID, "postgres_top_sql", topSQL),
		envelope(waitEvents.EvidenceID, "postgres_wait_events", waitEvents),
		envelope(lock.EvidenceID, "postgres_lock", lock),
		envelope(dbLog.EvidenceID, "postgres_db_log", dbLog),
		envelope(appLog.EvidenceID, "application_log", appLog),
		envelope(trace.EvidenceID, "trace", trace),
	}}}
	svc.SetSessionEvidenceReader(reader)
	data := &chatContextData{}
	if !svc.loadReusedSessionEvidence(context.Background(), "u-1", &domain.Session{SessionID: "s-1"}, data) {
		t.Fatal("fresh postgres evidence must be reusable")
	}
	if data.Postgres == nil || data.Postgres.TopSQLEvidence != topSQL || data.Postgres.WaitEventEvidence != waitEvents ||
		data.Postgres.LockEvidence != lock || data.Postgres.DBLogEvidence != dbLog || data.Postgres.ApplicationLogEvidence != appLog ||
		data.Postgres.TraceEvidence != trace {
		t.Fatalf("independent postgres evidence not reattached: %+v", data.Postgres)
	}
	if len(data.Observations) != 1 || data.Observations[0].Data["top_sql_evidence"] != topSQL || data.Observations[0].Data["wait_event_evidence"] != waitEvents {
		t.Fatalf("reused observation lost dimension payloads: %+v", data.Observations)
	}
}

func TestLoadReusedSessionEvidenceKeepsNewestPostgresActivityObservation(t *testing.T) {
	svc, _, _, _, _, _ := newChatTestService(t)
	now := svc.now().Unix()
	newer := &PostgresEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-pg-new", CollectedAt: now, ResourceID: "res-1"}
	older := &PostgresEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-pg-old", CollectedAt: now - 60, ResourceID: "res-1"}
	envelope := func(ev *PostgresEvidenceResult) EvidenceEnvelope {
		return EvidenceEnvelope{EvidenceID: ev.EvidenceID, Type: "postgres_activity", Subject: "res-1", CollectedAt: ev.CollectedAt, Status: ev.Status, Payload: ev}
	}
	reader := &fakeSessionEvidenceReader{result: &SessionEvidenceReuseResult{Envelopes: []EvidenceEnvelope{envelope(older), envelope(newer)}}}
	svc.SetSessionEvidenceReader(reader)
	data := &chatContextData{}
	if !svc.loadReusedSessionEvidence(context.Background(), "u-1", &domain.Session{SessionID: "s-1"}, data) {
		t.Fatal("fresh postgres evidence must be reusable")
	}
	if data.Postgres != newer || postgresEvidencePayload(data) != newer {
		t.Fatalf("older activity must not overwrite newest reused observation: %+v", data.Postgres)
	}
	if len(data.Observations) != 1 || data.Observations[0].EvidenceID != newer.EvidenceID {
		t.Fatalf("only newest activity observation must enter prompt: %+v", data.Observations)
	}
	if len(data.EvidenceItems) != 2 {
		t.Fatalf("older evidence envelope must remain auditable/referenceable: %+v", data.EvidenceItems)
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
