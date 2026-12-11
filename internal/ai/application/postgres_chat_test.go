package application

import (
	"context"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/internal/ai/toolgateway"
)

type fakePostgresEvidencePort struct {
	query       PostgresEvidenceQuery
	queryUserID string
	result      *PostgresEvidenceResult
	err         error
	calls       int
}

func (f *fakePostgresEvidencePort) Collect(_ context.Context, userID string, query PostgresEvidenceQuery) (*PostgresEvidenceResult, error) {
	f.query = query
	f.queryUserID = userID
	f.calls++
	return f.result, f.err
}

func longTransactionTestAlert() *AlertContext {
	alert := evidenceTestAlert()
	alert.Labels = map[string]string{
		"account_id": "acc-1", "region": "cn-north-4", "project_id": "p-1",
		"ces_namespace": "SYS.RDS", "metric_name": "oldest_transaction_duration",
		"cloud_resource_id": "30715ce0000000000000000000000000in03",
		"rds_cluster_id":    "30715ce0000000000000000000000000in03",
	}
	return alert
}

func TestSendMessageBuildsEvidenceBackedPostgresDiagnosis(t *testing.T) {
	svc, repo, _, _, _, _ := newChatTestService(t)
	svc.alerts = &fakeAnalyzeAlertReader{alert: longTransactionTestAlert()}
	port := &fakePostgresEvidencePort{result: &PostgresEvidenceResult{
		Status: EvidenceStatusOK,
		Sessions: []PostgresSession{{
			SessionID: 42, SessionStatus: "idle in transaction", TransactionExecutionTime: 900,
			QueryID: "query-42", AppName: "payment-worker", WaitEventType: "Client", WaitEventName: "ClientRead",
			SQLOperation: "UPDATE", SQLSummary: "UPDATE orders SET status = ? WHERE id = ?",
		}},
		TopSQL: []PostgresTopSQL{{QueryID: "query-42", SQLOperation: "UPDATE", SQLSummary: "UPDATE orders SET status = ? WHERE id = ?"}},
	}}
	store := &fakePostgresEvidenceStore{}
	svc.SetPostgresEvidence(port, store, 0)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1"})

	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "分析这条长事务告警的可能原因",
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	if port.calls != 1 || port.query.InstanceID != "30715ce0000000000000000000000000in03" {
		t.Fatalf("unexpected postgres query: calls=%d query=%+v", port.calls, port.query)
	}
	if store.saved == nil || result.Answer.Diagnosis == nil {
		t.Fatalf("missing persisted evidence or diagnosis: %+v", result.Answer)
	}
	if result.Answer.Diagnosis.RootCause.Code != "idle_in_transaction" || result.Answer.Diagnosis.RootCause.Status != "confirmed" {
		t.Fatalf("unexpected root cause: %+v", result.Answer.Diagnosis.RootCause)
	}
	if result.Answer.InsufficientContext {
		t.Fatal("evidence-backed confirmed category must not be marked insufficient")
	}
	if !strings.Contains(result.Answer.Summary, "空闲长事务") || strings.Contains(result.Answer.Summary, "备份") {
		t.Fatalf("summary is not evidence bounded: %q", result.Answer.Summary)
	}
	for _, expected := range []string{"payment-worker", "query-42", "900 秒"} {
		if !strings.Contains(result.Answer.Summary+strings.Join(result.Answer.Recommendations, " "), expected) {
			t.Fatalf("fallback template missing concrete fact %q: summary=%q recommendations=%v", expected, result.Answer.Summary, result.Answer.Recommendations)
		}
	}
	foundFact := false
	foundTopSQL := false
	for _, fact := range result.Answer.Diagnosis.Facts {
		if strings.Contains(fact.Statement, "query-42") && fact.EvidenceID != "" {
			foundFact = true
		}
		if strings.Contains(fact.Statement, "关联 Top SQL") && strings.Contains(fact.Statement, "UPDATE orders") {
			foundTopSQL = true
		}
	}
	if !foundFact || !foundTopSQL {
		t.Fatalf("session or Top SQL fact with evidence id missing: %+v", result.Answer.Diagnosis.Facts)
	}
	if !hasToolCall(result.ToolCalls, chatToolPostgresActivity, EvidenceStatusOK) {
		t.Fatalf("postgres tool observation missing: %+v", result.ToolCalls)
	}
}

func TestSendMessagePreservesGroundedModelPostgresNarrative(t *testing.T) {
	svc, repo, _, chat, _, _ := newChatTestService(t)
	svc.alerts = &fakeAnalyzeAlertReader{alert: longTransactionTestAlert()}
	chat.content = "payment-worker 的 1/1 条会话为空闲长事务，最长 900 秒，最后 Query ID query-42。建议在 payment-worker 中核对 query-42 的事务提交与连接归还。"
	svc.SetPostgresEvidence(&fakePostgresEvidencePort{result: &PostgresEvidenceResult{
		Status: EvidenceStatusOK,
		Sessions: []PostgresSession{{
			SessionID: 42, SessionStatus: "idle in transaction", TransactionExecutionTime: 900,
			QueryID: "query-42", AppName: "payment-worker", SQLOperation: "UPDATE", SQLSummary: "UPDATE orders SET status = ? WHERE id = ?",
		}},
	}}, &fakePostgresEvidenceStore{}, 0)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1"})

	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "分析这条长事务告警",
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	if !strings.Contains(result.Answer.Summary, "payment-worker") || !strings.Contains(result.Answer.Summary, "query-42") {
		t.Fatalf("grounded model summary must be preserved: %q", result.Answer.Summary)
	}
	// v2 语义（批次 4.2）：模型建议以自由文本叙事存在于 summary——
	// 结构化 recommendations 数组无模型通道，postgres 场景由服务端模板填充
	// 并如实标注 platform_rule 来源（确定性模板，非模型声明）。
	if len(result.Answer.Recommendations) == 0 {
		t.Fatalf("postgres template recommendations must fill empty array: %+v", result.Answer.Recommendations)
	}
	if len(result.Answer.RecommendationItems) == 0 || result.Answer.RecommendationItems[0].SourceType != RecommendationSourcePlatformRule {
		t.Fatalf("template recommendations must be labeled as platform_rule: %+v", result.Answer.RecommendationItems)
	}
	// 模型叙事中的定位事实（query-42）不得被模板套话覆盖。
	if !strings.Contains(result.Answer.Summary, "query-42") {
		t.Fatalf("grounded narrative must survive template fallback: %q", result.Answer.Summary)
	}
}

func TestAnalyzeAlertIncludesPostgresDiagnosis(t *testing.T) {
	invoker := &fakeToolInvoker{resp: &toolgateway.ToolResponse{Allowed: true, Data: map[string]any{
		"summary": "疑似未提交",
	}}}
	svc := NewAnalyzeService(&fakeAnalyzeAlertReader{alert: longTransactionTestAlert()}, invoker, "provider-1", NoopAuditRecorder{})
	svc.SetMetricEvidence(&fakeEvidenceCollector{result: &MetricEvidenceResult{
		Status: EvidenceStatusOK, Metrics: []MetricEvidence{{Metric: "oldest_transaction_duration", EvidenceID: "ev-metric-1"}},
	}})
	svc.SetEvidenceSnapshots(&fakeEvidenceSnapshotStore{}, 0)
	port := &fakePostgresEvidencePort{result: &PostgresEvidenceResult{
		Status:     EvidenceStatusOK,
		Sessions:   []PostgresSession{{SessionID: 42, SessionStatus: "idle in transaction", TransactionExecutionTime: 900, QueryID: "query-42"}},
		TopSQL:     []PostgresTopSQL{{QueryID: "query-42", Count: 3}},
		WaitEvents: []PostgresWaitEvent{{WaitEventType: "Lock", WaitEventName: "transactionid", Count: 1}},
	}}
	svc.SetPostgresEvidence(port, &fakePostgresEvidenceStore{}, 0)

	out, err := svc.AnalyzeAlert(context.Background(), "u-1", AnalyzeAlertInput{AlertID: "a1", IncludeMetrics: true})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if _, ok := invoker.captured.Payload["postgres_activity"].(*PostgresEvidenceResult); !ok {
		t.Fatalf("provider payload missing postgres activity: %#v", invoker.captured.Payload)
	}
	topSQL, ok := invoker.captured.Payload["postgres_top_sql"].(*PostgresTopSQLEvidenceResult)
	if !ok || topSQL == nil || topSQL.EvidenceID == "" {
		t.Fatalf("provider payload missing independent postgres top sql evidence: %#v", invoker.captured.Payload["postgres_top_sql"])
	}
	waitEvents, ok := invoker.captured.Payload["postgres_wait_events"].(*PostgresWaitEventEvidenceResult)
	if !ok || waitEvents == nil || waitEvents.EvidenceID == "" {
		t.Fatalf("provider payload missing independent postgres wait events evidence: %#v", invoker.captured.Payload["postgres_wait_events"])
	}
	if !strings.Contains(invoker.captured.UserPrompt, topSQL.EvidenceID) || !strings.Contains(invoker.captured.UserPrompt, waitEvents.EvidenceID) {
		t.Fatalf("analysis user prompt must carry independent dimension evidence ids: %s", invoker.captured.UserPrompt)
	}
	if out.Diagnosis == nil || out.Diagnosis.RootCause.Code != "idle_in_transaction" || out.Summary == "疑似未提交" {
		t.Fatalf("analysis diagnosis was not applied: %+v", out)
	}
	foundActivityRef := false
	for _, ref := range out.References {
		if strings.Contains(ref, "observability evidence ev-") && ref != "observability evidence ev-metric-1" {
			foundActivityRef = true
		}
	}
	if !foundActivityRef {
		t.Fatalf("activity evidence reference missing: %+v", out.References)
	}
}

func TestAnalyzeAlertPostgresToolDeniedDoesNotCollect(t *testing.T) {
	invoker := &fakeToolInvoker{
		resp:         &toolgateway.ToolResponse{Allowed: true, Data: map[string]any{}},
		validateResp: &toolgateway.ToolResponse{Allowed: false, Reason: "missing tool permission"},
	}
	svc := NewAnalyzeService(&fakeAnalyzeAlertReader{alert: longTransactionTestAlert()}, invoker, "provider-1", NoopAuditRecorder{})
	port := &fakePostgresEvidencePort{}
	svc.SetPostgresEvidence(port, &fakePostgresEvidenceStore{}, 0)

	out, err := svc.AnalyzeAlert(context.Background(), "u-1", AnalyzeAlertInput{AlertID: "a1", IncludeMetrics: true})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if port.calls != 0 {
		t.Fatal("tool denied must not call RDS history API")
	}
	if out.Diagnosis == nil || out.Diagnosis.RootCause.Status != "undetermined" {
		t.Fatalf("tool denied must not produce a root cause: %+v", out.Diagnosis)
	}
}

func TestSendMessagePostgresFailureProducesMissingEvidence(t *testing.T) {
	svc, repo, _, _, _, _ := newChatTestService(t)
	svc.alerts = &fakeAnalyzeAlertReader{alert: longTransactionTestAlert()}
	port := &fakePostgresEvidencePort{result: &PostgresEvidenceResult{
		Status: EvidenceStatusPermissionDenied, Reason: "denied",
	}}
	svc.SetPostgresEvidence(port, &fakePostgresEvidenceStore{}, 0)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1"})

	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "分析根因",
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	if result.Answer.Diagnosis == nil || result.Answer.Diagnosis.RootCause.Status != "undetermined" {
		t.Fatalf("failed evidence must be undetermined: %+v", result.Answer.Diagnosis)
	}
	if !result.Answer.InsufficientContext || len(result.Answer.Diagnosis.MissingEvidence) == 0 {
		t.Fatalf("missing evidence must be explicit: %+v", result.Answer)
	}
	if strings.Contains(result.Answer.Summary, "未提交") || strings.Contains(result.Answer.Summary, "持续阻塞") {
		t.Fatalf("fallback summary contains speculation: %q", result.Answer.Summary)
	}
}

func TestAnalyzeAlertIncludesIndependentPostgresLockEvidence(t *testing.T) {
	invoker := &fakeToolInvoker{resp: &toolgateway.ToolResponse{Allowed: true, Data: map[string]any{
		"summary": "模型锁等待分析",
	}}}
	svc := NewAnalyzeService(&fakeAnalyzeAlertReader{alert: longTransactionTestAlert()}, invoker, "provider-1", NoopAuditRecorder{})
	port := &fakePostgresEvidencePort{result: &PostgresEvidenceResult{
		Status: EvidenceStatusOK,
		Sessions: []PostgresSession{
			{SessionID: 101, WaitEventType: "Lock", BlockedProcessID: "[102]", SampleTime: "2026-05-05 10:00:00"},
			{SessionID: 102, SessionStatus: "active", QueryID: "q-blocking"},
		},
	}}
	svc.SetPostgresEvidence(port, &fakePostgresEvidenceStore{}, 0)

	out, err := svc.AnalyzeAlert(context.Background(), "u-1", AnalyzeAlertInput{AlertID: "a1", IncludeMetrics: true})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	lockPayload, ok := invoker.captured.Payload["postgres_lock"].(*PostgresLockEvidenceResult)
	if !ok || lockPayload == nil || len(lockPayload.Edges) != 1 {
		t.Fatalf("provider payload missing independent postgres lock: %#v", invoker.captured.Payload)
	}
	if !strings.Contains(invoker.captured.UserPrompt, `"postgres_lock"`) {
		t.Fatalf("user prompt missing postgres lock evidence: %s", invoker.captured.UserPrompt)
	}
	if out.Diagnosis == nil || out.Diagnosis.RootCause.Code != "lock_wait" {
		t.Fatalf("lock diagnosis missing: %+v", out.Diagnosis)
	}
	if len(out.Diagnosis.RootCause.EvidenceIDs) != 2 || out.Diagnosis.RootCause.EvidenceIDs[1] != lockPayload.EvidenceID {
		t.Fatalf("root cause must cite independent lock evidence: %+v", out.Diagnosis.RootCause.EvidenceIDs)
	}
	foundLockRef := false
	for _, ref := range out.References {
		if strings.Contains(ref, lockPayload.EvidenceID) {
			foundLockRef = true
		}
	}
	if !foundLockRef {
		t.Fatalf("lock evidence reference missing or scrubbed: %+v", out.References)
	}
}
