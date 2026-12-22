package application

import (
	"context"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/domain"
)

func int64Ptr(v int64) *int64 { return &v }

func genericMetricEvidence() *MetricEvidenceResult {
	return &MetricEvidenceResult{
		Status: EvidenceStatusOK, EvidenceID: "ev-metric-1", Timezone: "Asia/Shanghai",
		WindowStart: 1700000000, WindowEnd: 1700003600,
		Metrics: []MetricEvidence{{
			Namespace: "SYS.ECS", Metric: "cpu_util", Unit: "%",
			First: floatPtr(12.5), Peak: floatPtr(96.4), Last: floatPtr(30.1),
			Threshold: floatPtr(80), Operator: ">",
			BreachPoints: 12, BreachDays: 2, BreachTopHours: "02:00-02:59=8(66.7%)",
			PeakAt: int64Ptr(1700001233), PeakAtLocal: "2023-11-15 04:33",
			BreachFirstAt: int64Ptr(1700000100), BreachFirstAtLocal: "2023-11-15 04:18",
			Points: [][2]float64{{1700000000, 12.5}, {1700001233, 96.4}},
		}},
	}
}

func TestMetricFactThresholdComparison(t *testing.T) {
	facts := buildMetricFacts(genericMetricEvidence())
	if len(facts) != 1 {
		t.Fatalf("expected 1 fact, got %d", len(facts))
	}
	fact := facts[0]
	if !strings.Contains(fact.Statement, "超过规则阈值 80%") {
		t.Fatalf("threshold comparison missing: %q", fact.Statement)
	}
	if !strings.Contains(fact.Statement, "峰值 96.4%") || !strings.Contains(fact.Statement, "2023-11-15 04:33") {
		t.Fatalf("peak value/time missing: %q", fact.Statement)
	}
	if !strings.Contains(fact.Statement, "破限点 12") || !strings.Contains(fact.Statement, "首个越限 2023-11-15 04:18") {
		t.Fatalf("breach detail missing: %q", fact.Statement)
	}
	if !strings.Contains(fact.Statement, "跨 2 个自然日") {
		t.Fatalf("breach days missing: %q", fact.Statement)
	}
	if !strings.Contains(fact.Statement, "GMT+8") {
		t.Fatalf("timezone label missing: %q", fact.Statement)
	}
	if fact.EvidenceID != "ev-metric-1" || fact.Pointer != "/metrics/0" {
		t.Fatalf("evidence binding wrong: %+v", fact)
	}
}

func TestMetricFactOperatorDirectionAwareWording(t *testing.T) {
	t.Run("greater or equal does not claim strict exceed", func(t *testing.T) {
		evidence := genericMetricEvidence()
		evidence.Metrics[0].Operator = ">="
		facts := buildMetricFacts(evidence)
		if !strings.Contains(facts[0].Statement, "达到或超过规则阈值 80%") {
			t.Fatalf(">= breach wording wrong: %q", facts[0].Statement)
		}
		if strings.Contains(facts[0].Statement, "超过规则阈值 80%") && !strings.Contains(facts[0].Statement, "达到或超过规则阈值 80%") {
			t.Fatalf(">= fact must not use strict exceed wording: %q", facts[0].Statement)
		}
	})

	t.Run("low watermark peak is not written as breach value", func(t *testing.T) {
		evidence := genericMetricEvidence()
		evidence.Metrics[0].Operator = "<"
		facts := buildMetricFacts(evidence)
		statement := facts[0].Statement
		if !strings.Contains(statement, "窗口内出现低于规则阈值 80%（<）的点") {
			t.Fatalf("low watermark breach wording wrong: %q", statement)
		}
		if strings.Contains(statement, "峰值 96.4%，低于规则阈值") || strings.Contains(statement, "峰值 96.4%，超过规则阈值") {
			t.Fatalf("low watermark fact must not misuse peak as breach extreme: %q", statement)
		}
		if !strings.Contains(statement, "首个越限 2023-11-15 04:18") {
			t.Fatalf("low watermark fact must retain evidence-derived first breach time: %q", statement)
		}
	})

	t.Run("low watermark no breach does not claim high direction", func(t *testing.T) {
		evidence := genericMetricEvidence()
		evidence.Metrics[0].Operator = "<"
		evidence.Metrics[0].BreachPoints = 0
		evidence.Metrics[0].BreachFirstAtLocal = ""
		facts := buildMetricFacts(evidence)
		statement := facts[0].Statement
		if !strings.Contains(statement, "窗口内未出现低于规则阈值 80%（<）的点") {
			t.Fatalf("low watermark no-breach wording wrong: %q", statement)
		}
		if strings.Contains(statement, "未超过规则阈值") {
			t.Fatalf("low watermark no-breach must not use high-watermark wording: %q", statement)
		}
	})

	t.Run("unsupported operator is not misreported as no breach", func(t *testing.T) {
		evidence := genericMetricEvidence()
		evidence.Metrics[0].Operator = "gt"
		evidence.Metrics[0].BreachPoints = 0
		evidence.Metrics[0].BreachFirstAtLocal = ""
		facts := buildMetricFacts(evidence)
		statement := facts[0].Statement
		if !strings.Contains(statement, "未纳入平台确定性比较") {
			t.Fatalf("unsupported operator must be explicit: %q", statement)
		}
		if strings.Contains(statement, "未出现") || strings.Contains(statement, "未超过规则阈值") {
			t.Fatalf("unsupported operator must not be misreported as negative evidence: %q", statement)
		}
	})

	t.Run("equality operators do not invent ordering", func(t *testing.T) {
		for _, tc := range []struct {
			operator string
			want     string
		}{
			{operator: "=", want: "窗口内出现等于规则阈值 80%（=）的点"},
			{operator: "!=", want: "窗口内出现不等于规则阈值 80%（!=）的点"},
		} {
			evidence := genericMetricEvidence()
			evidence.Metrics[0].Operator = tc.operator
			facts := buildMetricFacts(evidence)
			if !strings.Contains(facts[0].Statement, tc.want) {
				t.Fatalf("operator %s wording wrong: %q", tc.operator, facts[0].Statement)
			}
			if strings.Contains(facts[0].Statement, "超过规则阈值") || strings.Contains(facts[0].Statement, "低于规则阈值") {
				t.Fatalf("equality operator %s must not invent ordering: %q", tc.operator, facts[0].Statement)
			}
		}
	})
}

func TestMetricFactNoBreach(t *testing.T) {
	evidence := genericMetricEvidence()
	evidence.Metrics[0].BreachPoints = 0
	evidence.Metrics[0].BreachFirstAtLocal = ""
	evidence.Metrics[0].BreachDays = 0
	evidence.Metrics[0].BreachTopHours = ""
	facts := buildMetricFacts(evidence)
	if !strings.Contains(facts[0].Statement, "未超过规则阈值 80%") {
		t.Fatalf("no-breach wording wrong: %q", facts[0].Statement)
	}
	if strings.Contains(facts[0].Statement, "破限点") {
		t.Fatalf("no-breach fact must not claim breaches: %q", facts[0].Statement)
	}
}

func TestMetricFactWithoutThresholdFallsBackToStats(t *testing.T) {
	evidence := genericMetricEvidence()
	evidence.Metrics[0].Threshold = nil
	evidence.Metrics[0].Operator = ""
	facts := buildMetricFacts(evidence)
	if !strings.Contains(facts[0].Statement, "first=12.5%") || !strings.Contains(facts[0].Statement, "peak=96.4%") {
		t.Fatalf("stats fallback wrong: %q", facts[0].Statement)
	}
	if strings.Contains(facts[0].Statement, "规则阈值") {
		t.Fatalf("threshold-free fact must not invent comparison: %q", facts[0].Statement)
	}
}

func TestMetricFactSkipsEmptySeries(t *testing.T) {
	evidence := genericMetricEvidence()
	evidence.Metrics[0].Points = nil
	evidence.Metrics[0].First = nil
	evidence.Metrics[0].Peak = nil
	evidence.Metrics[0].Last = nil
	if facts := buildMetricFacts(evidence); len(facts) != 0 {
		t.Fatalf("empty metric series must not produce facts: %+v", facts)
	}

	evidence = genericMetricEvidence()
	evidence.Metrics[0].Points = nil
	if facts := buildMetricFacts(evidence); len(facts) != 1 {
		t.Fatalf("byte-capped metric statistics must still produce facts: %+v", facts)
	}
}

func TestFactBuilderDeterministic(t *testing.T) {
	// 验收 8.1.6：同一证据快照重复分析，平台事实必须一致。
	data := &chatContextData{Alert: evidenceTestAlert(), Evidence: genericMetricEvidence()}
	first := buildPlatformFacts(data)
	second := buildPlatformFacts(data)
	if len(first) != len(second) || len(first) == 0 {
		t.Fatalf("fact count unstable: %d vs %d", len(first), len(second))
	}
	for i := range first {
		if first[i] != second[i] {
			t.Fatalf("fact %d differs across runs: %+v vs %+v", i, first[i], second[i])
		}
	}
}

func TestBuildDiagnosisGenericScenario(t *testing.T) {
	// 非专项场景：有证据即产出平台事实 + undetermined 占位，无场景分类。
	genericAlert := evidenceTestAlert()
	genericAlert.Labels["metric_name"] = "network_vm_connections"
	data := &chatContextData{Alert: genericAlert, Evidence: genericMetricEvidence()}
	diagnosis := buildDiagnosis(data)
	if diagnosis == nil {
		t.Fatal("generic scenario with evidence must produce diagnosis")
	}
	if diagnosis.scenario != DiagnosisScenarioGeneric {
		t.Fatalf("unexpected scenario: %s", diagnosis.scenario)
	}
	if diagnosis.RootCause.Status != "undetermined" || diagnosis.RootCause.Code != "undetermined" {
		t.Fatalf("generic root cause must be undetermined: %+v", diagnosis.RootCause)
	}
	if len(diagnosis.Facts) == 0 {
		t.Fatal("platform facts missing")
	}
	hasAlertFact, hasMetricFact := false, false
	for _, fact := range diagnosis.Facts {
		if strings.Contains(fact.Statement, "告警「") {
			hasAlertFact = true
		}
		if strings.Contains(fact.Statement, "超过规则阈值") && fact.EvidenceID != "" {
			hasMetricFact = true
		}
	}
	if !hasAlertFact || !hasMetricFact {
		t.Fatalf("alert/metric facts incomplete: %+v", diagnosis.Facts)
	}
	if len(diagnosis.Hypotheses) != 0 {
		t.Fatalf("generic scenario must not invent hypotheses: %+v", diagnosis.Hypotheses)
	}
}

func TestBuildDiagnosisHostsatNoBreachKeepsScenarioAndMissingEvidence(t *testing.T) {
	evidence := genericMetricEvidence()
	evidence.Metrics[0].Peak = floatPtr(50)
	evidence.Metrics[0].BreachPoints = 0
	evidence.Metrics[0].BreachDays = 0
	evidence.Metrics[0].BreachTopHours = ""
	evidence.Metrics[0].BreachFirstAt = nil
	evidence.Metrics[0].BreachFirstAtLocal = ""
	data := &chatContextData{
		Alert:         evidenceTestAlert(),
		Evidence:      evidence,
		EvidenceItems: envelopesFromMetricEvidence(evidence, EvidencePurposeAlertMetric),
	}
	diagnosis := buildDiagnosis(data)
	if diagnosis == nil {
		t.Fatal("hostsat scenario must produce diagnosis even when saturation is not confirmed")
	}
	if diagnosis.scenario != DiagnosisScenarioHostSaturation {
		t.Fatalf("hostsat alert must not fall back to generic no-rule diagnosis: %+v", diagnosis.RootCause)
	}
	if diagnosis.RootCause.Code != "undetermined" {
		t.Fatalf("no high-watermark breach must not classify saturation: %+v", diagnosis.RootCause)
	}
	observation := false
	for _, fact := range diagnosis.Facts {
		if strings.Contains(fact.Statement, "未确认窗口内发生高水位饱和") {
			observation = true
		}
	}
	if !observation {
		t.Fatalf("neutral primary metric observation missing: %+v", diagnosis.Facts)
	}
	for _, missing := range []string{"resource_saturation", "process_metrics", "metric_periodicity", "recent_changes"} {
		found := false
		for _, item := range diagnosis.MissingEvidence {
			if item == missing {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing evidence %s not surfaced: %+v", missing, diagnosis.MissingEvidence)
		}
	}
}

func TestBuildDiagnosisNilWithoutEvidence(t *testing.T) {
	if d := buildDiagnosis(&chatContextData{}); d != nil {
		t.Fatalf("empty context must not produce diagnosis: %+v", d)
	}
	if d := buildDiagnosis(nil); d != nil {
		t.Fatalf("nil context must not produce diagnosis: %+v", d)
	}
}

func TestBuildDiagnosisPostgresScenarioUnchanged(t *testing.T) {
	data := &chatContextData{Alert: longTransactionTestAlert(), Postgres: &PostgresEvidenceResult{
		Status: EvidenceStatusOK, EvidenceID: "ev-pg-1",
		Sessions: []PostgresSession{{SessionID: 1, SessionStatus: "idle in transaction", TransactionExecutionTime: 900}},
	}}
	diagnosis := buildDiagnosis(data)
	if diagnosis == nil || diagnosis.scenario != DiagnosisScenarioPostgresLongTransaction {
		t.Fatalf("postgres scenario routing broken: %+v", diagnosis)
	}
	if diagnosis.RootCause.Code != "idle_in_transaction" {
		t.Fatalf("postgres classification broken: %+v", diagnosis.RootCause)
	}
}

func TestAlertFactsDeterministicShape(t *testing.T) {
	alert := evidenceTestAlert()
	alert.ID = "al-1"
	alert.FirstSeenAt = 1700000000
	alert.LastSeenAt = 1700003600
	alert.OccurrenceCount = 3
	facts := buildAlertFacts(alert, EvidenceLocation("Asia/Shanghai"), "")
	if len(facts) == 0 {
		t.Fatal("alert facts missing")
	}
	main := facts[0].Statement
	if !strings.Contains(main, "级别") || !strings.Contains(main, "首次发生") || !strings.Contains(main, "累计发生 3 次") {
		t.Fatalf("alert fact incomplete: %q", main)
	}
	// 未证据化（空 evidenceID）时 facts 不得伪造 evidence_id。
	for _, fact := range facts {
		if fact.EvidenceID != "" {
			t.Fatalf("alert fact must not fabricate evidence id: %+v", fact)
		}
	}
	// 批次 W1f：证据化后 facts 携带 evidence_id 与 /alert pointer。
	anchored := buildAlertFacts(alert, EvidenceLocation("Asia/Shanghai"), "ev-alert-1")
	for _, fact := range anchored {
		if fact.EvidenceID != "ev-alert-1" || fact.Pointer != "/alert" {
			t.Fatalf("evidenced alert fact must carry anchor: %+v", fact)
		}
	}
}

func TestSendMessageGenericScenarioInjectsFactsWithoutOverridingNarrative(t *testing.T) {
	genericAlert := evidenceTestAlert()
	genericAlert.Labels["metric_name"] = "network_vm_connections"
	svc, repo, _, _, _, _ := newChatTestServiceForAlert(t, genericAlert)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1"})

	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "CPU 为什么高",
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	diagnosis := result.Answer.Diagnosis
	if diagnosis == nil {
		t.Fatal("generic scenario must inject platform diagnosis facts")
	}
	if len(diagnosis.Facts) == 0 {
		t.Fatal("platform facts missing in generic scenario")
	}
	if diagnosis.RootCause.Status != "undetermined" {
		t.Fatalf("generic root cause must stay undetermined: %+v", diagnosis.RootCause)
	}
	// 模型叙述不被覆盖：summary 仍来自模型回答。
	if !strings.Contains(result.Answer.Summary, "CPU 持续升高") {
		t.Fatalf("model narrative must not be overridden in generic scenario: %q", result.Answer.Summary)
	}
	// 通用场景不强制 insufficient_context。
	if result.Answer.InsufficientContext {
		t.Fatal("generic scenario must not force insufficient context")
	}
	// 指标事实必须带证据 ID 和有效 pointer。
	foundMetricFact := false
	for _, fact := range diagnosis.Facts {
		if fact.EvidenceID != "" && strings.HasPrefix(fact.Pointer, "/metrics/") {
			foundMetricFact = true
		}
	}
	if !foundMetricFact {
		t.Fatalf("no metric fact with evidence pointer: %+v", diagnosis.Facts)
	}
}
