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
	prompt := buildAnalysisUserPrompt(map[string]any{"alert_id": "al-1"}, nil, nil, nil, postgres)
	for _, want := range []string{`"trace"`, `"k8s_workload_events"`, "ev-tr", "ev-k8s"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("analysis user prompt must carry sub-evidence key %s: %s", want, prompt[:min(len(prompt), 200)])
		}
	}
	// 无子证据时键不出现（不污染模型上下文）。
	bare := buildAnalysisUserPrompt(map[string]any{"alert_id": "al-1"}, nil, nil, nil, &PostgresEvidenceResult{Status: EvidenceStatusOK})
	if strings.Contains(bare, "k8s_workload_events") {
		t.Fatalf("absent evidence must not appear in prompt: %s", bare[:min(len(bare), 200)])
	}
}
