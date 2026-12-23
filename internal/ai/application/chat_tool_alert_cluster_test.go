package application

import (
	"context"
	"errors"
	"strings"
	"testing"

	apperr "github.com/734965549/aiops/pkg/errors"
)

type fakeAlertClusterPort struct {
	calls  int
	userID string
	input  AlertClusterInput
	result *AlertClusterResult
	err    error
}

func (f *fakeAlertClusterPort) AnalyzeCluster(_ context.Context, userID string, in AlertClusterInput) (*AlertClusterResult, error) {
	f.calls++
	f.userID = userID
	f.input = in
	return f.result, f.err
}

func newAlertClusterToolTestService(t *testing.T) (*ChatService, *fakeChatToolGateway) {
	t.Helper()
	repo := newFakeChatSessionRepo()
	tools := allowAllChatTools()
	tools.allowed[chatToolAlertClusterAnalyze] = true
	chat := &fakeChatClient{providerID: "provider-1", content: chatAnswerJSON("ok")}
	audit := &capturingAIAudit{}
	alerts := &fakeAnalyzeAlertReader{alert: evidenceTestAlert()}
	svc := NewChatService(repo, alerts, tools, chat, &fakeEvidenceCollector{}, audit)
	return svc, tools
}

func TestBuildAlertClusterQuery(t *testing.T) {
	anchor := &AlertContext{ID: "a1"}
	cases := []struct {
		name       string
		alert      *AlertContext
		raw        map[string]any
		wantStatus string
		wantReason string
		want       AlertClusterInput
	}{
		{
			name: "defaults to current alert anchor", alert: anchor,
			want: AlertClusterInput{AlertID: "a1"},
		},
		{
			name: "explicit params override anchor", alert: anchor,
			raw:  map[string]any{"alert_id": "a2", "window_minutes": float64(120), "max_alerts": float64(30)},
			want: AlertClusterInput{AlertID: "a2", WindowMinutes: 120, MaxAlerts: 30},
		},
		{
			name: "explicit alert id without alert context", alert: nil,
			raw:  map[string]any{"alert_id": "a2"},
			want: AlertClusterInput{AlertID: "a2"},
		},
		{
			name: "missing anchor skips", alert: nil,
			raw:        map[string]any{},
			wantStatus: "skipped", wantReason: "no_alert_anchor",
		},
		{
			name: "window too large", alert: anchor,
			raw:        map[string]any{"window_minutes": float64(AlertClusterMaxWindowMinutes + 1)},
			wantStatus: chatObservationStatusInvalidArgument,
		},
		{
			name: "window negative", alert: anchor,
			raw:        map[string]any{"window_minutes": float64(-1)},
			wantStatus: chatObservationStatusInvalidArgument,
		},
		{
			name: "max alerts too large", alert: anchor,
			raw:        map[string]any{"max_alerts": float64(AlertClusterMaxAlerts + 1)},
			wantStatus: chatObservationStatusInvalidArgument,
		},
		{
			name: "max alerts negative", alert: anchor,
			raw:        map[string]any{"max_alerts": float64(-1)},
			wantStatus: chatObservationStatusInvalidArgument,
		},
		{
			name: "alert id too long", alert: anchor,
			raw:        map[string]any{"alert_id": strings.Repeat("a", chatMetricMaxIdentityRunes+1)},
			wantStatus: chatObservationStatusInvalidArgument,
		},
		{
			name: "bad param type", alert: anchor,
			raw:        map[string]any{"window_minutes": "bad"},
			wantStatus: chatObservationStatusInvalidArgument,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, status, reason := buildAlertClusterQuery(tc.alert, tc.raw)
			if status != tc.wantStatus {
				t.Fatalf("status = %q, want %q (reason=%q)", status, tc.wantStatus, reason)
			}
			if tc.wantReason != "" && reason != tc.wantReason {
				t.Fatalf("reason = %q, want %q", reason, tc.wantReason)
			}
			if got != tc.want {
				t.Fatalf("query = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestAlertClusterToolAnalyzesAndWritesObservation(t *testing.T) {
	svc, _ := newAlertClusterToolTestService(t)
	port := &fakeAlertClusterPort{result: &AlertClusterResult{
		AnchorAlertID: "a1", WindowMinutes: 120, WindowStart: 100, WindowEnd: 7300,
		Summary: "窗口 120 分钟内聚合 3 条相关告警",
		Alerts:  []AlertClusterAlert{{AlertID: "a1", IsAnchor: true}},
		Groups:  []AlertClusterGroup{{GroupKey: "application:app1", Reason: "同应用告警汇聚", AlertIDs: []string{"a1", "a2"}}},
		RootCauseCandidates: []AlertClusterRootCauseCandidate{{
			Code: "shared_application_scope", Confidence: "medium", Statement: "多条告警汇聚在同一应用",
		}},
		BlastRadius: AlertClusterBlastRadius{
			AnchorResourceID: "r1", Status: EvidenceStatusOK,
			Nodes: []AlertClusterBlastNode{{ResourceID: "r1", Depth: 0, Relation: "anchor"}},
		},
		Timeline:    []AlertClusterTimelineEvent{{TS: 100, Event: "first_seen", AlertID: "a1"}},
		Limitations: []string{"related_alert_query_failed"},
	}}
	svc.SetAlertClusterService(port)
	data := &chatContextData{Alert: &AlertContext{ID: "a1"}}
	session := diagnosticTestSession()

	ok := svc.refreshAlertClusterObservation(context.Background(), "user-1", session, data, map[string]any{
		"window_minutes": float64(120), "max_alerts": float64(30),
	})
	if !ok {
		t.Fatal("expected successful alert cluster analysis")
	}
	if port.calls != 1 || port.userID != "user-1" {
		t.Fatalf("unexpected port call: calls=%d user=%q", port.calls, port.userID)
	}
	if port.input.AlertID != "a1" || port.input.WindowMinutes != 120 || port.input.MaxAlerts != 30 {
		t.Fatalf("unexpected input: %+v", port.input)
	}
	if len(data.Observations) != 1 {
		t.Fatalf("expected one observation, got %d", len(data.Observations))
	}
	obs := data.Observations[0]
	if obs.ToolCode != chatToolAlertClusterAnalyze || !obs.Allowed || obs.Status != EvidenceStatusOK {
		t.Fatalf("unexpected observation: %+v", obs)
	}
	if !strings.Contains(obs.Summary, "聚合 3 条相关告警") {
		t.Fatalf("unexpected summary: %q", obs.Summary)
	}
	if obs.Data["anchor_alert_id"] != "a1" || obs.Data["window_minutes"] != 120 {
		t.Fatalf("unexpected observation data: %+v", obs.Data)
	}
	if obs.Data["root_cause_candidates"] == nil || obs.Data["blast_radius"] == nil || obs.Data["limitations"] == nil {
		t.Fatalf("cluster result sections missing: %+v", obs.Data)
	}
}

func TestAlertClusterToolDeniedByPermission(t *testing.T) {
	svc, tools := newAlertClusterToolTestService(t)
	tools.allowed[chatToolAlertClusterAnalyze] = false
	port := &fakeAlertClusterPort{result: &AlertClusterResult{Summary: "should not run"}}
	svc.SetAlertClusterService(port)
	data := &chatContextData{Alert: &AlertContext{ID: "a1"}}

	ok := svc.refreshAlertClusterObservation(context.Background(), "user-1", diagnosticTestSession(), data, nil)
	if ok {
		t.Fatal("denied tool must not report success")
	}
	if port.calls != 0 {
		t.Fatalf("denied tool must not call port, calls=%d", port.calls)
	}
	if len(data.Observations) != 1 || data.Observations[0].Allowed || data.Observations[0].Status != "denied" {
		t.Fatalf("expected denied observation, got %+v", data.Observations)
	}
}

func TestAlertClusterToolSkipsWhenUnwiredOrNoAnchor(t *testing.T) {
	svc, _ := newAlertClusterToolTestService(t)
	data := &chatContextData{Alert: &AlertContext{ID: "a1"}}

	if ok := svc.refreshAlertClusterObservation(context.Background(), "user-1", diagnosticTestSession(), data, nil); ok {
		t.Fatal("unwired service must skip")
	}
	if obs := data.Observations[len(data.Observations)-1]; obs.Status != "skipped" || obs.Reason != "alert cluster service is not configured" {
		t.Fatalf("unexpected unwired observation: %+v", obs)
	}

	port := &fakeAlertClusterPort{result: &AlertClusterResult{Summary: "unused"}}
	svc.SetAlertClusterService(port)
	data = &chatContextData{}
	if ok := svc.refreshAlertClusterObservation(context.Background(), "user-1", diagnosticTestSession(), data, map[string]any{}); ok {
		t.Fatal("missing anchor must skip")
	}
	if port.calls != 0 {
		t.Fatalf("missing anchor must not call port, calls=%d", port.calls)
	}
	if obs := data.Observations[0]; obs.Status != "skipped" || obs.Reason != "no_alert_anchor" {
		t.Fatalf("unexpected no-anchor observation: %+v", obs)
	}
}

func TestAlertClusterToolMapsErrors(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus string
	}{
		{name: "invalid argument", err: apperr.New(apperr.CodeInvalidArgument, "bad"), wantStatus: chatObservationStatusInvalidArgument},
		{name: "not found", err: apperr.New(apperr.CodeNotFound, "missing"), wantStatus: "not_found"},
		{name: "permission denied", err: apperr.New(apperr.CodePermissionDenied, "denied"), wantStatus: "not_found"},
		{name: "internal", err: errors.New("db down"), wantStatus: EvidenceStatusError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, _ := newAlertClusterToolTestService(t)
			svc.SetAlertClusterService(&fakeAlertClusterPort{err: tc.err})
			data := &chatContextData{Alert: &AlertContext{ID: "a1"}}
			if ok := svc.refreshAlertClusterObservation(context.Background(), "user-1", diagnosticTestSession(), data, nil); ok {
				t.Fatal("error must not report success")
			}
			if obs := data.Observations[0]; obs.Status != tc.wantStatus {
				t.Fatalf("status = %q, want %q (obs=%+v)", obs.Status, tc.wantStatus, obs)
			}
		})
	}
}
