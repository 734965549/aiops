package application

import (
	"context"
	"strings"
	"testing"
)

type fakeRiskModel struct {
	content     string
	available   bool
	lastSystem  string
	lastUser    string
}

func (f *fakeRiskModel) Available() bool { return f.available }

func (f *fakeRiskModel) CompleteAnalysis(_ context.Context, systemPrompt, userPrompt string) (string, error) {
	f.lastSystem = systemPrompt
	f.lastUser = userPrompt
	return f.content, nil
}

type fakeRiskStats struct {
	total      int64
	rolledBack int64
}

func (f *fakeRiskStats) StatsByApplication(_ context.Context, _, _ string) (int64, int64, error) {
	return f.total, f.rolledBack, nil
}

type fakeAlertRisk struct{ count int64 }

func (f *fakeAlertRisk) CountFiringByApplication(_ context.Context, _ string) (int64, error) {
	return f.count, nil
}

func TestAnalyzeRiskStoresConclusion(t *testing.T) {
	svc, _ := setup(t)
	svc.SetRiskStatsRepository(&fakeRiskStats{total: 10, rolledBack: 2})
	svc.SetAlertRiskPort(&fakeAlertRisk{count: 3})
	c, err := svc.Create(context.Background(), testActor(), ChangeInput{
		Title: "支付网关 v2 发布", RiskLevel: "high", ApplicationID: "app-1",
		ReleasePlan: "x", RollbackPlan: "y",
	})
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	model := &fakeRiskModel{available: true, content: "风险评级：high 匹配\n风险点：回滚率 20%"}
	out, err := svc.AnalyzeRisk(context.Background(), testActor(), c.ChangeID, model)
	if err != nil {
		t.Fatalf("analyze failed: %v", err)
	}
	if out.AIRiskAnalysis == "" || out.AIRiskAnalyzedAt == nil {
		t.Fatalf("analysis must be stored: %+v", out)
	}
	// 结构化输入校验：证据入 prompt。
	if !strings.Contains(model.lastUser, "回滚率：20.0%") {
		t.Fatalf("rollback rate must be in prompt: %s", model.lastUser)
	}
	if !strings.Contains(model.lastUser, "firing 告警数：3") {
		t.Fatalf("alert count must be in prompt: %s", model.lastUser)
	}
	if !strings.Contains(model.lastSystem, "不得臆造") {
		t.Fatal("system prompt must enforce evidence-only constraint")
	}
	// 事件时间线。
	events, _ := svc.Events(context.Background(), c.ChangeID)
	found := false
	for _, e := range events {
		if e.EventType == "risk_analyzed" {
			found = true
		}
	}
	if !found {
		t.Fatal("risk_analyzed event missing")
	}
}

func TestAnalyzeRiskDegradesWithoutData(t *testing.T) {
	svc, _ := setup(t)
	// 不注入统计/告警端口——prompt 必须标注无数据而非臆造。
	c, err := svc.Create(context.Background(), testActor(), ChangeInput{
		Title: "无应用变更", RiskLevel: "medium", ReleasePlan: "x", RollbackPlan: "y",
	})
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	model := &fakeRiskModel{available: true, content: "分析"}
	_, err = svc.AnalyzeRisk(context.Background(), testActor(), c.ChangeID, model)
	if err != nil {
		t.Fatalf("analyze must pass in degraded mode: %v", err)
	}
	if !strings.Contains(model.lastUser, "无数据") {
		t.Fatalf("missing data must be honestly labeled: %s", model.lastUser)
	}
}

func TestAnalyzeRiskUnavailableModel(t *testing.T) {
	svc, _ := setup(t)
	c := createDraft(t, svc)
	if _, err := svc.AnalyzeRisk(context.Background(), testActor(), c.ChangeID, &fakeRiskModel{available: false}); err == nil {
		t.Fatal("unavailable model must be rejected")
	}
	if _, err := svc.AnalyzeRisk(context.Background(), testActor(), c.ChangeID, nil); err == nil {
		t.Fatal("nil model must be rejected")
	}
	// 空结论拒绝。
	model := &fakeRiskModel{available: true, content: "  "}
	if _, err := svc.AnalyzeRisk(context.Background(), testActor(), c.ChangeID, model); err == nil {
		t.Fatal("empty model output must be rejected")
	}
}
