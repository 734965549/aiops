package application

import (
	"context"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
)

func TestRecollectEvidenceCollectsAndLinksPostgresEvidence(t *testing.T) {
	svc, repo, _, _, audit, _ := newChatTestService(t)
	svc.alerts = &fakeAnalyzeAlertReader{alert: longTransactionTestAlert()}
	port := &fakePostgresEvidencePort{result: &PostgresEvidenceResult{
		Status: EvidenceStatusOK,
		Sessions: []PostgresSession{{
			SessionID: 42, SessionStatus: "idle in transaction", TransactionExecutionTime: 900,
			BlockedProcessID: "43",
		}},
		TopSQL:     []PostgresTopSQL{{QueryID: "query-42", Count: 2}},
		WaitEvents: []PostgresWaitEvent{{WaitEventType: "Lock", Count: 1}},
	}}
	store := &fakePostgresEvidenceStore{}
	svc.SetPostgresEvidence(port, store, 0)
	links := &fakeEvidenceLinkPort{}
	svc.SetEvidenceLinks(links)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1"})
	repo.messages["s-1"] = []domain.Message{{MessageID: "m-a", SessionID: "s-1", Role: domain.RoleAssistant, Content: "{}", CreatedAt: time.Now()}}

	result, err := svc.RecollectEvidence(context.Background(), RecollectEvidenceInput{
		UserID: "u-1", SessionID: "s-1", MessageID: "m-a", Collector: "postgres_activity",
	})
	if err != nil {
		t.Fatalf("recollect: %v", err)
	}
	if result.Status != EvidenceStatusOK || result.ActivityEvidenceID == "" || len(result.EvidenceIDs) == 0 {
		t.Fatalf("unexpected recollect result: %+v", result)
	}
	if result.TopSQLEvidenceID == "" || result.WaitEventsEvidenceID == "" {
		t.Fatalf("independent dimension evidence ids must be returned: %+v", result)
	}
	if result.CollectionTiming != EvidenceCollectTimingAIQuery || result.CurrentStateWarning == "" {
		t.Fatalf("missing ai_query timing/current-state warning: %+v", result)
	}
	if port.calls != 1 || store.saved == nil {
		t.Fatalf("collector/store not invoked: calls=%d saved=%+v", port.calls, store.saved)
	}
	seenMessage := false
	for _, call := range links.calls {
		if call[1] == EvidenceSubjectAIMessage && call[2] == "m-a" && call[3] == EvidenceRelationContext {
			seenMessage = true
		}
	}
	if !seenMessage {
		t.Fatalf("assistant message context link missing: %+v", links.calls)
	}
	foundAudit := false
	for _, row := range audit.rows {
		if row.Action == AuditToolInvoke && row.Payload["manual_recollect"] == true && row.Payload["timing"] == EvidenceCollectTimingAIQuery {
			foundAudit = true
		}
	}
	if !foundAudit {
		t.Fatalf("manual recollect audit missing: %+v", audit.rows)
	}
}

func TestRecollectEvidenceRejectsUnsupportedCollectorAndUserMessage(t *testing.T) {
	svc, repo, _, _, _, _ := newChatTestService(t)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1"})
	if _, err := svc.RecollectEvidence(context.Background(), RecollectEvidenceInput{
		UserID: "u-1", SessionID: "s-1", Collector: "shell",
	}); err == nil {
		t.Fatal("expected unsupported collector rejection")
	}
	repo.messages["s-1"] = []domain.Message{{MessageID: "m-u", SessionID: "s-1", Role: domain.RoleUser}}
	if _, err := svc.RecollectEvidence(context.Background(), RecollectEvidenceInput{
		UserID: "u-1", SessionID: "s-1", MessageID: "m-u",
	}); err == nil {
		t.Fatal("expected non-assistant message rejection")
	}
}
