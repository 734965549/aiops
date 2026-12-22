package hostsat

import (
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

func TestDeriveFactsCompanionsAreDedupedAndCappedToMeasurements(t *testing.T) {
	companion := &evidence.MetricEvidenceResult{
		Status: evidence.EvidenceStatusOK,
		Metrics: []evidence.MetricEvidence{
			{Metric: "mem_usedPercent", Unit: "%", Peak: float64p(82), Last: float64p(79), PeakAtLocal: "2026-12-15 02:10", EvidenceID: "ev-mem"},
			{Metric: "network_vm_bandwidth_in", Unit: "Byte/s", Peak: float64p(1024), Last: float64p(512), EvidenceID: "ev-net"},
		},
	}
	// 聚合 payload 会被序列级信封重复引用；事实必须按序列去重。
	items := []engine.Evidence{
		{EvidenceID: "ev-mem", Type: "metrics", Purpose: "resource_saturation", Status: "ok", Payload: companion},
		{EvidenceID: "ev-net", Type: "metrics", Purpose: "resource_saturation", Status: "ok", Payload: companion},
	}
	facts := New().DeriveFacts(items)
	counts := map[string]int{}
	for _, fact := range facts {
		if fact.Kind == "companion_load" {
			counts[fact.Statement]++
		}
	}
	if len(counts) != 2 {
		t.Fatalf("companion facts must be deduped by series: %+v", facts)
	}
	joined := ""
	for statement := range counts {
		joined += statement + "\n"
	}
	if !strings.Contains(joined, "mem_usedPercent 峰值 82%") || !strings.Contains(joined, "参考水位高位") {
		t.Fatalf("percent companion must carry measured peak and reference level: %s", joined)
	}
	if !strings.Contains(joined, "network_vm_bandwidth_in 峰值 1024 Byte/s") {
		t.Fatalf("network companion must carry measured peak without invented threshold: %s", joined)
	}
}

func TestDeriveFactsKeepsMultipleSeriesSharingOneQueryEvidenceID(t *testing.T) {
	// CES 一次 disk_usedPercent 查询可按 mount_point 返回多条序列，但快照语义是整个
	// 查询共享一个 evidence_id；事实层不得把后续挂载点误判为重复信封而丢弃。
	peakRoot, peakData := 91.0, 87.0
	threshold := 80.0
	result := &evidence.MetricEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-disk-query",
		Metrics: []evidence.MetricEvidence{
			{Metric: "disk_usedPercent", Unit: "%", Threshold: &threshold, Operator: ">", Peak: &peakRoot, EvidenceID: "ev-disk-query", Labels: map[string]string{"mount_point": "/"}},
			{Metric: "disk_usedPercent", Unit: "%", Threshold: &threshold, Operator: ">", Peak: &peakData, EvidenceID: "ev-disk-query", Labels: map[string]string{"mount_point": "/data"}},
		},
	}
	facts := New().DeriveFacts([]engine.Evidence{{EvidenceID: "ev-disk-query", Type: "metrics", Purpose: "alert_metric", Status: "ok", Payload: result}})
	breachCount := 0
	for _, fact := range facts {
		if fact.Kind == "saturation_breach" {
			breachCount++
		}
	}
	if breachCount != 2 {
		t.Fatalf("two mount_point series must produce two breach facts, got %+v", facts)
	}
}

func TestDeriveFactsPeriodicityAndProcessFacts(t *testing.T) {
	periodicity := &evidence.MetricEvidenceResult{
		Status: evidence.EvidenceStatusOK,
		Metrics: []evidence.MetricEvidence{{
			Metric: "mem_usedPercent", Unit: "%", Threshold: float64p(80), Peak: float64p(91),
			BreachPoints: 18, BreachDays: 5, BreachTopHours: "02:00-02:59=10(55.6%)", EvidenceID: "ev-period",
		}},
	}
	processes := &evidence.MetricEvidenceResult{
		Status: evidence.EvidenceStatusOK,
		Metrics: []evidence.MetricEvidence{
			{Metric: "proc_ab12_cpu", Unit: "%", Peak: float64p(73), EvidenceID: "ev-proc-cpu", Labels: map[string]string{"ai_process_key": "java"}},
			{Metric: "proc_ab12_mem", Unit: "%", Peak: float64p(41), EvidenceID: "ev-proc-mem", Labels: map[string]string{"ai_process_key": "java"}},
		},
	}
	facts := New().DeriveFacts([]engine.Evidence{
		{EvidenceID: "ev-period", Type: "metrics", Purpose: "metric_periodicity", Status: "ok", Payload: periodicity},
		{EvidenceID: "ev-proc-cpu", Type: "metrics", Purpose: "process_metrics", Status: "ok", Payload: processes},
		{EvidenceID: "ev-proc-mem", Type: "metrics", Purpose: "process_metrics", Status: "ok", Payload: processes},
	})
	var periodicityFact, processFact *engine.Fact
	periodicityPatterns := 0
	for i := range facts {
		switch facts[i].Kind {
		case "metric_periodicity_profile":
			periodicityFact = &facts[i]
		case "process_load":
			processFact = &facts[i]
		case "saturation_pattern":
			periodicityPatterns++
		}
	}
	if periodicityFact == nil || !strings.Contains(periodicityFact.Statement, "跨 5 个自然日") ||
		!strings.Contains(periodicityFact.Statement, "02:00-02:59") {
		t.Fatalf("periodicity fact missing recurrence detail: %+v", facts)
	}
	if periodicityPatterns != 0 {
		t.Fatalf("periodicity evidence must not be restated as alert-window saturation pattern: %+v", facts)
	}
	if processFact == nil || !strings.Contains(processFact.Statement, "进程 java 峰值 CPU 73%，内存 41%") {
		t.Fatalf("process cpu/mem series must merge into one fact: %+v", facts)
	}
	if len(processFact.EvidenceIDs) != 2 {
		t.Fatalf("process fact must cite cpu+mem evidence: %+v", processFact.EvidenceIDs)
	}
}

func TestClassifyIgnoresCompanionAndPeriodicityEvidence(t *testing.T) {
	fixture := cpuFixture()
	fixture.Metrics[0].Metric = "mem_usedPercent"
	items := []engine.Evidence{
		{EvidenceID: "ev-companion", Type: "metrics", Purpose: "resource_saturation", Status: "ok", Payload: fixture},
		{EvidenceID: "ev-period", Type: "metrics", Purpose: "metric_periodicity", Status: "ok", Payload: fixture},
	}
	if rc := New().Classify(nil, items); rc != nil {
		t.Fatalf("companion/periodicity must not classify host saturation: %+v", rc)
	}
}

func TestProcessFactOrderingFollowsAlertAspect(t *testing.T) {
	threshold := 80.0
	peak := 91.0
	primary := &evidence.MetricEvidenceResult{
		Status: evidence.EvidenceStatusOK,
		Metrics: []evidence.MetricEvidence{{
			Metric: "mem_usedPercent", Unit: "%", Threshold: &threshold, Operator: ">", Peak: &peak,
		}},
	}
	processes := &evidence.MetricEvidenceResult{
		Status: evidence.EvidenceStatusOK,
		Metrics: []evidence.MetricEvidence{
			{Metric: "proc_aa_cpu", Unit: "%", Peak: float64p(95), EvidenceID: "ev-a-cpu", Labels: map[string]string{"ai_process_key": "cpu-heavy"}},
			{Metric: "proc_aa_mem", Unit: "%", Peak: float64p(10), EvidenceID: "ev-a-mem", Labels: map[string]string{"ai_process_key": "cpu-heavy"}},
			{Metric: "proc_bb_cpu", Unit: "%", Peak: float64p(5), EvidenceID: "ev-b-cpu", Labels: map[string]string{"ai_process_key": "mem-heavy"}},
			{Metric: "proc_bb_mem", Unit: "%", Peak: float64p(88), EvidenceID: "ev-b-mem", Labels: map[string]string{"ai_process_key": "mem-heavy"}},
		},
	}
	facts := New().DeriveFacts([]engine.Evidence{
		{Type: "metrics", Purpose: "alert_metric", Status: "ok", Payload: primary},
		{Type: "metrics", Purpose: "process_metrics", Status: "ok", Payload: processes},
	})
	processFacts := []engine.Fact{}
	for _, fact := range facts {
		if fact.Kind == "process_load" {
			processFacts = append(processFacts, fact)
		}
	}
	if len(processFacts) != 2 || !strings.Contains(processFacts[0].Statement, "mem-heavy") {
		t.Fatalf("memory alert must rank memory process measurement first: %+v", processFacts)
	}
}

func TestRecommendationsUseProcessAndPeriodicityFacts(t *testing.T) {
	facts := []engine.Fact{
		{Kind: "saturation_pattern", Statement: "指标 mem_usedPercent 越限模式为持续型：累计越限 3600 秒"},
		{Kind: "process_load", Statement: "进程 java 峰值 CPU 73%，内存 41%"},
		{Kind: "metric_periodicity_profile", Statement: "14 天逐小时画像中 mem_usedPercent 越限 18 个聚合点；跨 5 个自然日反复出现；越限集中时段 02:00-02:59=10(55.6%)"},
	}
	items := New().Recommendations(facts, &engine.RootCause{Code: "memory_saturation"}, nil)
	joined := ""
	for _, item := range items {
		joined += item.Text + "\n"
	}
	if !strings.Contains(joined, "进程 java 峰值 CPU 73%，内存 41%") {
		t.Fatalf("process evidence must narrow the first recommendation: %s", joined)
	}
	if !strings.Contains(joined, "集中时段") || !strings.Contains(joined, "备份、批处理") {
		t.Fatalf("periodicity evidence must produce schedule-correlation recommendation: %s", joined)
	}
}
