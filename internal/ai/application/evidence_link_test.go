package application

import (
	"context"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/domain"
)

type fakeEvidenceLinkPort struct {
	calls [][4]string
	err   error
}

func (f *fakeEvidenceLinkPort) Link(ctx context.Context, evidenceID, subjectType, subjectID, relation string) error {
	f.calls = append(f.calls, [4]string{evidenceID, subjectType, subjectID, relation})
	return f.err
}

func TestSendMessageLinksSupportingEvidenceToAlertAndSession(t *testing.T) {
	svc, repo, _, _, _, _ := newChatTestService(t)
	alert := longTransactionTestAlert()
	alert.ID = "al-1"
	svc.alerts = &fakeAnalyzeAlertReader{alert: alert}
	port := &fakePostgresEvidencePort{result: &PostgresEvidenceResult{
		Status:     EvidenceStatusOK,
		EvidenceID: "ev-pg-1",
		Sessions: []PostgresSession{{
			SessionID: 42, SessionStatus: "idle in transaction", TransactionExecutionTime: 900,
		}},
	}}
	svc.SetPostgresEvidence(port, &fakePostgresEvidenceStore{}, 0)
	links := &fakeEvidenceLinkPort{}
	svc.SetEvidenceLinks(links)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1"})

	if _, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "分析这条长事务告警",
	}); err != nil {
		t.Fatalf("send message: %v", err)
	}
	if len(links.calls) == 0 {
		t.Fatal("expected evidence link writes")
	}
	// 每条证据（指标、postgres 现场）都应同时关联到告警与会话。
	type key struct{ ev, sub string }
	seen := map[key]bool{}
	for _, call := range links.calls {
		if call[0] == "" {
			t.Fatal("empty evidence id in link")
		}
		if call[3] != EvidenceRelationSupporting {
			t.Fatalf("unexpected relation: %+v", call)
		}
		seen[key{call[0], call[1]}] = true
	}
	evidenceIDs := map[string]bool{}
	for _, call := range links.calls {
		evidenceIDs[call[0]] = true
	}
	for ev := range evidenceIDs {
		if !seen[key{ev, EvidenceSubjectAlert}] || !seen[key{ev, EvidenceSubjectAISession}] {
			t.Fatalf("evidence %s missing alert/session link: %+v", ev, links.calls)
		}
	}
}

func TestLinkEvidenceBestEffortSkipsFailedEvidence(t *testing.T) {
	links := &fakeEvidenceLinkPort{}
	data := &chatContextData{
		Alert: &AlertContext{ID: "al-1"},
		Postgres: &PostgresEvidenceResult{
			Status: EvidenceStatusError, EvidenceID: "ev-bad",
		},
		Observations: []ChatObservation{
			{EvidenceID: "ev-ok", Status: EvidenceStatusOK},
			{EvidenceID: "ev-failed", Status: EvidenceStatusError},
		},
	}
	linkEvidenceBestEffort(context.Background(), links, data, "")
	for _, call := range links.calls {
		if strings.Contains(call[0], "ev-bad") || strings.Contains(call[0], "ev-failed") {
			t.Fatalf("failed evidence must not be linked as supporting: %+v", call)
		}
	}
	found := false
	for _, call := range links.calls {
		if call[0] == "ev-ok" {
			found = true
		}
	}
	if !found {
		t.Fatalf("ok evidence not linked: %+v", links.calls)
	}
}

func TestLinkEvidenceBestEffortNilPortNoop(t *testing.T) {
	// 未注入端口时必须静默跳过，不得 panic。
	linkEvidenceBestEffort(context.Background(), nil, &chatContextData{
		Postgres: &PostgresEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-1"},
	}, "s-1")
}
