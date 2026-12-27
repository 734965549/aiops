package application

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
)

type fakeAlertHistoryReader struct {
	alert   *AlertContext
	history []*AlertContext
	err     error
	gotUser string
	gotQ    AlertResourceHistoryQuery
	calls   int
}

func (f *fakeAlertHistoryReader) GetForAnalysis(_ context.Context, _ string, _ string) (*AlertContext, error) {
	return f.alert, nil
}

func (f *fakeAlertHistoryReader) ListForResourceWindow(_ context.Context, userID string, q AlertResourceHistoryQuery) ([]*AlertContext, error) {
	f.calls++
	f.gotUser = userID
	f.gotQ = q
	if f.err != nil {
		return nil, f.err
	}
	return f.history, nil
}

func alertHistoryTestData() (*domain.Session, *chatContextData) {
	session := &domain.Session{SessionID: "s-1"}
	data := &chatContextData{
		Resource: testAssetContext(),
		AnalysisWindow: AnalysisWindow{
			From: 1000, To: 5000, Source: analysisWindowSourcePage, Timezone: "Asia/Shanghai",
		},
	}
	return session, data
}

func TestAppendFreeQuestionAlertHistoryReportsWindowAlerts(t *testing.T) {
	svc, _, _, _, _, _ := newChatTestService(t)
	svc.SetTimezone("Asia/Shanghai")
	reader := &fakeAlertHistoryReader{history: []*AlertContext{
		{ID: "a1", Name: "HighCPU", RuleName: "cpu-rule", Severity: "p1", Status: "recovered", OccurrenceCount: 2, FirstSeenAt: 1100, LastSeenAt: 1200, RecoveredAt: 1210},
		{ID: "a2", Name: "HighCPU", RuleName: "cpu-rule", Severity: "p1", Status: "recovered", OccurrenceCount: 1, FirstSeenAt: 2000, LastSeenAt: 2100, RecoveredAt: 2110},
	}}
	svc.alerts = reader
	session, data := alertHistoryTestData()

	svc.appendFreeQuestionAlertHistory(context.Background(), "u-1", session, "m-1", data)

	if reader.calls != 1 || reader.gotUser != "u-1" {
		t.Fatalf("history reader not called: calls=%d user=%q", reader.calls, reader.gotUser)
	}
	if reader.gotQ.ResourceID != "res-1" || reader.gotQ.CloudResourceID != "cluster-1" ||
		reader.gotQ.WindowStart != 1000 || reader.gotQ.WindowEnd != 5000 {
		t.Fatalf("unexpected query: %+v", reader.gotQ)
	}
	if len(data.Observations) != 1 {
		t.Fatalf("expected observation, got %+v", data.Observations)
	}
	obs := data.Observations[0]
	if obs.ToolCode != chatToolAlarmAnalyze || obs.Status != EvidenceStatusOK || !obs.Allowed {
		t.Fatalf("unexpected observation: %+v", obs)
	}
	if !strings.Contains(obs.Summary, "告警 2 条") || !strings.Contains(obs.Summary, "p1×2") {
		t.Fatalf("unexpected summary: %q", obs.Summary)
	}
	if obs.Data["source"] != "resource_alert_history" || obs.Data["alert_count"] != 2 {
		t.Fatalf("unexpected data: %+v", obs.Data)
	}
	if obs.Data["time_label"] != "01-01 08:16–09:23（北京时间）" {
		t.Fatalf("unexpected time label: %+v", obs.Data["time_label"])
	}
	alerts, _ := obs.Data["alerts"].([]map[string]any)
	if len(alerts) != 2 || alerts[0]["alert_id"] != "a1" || alerts[0]["rule_name"] != "cpu-rule" ||
		alerts[0]["first_seen_at_local"] != "1970-01-01 08:18:20" {
		t.Fatalf("unexpected alerts payload: %+v", alerts)
	}
}

func TestAppendFreeQuestionAlertHistoryNoAlertsUsesNotFoundWording(t *testing.T) {
	svc, _, _, _, _, _ := newChatTestService(t)
	svc.alerts = &fakeAlertHistoryReader{}
	session, data := alertHistoryTestData()

	svc.appendFreeQuestionAlertHistory(context.Background(), "u-1", session, "m-1", data)
	if len(data.Observations) != 1 {
		t.Fatalf("expected observation, got %+v", data.Observations)
	}
	obs := data.Observations[0]
	if obs.Status != EvidenceStatusOK || obs.Summary != "分析时段内未查到该资源的告警记录" {
		t.Fatalf("zero alerts must use 未查到 wording: %+v", obs)
	}
	if obs.Data["alert_count"] != 0 {
		t.Fatalf("alert_count = %v", obs.Data["alert_count"])
	}
}

func TestAppendFreeQuestionAlertHistoryPermissionAndError(t *testing.T) {
	svc, _, _, _, _, _ := newChatTestService(t)
	reader := &fakeAlertHistoryReader{err: errors.New("db down")}
	svc.alerts = reader
	svc.tools = &fakeChatToolGateway{allowed: map[string]bool{chatToolAlarmAnalyze: false}, reason: "tool permission denied"}
	session, data := alertHistoryTestData()

	svc.appendFreeQuestionAlertHistory(context.Background(), "u-1", session, "m-1", data)
	if reader.calls != 0 {
		t.Fatal("denied permission must not read alert history")
	}
	if len(data.Observations) != 1 || data.Observations[0].Status != "denied" {
		t.Fatalf("expected denied observation: %+v", data.Observations)
	}

	svc.tools = allowAllChatTools()
	data = &chatContextData{Resource: testAssetContext(), AnalysisWindow: AnalysisWindow{From: 1000, To: 5000, Source: analysisWindowSourcePage, Timezone: "Asia/Shanghai"}}
	svc.appendFreeQuestionAlertHistory(context.Background(), "u-1", session, "m-1", data)
	if len(data.Observations) != 1 || data.Observations[0].Status != EvidenceStatusError ||
		data.Observations[0].Reason != "resource alert history query failed" {
		t.Fatalf("expected error observation: %+v", data.Observations)
	}
}

func TestFreeQuestionResourceContextInjectsAlertHistoryIntoPrompt(t *testing.T) {
	svc, repo, _, chat, _, _ := newChatTestService(t)
	pageRes := subjectTestAsset("page-res", "orders-rds")
	svc.SetAssets(&fakeSubjectAssetReader{resources: map[string]*AssetContext{"page-res": pageRes}})
	svc.SetAssetDetails(&fakeSubjectAssetDetailPort{})
	svc.alerts = &fakeAlertHistoryReader{
		alert: &AlertContext{ID: "anchor", Name: "HighCPU", Severity: "p1", Status: "firing"},
		history: []*AlertContext{{
			ID: "a1", Name: "HighCPU", RuleName: "cpu-rule", Severity: "p1", Status: "recovered",
			OccurrenceCount: 3, FirstSeenAt: 1700000000, LastSeenAt: 1700000300,
		}},
	}
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "assets", ResourceID: "page-res"})

	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "这台 RDS 实例今天有哪些告警",
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	if !strings.Contains(chat.user, "resource_alert_history") || !strings.Contains(chat.user, `"alert_count":1`) {
		t.Fatalf("alert history observation not injected into prompt: %s", chat.user)
	}
	var found bool
	for _, call := range result.ToolCalls {
		if call.ToolCode == chatToolAlarmAnalyze && call.Status == EvidenceStatusOK && strings.Contains(call.Summary, "告警 1 条") {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing alert history tool call: %+v", result.ToolCalls)
	}
}

func TestAlertRulesObservationZeroRulesUsesNotFoundWording(t *testing.T) {
	svc, _, _, _, _, _ := newChatTestService(t)
	svc.SetAlertRules(&fakeAlertRuleListPort{result: &AlertRuleListResult{Status: EvidenceStatusOK}})
	session := &domain.Session{SessionID: "s-1"}
	data := &chatContextData{Resource: testAssetContext()}

	ok := svc.refreshAlertRulesObservation(context.Background(), "u-1", session, data, map[string]any{"namespace": "SYS.RDS"})
	if !ok {
		t.Fatalf("expected rule observation, got %+v", data.Observations)
	}
	obs := data.Observations[len(data.Observations)-1]
	if obs.Summary != "未查到告警规则（SYS.RDS，按当前查询条件）" {
		t.Fatalf("zero-rule summary = %q", obs.Summary)
	}
	note, _ := obs.Data["scope_note"].(string)
	if !strings.Contains(note, "未查到告警规则") || !strings.Contains(note, "不得推断未被规则覆盖") {
		t.Fatalf("scope note missing: %q", note)
	}
}

func TestChatSystemPromptRequiresNotFoundWordingForRulesAndAlertHistory(t *testing.T) {
	for _, want := range []string{
		"不得推断“未被规则覆盖”",
		"不得说没有告警或未被规则覆盖",
		"resource_alert_history",
		"分析时段内未查到告警记录",
	} {
		if !strings.Contains(chatSystemPrompt, want) {
			t.Fatalf("system prompt missing %q", want)
		}
	}
	_ = time.Now
}
