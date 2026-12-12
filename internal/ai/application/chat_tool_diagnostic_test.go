package application

import (
	"context"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/domain"
	aievidence "github.com/734965549/aiops/internal/ai/evidence"
)

// P1-5 定点补查工具执行器测试（design §7.2）：
// 覆盖端口调用契约（窗口/pid/工作负载范围）、证据定稿落库、
// 信封登记、权限拒绝短路、端口未配置降级。

type fakeTargetedQueryPort struct {
	activityQuery  PostgresEvidenceQuery
	activityResult *PostgresEvidenceResult
	activityCalls  int
	dbLogQuery     PostgresEvidenceQuery
	dbLogResult    *PostgresDBLogEvidenceResult
	dbLogCalls     int
	resolvePids    []int32
	resolveResult  *WorkloadResolutionEvidenceResult
	resolveCalls   int
}

func (f *fakeTargetedQueryPort) CollectSessionActivity(_ context.Context, _ string, q PostgresEvidenceQuery) (*PostgresEvidenceResult, error) {
	f.activityCalls++
	f.activityQuery = q
	if f.activityResult != nil {
		return f.activityResult, nil
	}
	return &PostgresEvidenceResult{
		Status: EvidenceStatusOK, ResourceID: q.ResourceID, InstanceID: q.InstanceID,
		WindowStart: q.From, WindowEnd: q.To,
		Sessions: []PostgresSession{{SessionID: 1001}, {SessionID: 1002}},
		SessionLifecycles: []PostgresSessionLifecycle{
			{SessionID: 1001, FirstSeen: "2026-12-09 14:00:00+08:00", LastSeen: "2026-12-09 14:30:00+08:00"},
			{SessionID: 1002, FirstSeen: "2026-12-09 14:02:00+08:00", LastSeen: "2026-12-09 14:20:00+08:00"},
		},
	}, nil
}

func (f *fakeTargetedQueryPort) CollectDBLogsTargeted(_ context.Context, _ string, q PostgresEvidenceQuery) (*PostgresDBLogEvidenceResult, error) {
	f.dbLogCalls++
	f.dbLogQuery = q
	if f.dbLogResult != nil {
		return f.dbLogResult, nil
	}
	return &PostgresDBLogEvidenceResult{
		Status: EvidenceStatusOK, ResourceID: q.ResourceID, InstanceID: q.InstanceID,
		WindowStart: q.From, WindowEnd: q.To,
		SlowLogs:  []PostgresSlowLogEntry{{}},
		ErrorLogs: []PostgresErrorLogEntry{{Pid: 1001}},
	}, nil
}

func (f *fakeTargetedQueryPort) ResolveSessionWorkloads(_ context.Context, _ string, _ PostgresEvidenceQuery, pids []int32) (*WorkloadResolutionEvidenceResult, error) {
	f.resolveCalls++
	f.resolvePids = append([]int32(nil), pids...)
	if f.resolveResult != nil {
		return f.resolveResult, nil
	}
	return &WorkloadResolutionEvidenceResult{
		Status:        EvidenceStatusOK,
		SchemaVersion: WorkloadResolutionEvidenceSchemaV1,
		Resolutions: []WorkloadResolution{
			{PID: 1001, Granularity: aievidence.WorkloadGranularityWorkload, WorkloadName: "payment-service", Namespace: "payment", WorkloadKind: "Deployment"},
		},
	}, nil
}

type fakeTraceEvidencePort struct {
	query  TraceEvidenceCollectQuery
	result *TraceEvidenceResult
	calls  int
}

func (f *fakeTraceEvidencePort) CollectTraces(_ context.Context, _ string, q TraceEvidenceCollectQuery) (*TraceEvidenceResult, error) {
	f.calls++
	f.query = q
	if f.result != nil {
		return f.result, nil
	}
	return &TraceEvidenceResult{Status: EvidenceStatusOK, SchemaVersion: TraceEvidenceSchemaV1}, nil
}

type fakeAppLogEvidencePort struct {
	query  ApplicationLogCollectQuery
	result *ApplicationLogEvidenceResult
	calls  int
}

func (f *fakeAppLogEvidencePort) CollectApplicationLogs(_ context.Context, _ string, q ApplicationLogCollectQuery) (*ApplicationLogEvidenceResult, error) {
	f.calls++
	f.query = q
	if f.result != nil {
		return f.result, nil
	}
	return &ApplicationLogEvidenceResult{Status: EvidenceStatusOK}, nil
}

func newDiagnosticToolTestService(t *testing.T) (*ChatService, *fakePostgresEvidenceStore) {
	t.Helper()
	repo := newFakeChatSessionRepo()
	tools := allowAllChatTools()
	for _, code := range []string{
		chatToolSessionLifecycle, chatToolDBLogQuery, chatToolWorkloadResolve,
		chatToolTraceQuery, chatToolLogsQuery, chatToolChangesQuery,
	} {
		tools.allowed[code] = true
	}
	chat := &fakeChatClient{providerID: "provider-1", content: chatAnswerJSON("ok")}
	audit := &capturingAIAudit{}
	alerts := &fakeAnalyzeAlertReader{alert: longTransactionTestAlert()}
	svc := NewChatService(repo, alerts, tools, chat, &fakeEvidenceCollector{}, audit)
	store := &fakePostgresEvidenceStore{}
	svc.SetPostgresEvidence(nil, store, 0)
	return svc, store
}

func diagnosticTestSession() *domain.Session {
	return &domain.Session{SessionID: "sess-1"}
}

// session.lifecycle：端口被调用、证据定稿落库、信封注册、观测聚焦请求 pid。
func TestSessionLifecycleToolCollectsFinalizesAndFocuses(t *testing.T) {
	svc, store := newDiagnosticToolTestService(t)
	targeted := &fakeTargetedQueryPort{}
	svc.SetDiagnosticToolPorts(targeted, nil, nil)
	data := provenanceTestData()
	data.Alert = longTransactionTestAlert()
	ok := svc.refreshSessionLifecycleObservation(context.Background(), "user-1", diagnosticTestSession(), data, map[string]any{
		"evidence_id": "ev-pg-1", "pids": []any{float64(1001)},
	})
	if !ok {
		t.Fatalf("expected successful execution")
	}
	if targeted.activityCalls != 1 {
		t.Fatalf("targeted port must be called exactly once, got %d", targeted.activityCalls)
	}
	if store.saved == nil || store.saved.EvidenceID == "" {
		t.Fatalf("evidence must be finalized and persisted with evidence id")
	}
	obs := data.Observations[len(data.Observations)-1]
	if obs.Status != EvidenceStatusOK || obs.EvidenceID == "" {
		t.Fatalf("unexpected observation: %+v", obs)
	}
	cycles, _ := obs.Data["session_lifecycles"].([]PostgresSessionLifecycle)
	if len(cycles) != 1 || cycles[0].SessionID != 1001 {
		t.Fatalf("observation must focus on requested pid only: %+v", obs.Data["session_lifecycles"])
	}
	found := false
	for _, env := range data.EvidenceItems {
		if env.EvidenceID == obs.EvidenceID && env.Type == "postgres_activity" {
			found = true
			if env.Payload == nil {
				t.Fatalf("envelope must carry typed payload for downstream provenance")
			}
		}
	}
	if !found {
		t.Fatalf("new evidence envelope must be registered in session")
	}
}

// db_log.query：窗口严格为锚点 ±window_seconds。
func TestDBLogQueryToolDerivesNarrowWindow(t *testing.T) {
	svc, _ := newDiagnosticToolTestService(t)
	targeted := &fakeTargetedQueryPort{}
	svc.SetDiagnosticToolPorts(targeted, nil, nil)
	data := provenanceTestData()
	data.Alert = longTransactionTestAlert()
	anchor := anchorNear(t, "2026-12-09 14:01:00+08:00")
	ok := svc.refreshDBLogQueryObservation(context.Background(), "user-1", diagnosticTestSession(), data, map[string]any{
		"evidence_id": "ev-pg-1", "anchor_time": anchor, "window_seconds": float64(300),
	})
	if !ok {
		t.Fatalf("expected successful execution")
	}
	if targeted.dbLogCalls != 1 {
		t.Fatalf("db log port must be called once, got %d", targeted.dbLogCalls)
	}
	if targeted.dbLogQuery.From != int64(anchor)-300 || targeted.dbLogQuery.To != int64(anchor)+300 {
		t.Fatalf("window must be anchor +/- window_seconds: %d..%d anchor=%v",
			targeted.dbLogQuery.From, targeted.dbLogQuery.To, anchor)
	}
}

// workload.resolve：pid 集合透传到端口，证据落库。
func TestWorkloadResolveToolPassesPids(t *testing.T) {
	svc, _ := newDiagnosticToolTestService(t)
	targeted := &fakeTargetedQueryPort{}
	svc.SetDiagnosticToolPorts(targeted, nil, nil)
	data := provenanceTestData()
	data.Alert = longTransactionTestAlert()
	ok := svc.refreshWorkloadResolveObservation(context.Background(), "user-1", diagnosticTestSession(), data, map[string]any{
		"evidence_id": "ev-pg-1", "pids": []any{float64(1001), float64(1002)},
	})
	if !ok {
		t.Fatalf("expected successful execution")
	}
	if targeted.resolveCalls != 1 || len(targeted.resolvePids) != 2 {
		t.Fatalf("resolve port must receive exact pids: calls=%d pids=%v", targeted.resolveCalls, targeted.resolvePids)
	}
	obs := data.Observations[len(data.Observations)-1]
	if obs.Status != EvidenceStatusOK {
		t.Fatalf("unexpected observation status: %+v", obs)
	}
}

// trace.query：工作负载范围从会话 workload_resolution 证据还原；缺证据时如实 skipped。
func TestTraceQueryToolResolvesWorkloadScope(t *testing.T) {
	svc, _ := newDiagnosticToolTestService(t)
	traces := &fakeTraceEvidencePort{}
	svc.SetDiagnosticToolPorts(&fakeTargetedQueryPort{}, traces, nil)
	data := provenanceTestData()
	data.Alert = longTransactionTestAlert()
	anchor := anchorNear(t, "2026-12-09 14:01:00+08:00")
	ok := svc.refreshTraceQueryObservation(context.Background(), "user-1", diagnosticTestSession(), data, map[string]any{
		"evidence_id": "ev-wl-1", "anchor_time": anchor,
		"workload": map[string]any{"cluster": "cce-prod", "namespace": "payment", "name": "payment-service"},
	})
	if !ok {
		t.Fatalf("expected successful execution")
	}
	if traces.calls != 1 {
		t.Fatalf("trace port must be called once, got %d", traces.calls)
	}
	if len(traces.query.WorkloadScopes) != 1 || traces.query.WorkloadScopes[0].WorkloadName != "payment-service" {
		t.Fatalf("workload scope must derive from resolution evidence: %+v", traces.query.WorkloadScopes)
	}
	if traces.query.InstanceID == "" {
		t.Fatalf("instance identity must derive from alert resource")
	}
}

// logs.query：关键字与严重度透传，工作负载范围还原。
func TestLogsQueryToolPassesKeywordsAndScope(t *testing.T) {
	svc, _ := newDiagnosticToolTestService(t)
	logs := &fakeAppLogEvidencePort{}
	svc.SetDiagnosticToolPorts(&fakeTargetedQueryPort{}, nil, logs)
	data := provenanceTestData()
	data.Alert = longTransactionTestAlert()
	anchor := anchorNear(t, "2026-12-09 14:01:00+08:00")
	keywords := "rollback"
	ok := svc.refreshLogsQueryObservation(context.Background(), "user-1", diagnosticTestSession(), data, map[string]any{
		"evidence_id": "ev-wl-1", "anchor_time": anchor,
		"workload": map[string]any{"namespace": "payment", "name": "payment-service"},
		"keywords": []any{keywords}, "min_severity": "ERROR",
	})
	if !ok {
		t.Fatalf("expected successful execution")
	}
	if logs.calls != 1 {
		t.Fatalf("log port must be called once, got %d", logs.calls)
	}
	if len(logs.query.Keywords) != 1 || logs.query.Keywords[0] != keywords {
		t.Fatalf("keywords must pass through: %+v", logs.query.Keywords)
	}
	if logs.query.MinSeverity != "ERROR" {
		t.Fatalf("min severity must pass through: %s", logs.query.MinSeverity)
	}
}

// changes.query：窗口为锚点前 24h，应用来自告警上下文。
func TestChangesQueryToolDerives24HourWindow(t *testing.T) {
	svc, _ := newDiagnosticToolTestService(t)
	changes := &fakeRecentChangesPort{result: &RecentChangesResult{
		Status: EvidenceStatusOK, Items: []RecentChangeItem{{ChangeID: "c-1", Title: "deploy"}},
	}}
	svc.SetRecentChanges(changes)
	data := provenanceTestData()
	data.Alert = longTransactionTestAlert()
	data.Alert.ApplicationID = "app-1"
	anchor := anchorNear(t, "2026-12-09 14:01:00+08:00")
	ok := svc.refreshChangesQueryObservation(context.Background(), "user-1", diagnosticTestSession(), data, map[string]any{
		"evidence_id": "ev-pg-1", "anchor_time": anchor,
	})
	if !ok {
		t.Fatalf("expected successful execution")
	}
	if changes.gotQ.WindowEnd == 0 {
		t.Fatalf("changes port must be called once")
	}
	if changes.gotQ.WindowEnd != int64(anchor) || changes.gotQ.WindowStart != int64(anchor)-24*3600 {
		t.Fatalf("window must be anchor-24h..anchor: %d..%d", changes.gotQ.WindowStart, changes.gotQ.WindowEnd)
	}
	obs := data.Observations[len(data.Observations)-1]
	if obs.Status != EvidenceStatusOK {
		t.Fatalf("unexpected observation: %+v", obs)
	}
}

// 权限拒绝：端口不被调用，观测如实拒绝。
func TestDiagnosticToolDeniedSkipsPort(t *testing.T) {
	svc, _ := newDiagnosticToolTestService(t)
	targeted := &fakeTargetedQueryPort{}
	svc.SetDiagnosticToolPorts(targeted, nil, nil)
	// 回收权限
	svc.tools = &fakeChatToolGateway{allowed: map[string]bool{}}
	data := provenanceTestData()
	data.Alert = longTransactionTestAlert()
	ok := svc.refreshSessionLifecycleObservation(context.Background(), "user-1", diagnosticTestSession(), data, map[string]any{
		"evidence_id": "ev-pg-1", "pids": []any{float64(1001)},
	})
	if ok {
		t.Fatalf("denied tool must not succeed")
	}
	if targeted.activityCalls != 0 {
		t.Fatalf("denied tool must not invoke data plane")
	}
	obs := data.Observations[len(data.Observations)-1]
	if obs.Allowed {
		t.Fatalf("observation must record denial")
	}
}

// 端口未配置：如实 skipped 而不是 panic 或伪造数据。
func TestDiagnosticToolSkippedWhenPortMissing(t *testing.T) {
	svc, _ := newDiagnosticToolTestService(t)
	data := provenanceTestData()
	data.Alert = longTransactionTestAlert()
	ok := svc.refreshSessionLifecycleObservation(context.Background(), "user-1", diagnosticTestSession(), data, map[string]any{
		"evidence_id": "ev-pg-1", "pids": []any{float64(1001)},
	})
	if ok {
		t.Fatalf("unconfigured port must not succeed")
	}
	obs := data.Observations[len(data.Observations)-1]
	if obs.Status != EvidenceStatusSkipped || !strings.Contains(obs.Reason, "not configured") {
		t.Fatalf("unexpected skip: %+v", obs)
	}
}
