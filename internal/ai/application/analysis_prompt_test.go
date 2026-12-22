package application

import (
	"strings"
	"testing"
)

// TestBuildAnalysisUserPromptIncludesSubEvidence 钉住子证据进入模型输入的集成面：
// 证据落库不等于证据进入分析——新增证据类型必须同时接入 user prompt 构造。
func TestBuildAnalysisUserPromptIncludesSubEvidence(t *testing.T) {
	postgres := &PostgresEvidenceResult{
		Status: EvidenceStatusOK, EvidenceID: "ev-pg",
		TraceEvidence:             &TraceEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-tr"},
		K8sWorkloadEventsEvidence: &K8sWorkloadEventsResult{Status: EvidenceStatusOK, EvidenceID: "ev-k8s"},
	}
	prompt := buildAnalysisUserPrompt(map[string]any{"alert_id": "al-1"}, nil, nil, nil, nil, postgres, nil, nil)
	for _, want := range []string{`"trace"`, `"k8s_workload_events"`, "ev-tr", "ev-k8s"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("analysis user prompt must carry sub-evidence key %s: %s", want, prompt[:min(len(prompt), 200)])
		}
	}
	// 无子证据时键不出现（不污染模型上下文）。
	bare := buildAnalysisUserPrompt(map[string]any{"alert_id": "al-1"}, nil, nil, nil, nil, &PostgresEvidenceResult{Status: EvidenceStatusOK}, nil, nil)
	if strings.Contains(bare, "k8s_workload_events") {
		t.Fatalf("absent evidence must not appear in prompt: %s", bare[:min(len(bare), 200)])
	}
}

func TestBuildAnalysisUserPromptIncludesMetricPeriodicity(t *testing.T) {
	periodicity := &MetricEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-period", Period: 3600}
	prompt := buildAnalysisUserPrompt(map[string]any{"alert_id": "al-1"}, nil, nil, periodicity, nil, nil, nil, nil)
	for _, want := range []string{`"metric_periodicity"`, "ev-period"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("analysis user prompt must carry periodicity %s: %s", want, prompt[:min(len(prompt), 200)])
		}
	}
	bare := buildAnalysisUserPrompt(map[string]any{"alert_id": "al-1"}, nil, nil, nil, nil, nil, nil, nil)
	if strings.Contains(bare, "metric_periodicity") {
		t.Fatalf("absent periodicity must not appear in prompt: %s", bare[:min(len(bare), 200)])
	}
}

func TestBuildAnalysisUserPromptIncludesRecentChangesAndSimilarCases(t *testing.T) {
	recent := &RecentChangesResult{
		Status: EvidenceStatusOK, EvidenceID: "ev-changes", ApplicationID: "app-1",
		Items: []RecentChangeItem{{ChangeID: "chg-1", Title: "发布 payment-service"}},
	}
	cases := []chatMemoryCase{{CaseID: "case-9", Summary: "历史结论：扩容后恢复"}}
	prompt := buildAnalysisUserPrompt(map[string]any{"alert_id": "al-1"}, nil, nil, nil, nil, nil, recent, cases)
	for _, want := range []string{`"recent_changes"`, "ev-changes", "chg-1", `"similar_cases"`, "case-9"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("analysis user prompt must carry %s: %s", want, prompt[:min(len(prompt), 240)])
		}
	}
	bare := buildAnalysisUserPrompt(map[string]any{"alert_id": "al-1"}, nil, nil, nil, nil, nil, nil, nil)
	for _, unwanted := range []string{"recent_changes", "similar_cases"} {
		if strings.Contains(bare, unwanted) {
			t.Fatalf("absent %s must not appear in prompt: %s", unwanted, bare[:min(len(bare), 200)])
		}
	}
}

func TestAnalysisSystemPromptForAlertIncludesRDSConnAppendix(t *testing.T) {
	alert := &AlertContext{Labels: map[string]string{
		"ces_namespace": "SYS.RDS",
		"metric_name":   "rds083_conn_usage",
	}}
	prompt := analysisSystemPromptForAlert(alert)
	for _, want := range []string{
		"连接来源工作负载",
		"K8s 工作负载事件",
		"similar_cases 是历史相似案例",
		"inferences: array",
		"RDS PostgreSQL 连接使用率诊断约束",
		"连接使用率升高是状态不是根因",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("analysis system prompt missing %q", want)
		}
	}
	longTx := analysisSystemPromptForAlert(&AlertContext{Labels: map[string]string{
		"ces_namespace": "SYS.RDS",
		"metric_name":   "oldest_transaction_duration",
	}})
	if strings.Contains(longTx, "RDS PostgreSQL 连接使用率诊断约束") {
		t.Fatal("long transaction prompt must not carry rdsconn appendix")
	}
}

func TestAnalysisSystemPromptForAlertIncludesHostsatAppendix(t *testing.T) {
	prompt := analysisSystemPromptForAlert(&AlertContext{Labels: map[string]string{
		"ces_namespace": "AGT.ECS",
		"metric_name":   "mem_usedPercent",
	}})
	for _, want := range []string{
		"指标周期性画像",
		"主机资源饱和诊断约束",
		"CPU/内存/磁盘饱和是状态不是根因",
		"不得建议重启实例作为处置",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("hostsat analysis system prompt missing %q", want)
		}
	}
}
