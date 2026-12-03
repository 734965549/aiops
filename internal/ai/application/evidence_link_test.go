package application

import (
	"context"
	"testing"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/internal/ai/toolgateway"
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
	data := withEvidenceEnvelopes(&chatContextData{
		Alert: &AlertContext{ID: "al-1"},
		Postgres: &PostgresEvidenceResult{
			Status: EvidenceStatusError, EvidenceID: "ev-bad",
		},
		Observations: []ChatObservation{
			{EvidenceID: "ev-ok", Status: EvidenceStatusOK},
			{EvidenceID: "ev-failed", Status: EvidenceStatusError, Data: map[string]any{"resource_id": "res-1"}},
		},
	})
	linkEvidenceBestEffort(context.Background(), links, data, evidenceSubject{Type: EvidenceSubjectAlert, ID: "al-1"})
	// 新语义（S4）：失败证据不再静默跳过，而是以 missing 关联表达覆盖缺口；
	// 它绝不能以 supporting 出现。
	for _, call := range links.calls {
		if (call[0] == "ev-bad" || call[0] == "ev-failed") && call[3] == EvidenceRelationSupporting {
			t.Fatalf("failed evidence must not be linked as supporting: %+v", call)
		}
	}
	var okSupporting, badMissing, failedMissing bool
	for _, call := range links.calls {
		switch {
		case call[0] == "ev-ok" && call[3] == EvidenceRelationSupporting:
			okSupporting = true
		case call[0] == "ev-bad" && call[3] == EvidenceRelationMissing:
			badMissing = true
		case call[0] == "ev-failed" && call[3] == EvidenceRelationMissing:
			failedMissing = true
		}
	}
	if !okSupporting || !badMissing || !failedMissing {
		t.Fatalf("link semantics wrong: ok=%v bad_missing=%v failed_missing=%v calls=%+v",
			okSupporting, badMissing, failedMissing, links.calls)
	}
	resourceContext := false
	for _, call := range links.calls {
		if call[0] == "ev-failed" && call[1] == EvidenceSubjectAssetResource && call[2] == "res-1" && call[3] == EvidenceRelationContext {
			resourceContext = true
		}
	}
	if !resourceContext {
		t.Fatalf("observation resource context link missing: %+v", links.calls)
	}
}

func TestLinkEvidenceBestEffortNilPortNoop(t *testing.T) {
	// 未注入端口时必须静默跳过，不得 panic。
	linkEvidenceBestEffort(context.Background(), nil, &chatContextData{
		Postgres: &PostgresEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-1"},
	}, evidenceSubject{Type: EvidenceSubjectAISession, ID: "s-1"})
}

func TestSendMessageLinksEvidenceToAssistantMessage(t *testing.T) {
	svc, repo, _, _, _, _ := newChatTestService(t)
	alert := longTransactionTestAlert()
	alert.ID = "al-1"
	svc.alerts = &fakeAnalyzeAlertReader{alert: alert}
	svc.SetPostgresEvidence(&fakePostgresEvidencePort{result: &PostgresEvidenceResult{
		Status:     EvidenceStatusOK,
		EvidenceID: "ev-pg-1",
		Sessions:   []PostgresSession{{SessionID: 42, SessionStatus: "idle in transaction"}},
	}}, &fakePostgresEvidenceStore{}, 0)
	links := &fakeEvidenceLinkPort{}
	svc.SetEvidenceLinks(links)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1"})

	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "分析这条长事务告警",
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	// ai_message 关联必须使用真实持久化的 assistant 消息 ID，不是会话 ID 或告警 ID。
	found := false
	for _, call := range links.calls {
		if call[1] == EvidenceSubjectAIMessage {
			if call[2] != result.MessageID {
				t.Fatalf("ai_message link must use assistant message id: %+v vs %s", call, result.MessageID)
			}
			if call[3] != EvidenceRelationSupporting {
				t.Fatalf("ok evidence must be supporting: %+v", call)
			}
			found = true
		}
	}
	if !found {
		t.Fatalf("ai_message link missing: %+v", links.calls)
	}
}

func TestAnalyzeLinksEvidenceToAnalysisRun(t *testing.T) {
	alert := longTransactionTestAlert()
	alert.ID = "al-1"
	invoker := &fakeToolInvoker{validateResp: &toolgateway.ToolResponse{Allowed: true}}
	svc := NewAnalyzeService(&fakeAnalyzeAlertReader{alert: alert}, invoker, "provider-1", NoopAuditRecorder{})
	svc.SetPostgresEvidence(&fakePostgresEvidencePort{result: &PostgresEvidenceResult{
		Status:     EvidenceStatusOK,
		EvidenceID: "ev-pg-1",
		Sessions:   []PostgresSession{{SessionID: 42, SessionStatus: "idle in transaction"}},
	}}, &fakePostgresEvidenceStore{}, 0)
	links := &fakeEvidenceLinkPort{}
	svc.SetEvidenceLinks(links)

	out, err := svc.AnalyzeAlert(context.Background(), "u1", AnalyzeAlertInput{AlertID: "al-1", IncludeMetrics: true})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	// analysis_run 主体 ID 即本次分析的 conversation_id（审计同一标识）。
	var runLink, alertLink bool
	for _, call := range links.calls {
		if call[1] == EvidenceSubjectAnalysisRun {
			if call[2] != out.ConversationID {
				t.Fatalf("analysis_run link must use conversation id: %+v vs %s", call, out.ConversationID)
			}
			runLink = true
		}
		if call[1] == EvidenceSubjectAlert && call[2] == "al-1" {
			alertLink = true
		}
	}
	if !runLink || !alertLink {
		t.Fatalf("analysis_run/alert links missing: run=%v alert=%v calls=%+v", runLink, alertLink, links.calls)
	}
}

func TestLinkEvidenceBestEffortAssetResource(t *testing.T) {
	links := &fakeEvidenceLinkPort{}
	data := withEvidenceEnvelopes(&chatContextData{
		Evidence: &MetricEvidenceResult{
			Status:     EvidenceStatusOK,
			EvidenceID: "ev-m-1",
			ResourceID: "res-1",
			Metrics:    []MetricEvidence{{Metric: "cpu", EvidenceID: "ev-m-1"}},
		},
	})
	linkEvidenceBestEffort(context.Background(), links, data, evidenceSubject{Type: EvidenceSubjectAISession, ID: "s-1"})
	found := false
	for _, call := range links.calls {
		if call[1] == EvidenceSubjectAssetResource {
			if call[2] != "res-1" || call[3] != EvidenceRelationContext {
				t.Fatalf("asset_resource link wrong: %+v", call)
			}
			found = true
		}
	}
	if !found {
		t.Fatalf("asset_resource link missing: %+v", links.calls)
	}
	// 无资源标识的证据不得产生 asset_resource 关联。
	links2 := &fakeEvidenceLinkPort{}
	dataNoResource := withEvidenceEnvelopes(&chatContextData{
		Evidence: &MetricEvidenceResult{
			Status: EvidenceStatusOK, EvidenceID: "ev-m-1",
			Metrics: []MetricEvidence{{Metric: "cpu", EvidenceID: "ev-m-1"}},
		},
	})
	linkEvidenceBestEffort(context.Background(), links2, dataNoResource, evidenceSubject{Type: EvidenceSubjectAISession, ID: "s-1"})
	for _, call := range links2.calls {
		if call[1] == EvidenceSubjectAssetResource {
			t.Fatalf("empty resource must not produce asset_resource link: %+v", call)
		}
	}
}

func TestAnalyzePostgresScenarioAnnotatesRecommendationSource(t *testing.T) {
	invoker := &fakeToolInvoker{validateResp: &toolgateway.ToolResponse{Allowed: true}}
	svc := NewAnalyzeService(&fakeAnalyzeAlertReader{alert: longTransactionTestAlert()}, invoker, "provider-1", NoopAuditRecorder{})
	svc.SetPostgresEvidence(&fakePostgresEvidencePort{result: &PostgresEvidenceResult{
		Status:   EvidenceStatusOK,
		Sessions: []PostgresSession{{SessionID: 42, SessionStatus: "idle in transaction", TransactionExecutionTime: 900}},
	}}, &fakePostgresEvidenceStore{}, 0)

	out, err := svc.AnalyzeAlert(context.Background(), "u1", AnalyzeAlertInput{AlertID: "a1", IncludeMetrics: true})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if len(out.RecommendationItems) == 0 {
		t.Fatalf("platform recommendations must carry source items: %+v", out)
	}
	if len(out.RecommendationItems) != len(out.Recommendations) {
		t.Fatalf("items must align with recommendations: %+v vs %+v", out.RecommendationItems, out.Recommendations)
	}
	for i, item := range out.RecommendationItems {
		if item.SourceType != RecommendationSourcePlatformRule {
			t.Fatalf("source type wrong: %+v", item)
		}
		if item.SourceID != "postgres-long-transaction.v2" {
			t.Fatalf("source id must be template version: %+v", item)
		}
		if item.Statement != out.Recommendations[i] {
			t.Fatalf("statement must mirror recommendation: %+v vs %q", item, out.Recommendations[i])
		}
	}
}

func TestChatPostgresScenarioAnnotatesRecommendationSource(t *testing.T) {
	svc, repo, _, _, _, _ := newChatTestService(t)
	alert := longTransactionTestAlert()
	alert.ID = "al-1"
	svc.alerts = &fakeAnalyzeAlertReader{alert: alert}
	svc.SetPostgresEvidence(&fakePostgresEvidencePort{result: &PostgresEvidenceResult{
		Status:   EvidenceStatusOK,
		Sessions: []PostgresSession{{SessionID: 42, SessionStatus: "idle in transaction", TransactionExecutionTime: 900}},
	}}, &fakePostgresEvidenceStore{}, 0)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1"})

	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "分析这条长事务告警",
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	if result.Answer.Diagnosis == nil || result.Answer.Diagnosis.scenario != DiagnosisScenarioPostgresLongTransaction {
		t.Fatalf("expected postgres scenario, got %+v", result.Answer.Diagnosis)
	}
	if len(result.Answer.RecommendationItems) == 0 {
		t.Fatal("chat answer must annotate platform recommendations")
	}
	for _, item := range result.Answer.RecommendationItems {
		if item.SourceType != RecommendationSourcePlatformRule || item.SourceID == "" {
			t.Fatalf("chat annotation wrong: %+v", item)
		}
	}
}
