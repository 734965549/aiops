package hostsat

import (
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

func float64p(v float64) *float64 { return &v }

func cpuFixture() *evidence.MetricEvidenceResult {
	return &evidence.MetricEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-metric-1",
		Metrics: []evidence.MetricEvidence{{
			Namespace: "SYS.ECS", Metric: "cpu_util", Unit: "%",
			Threshold: float64p(90), Operator: ">", Peak: float64p(97.5), Last: float64p(94),
			PeakAtLocal:  "2026-12-03 14:20:00",
			BreachPoints: 12, BreachDurationSeconds: 3600, LongestBreachSeconds: 3600,
			BreachEpisodes: 1, BreachDays: 1,
		}},
	}
}

func TestMatchECSCpuAlert(t *testing.T) {
	score := New().Match(engine.DiagnosisSubject{MetricCode: "SYS.ECS/cpu_util"})
	if score != matchBaseScore {
		t.Fatalf("ecs cpu alert must match: %d", score)
	}
	if New().Match(engine.DiagnosisSubject{MetricCode: "SYS.RDS/oldest_transaction_duration"}) != 0 {
		t.Fatal("rds alert must not match hostsat")
	}
	if New().Match(engine.DiagnosisSubject{MetricCode: "SYS.ECS/network_in"}) != 0 {
		t.Fatal("non-saturation ecs metric must not match")
	}
	// labels 兜底匹配路径；真实 KVM/QingTian 内存/磁盘告警通常来自 AGT.ECS agent 指标。
	for _, metric := range []string{"mem_util", "mem_usedPercent", "disk_usedPercent", "cpu_usage"} {
		if New().Match(engine.DiagnosisSubject{Labels: map[string]string{
			"ces_namespace": "AGT.ECS", "metric_name": metric,
		}}) != matchBaseScore {
			t.Fatalf("agent metric %s must match hostsat", metric)
		}
	}
	if New().Match(engine.DiagnosisSubject{Labels: map[string]string{
		"ces_namespace": "SYS.ECS", "ces_metric_name": "cpu_util",
	}}) != matchBaseScore {
		t.Fatal("legacy ces_metric_name label must match hostsat")
	}
}

func TestDeriveFactsBreachAndPattern(t *testing.T) {
	facts := New().DeriveFacts([]engine.Evidence{{
		EvidenceID: "ev-metric-1", Type: "metrics", Status: "ok", Payload: cpuFixture(),
	}})
	var breach, pattern *engine.Fact
	for i := range facts {
		switch facts[i].Kind {
		case "saturation_breach":
			breach = &facts[i]
		case "saturation_pattern":
			pattern = &facts[i]
		}
	}
	if breach == nil {
		t.Fatalf("breach fact missing: %+v", facts)
	}
	if !strings.Contains(breach.Statement, "97.5%") || !strings.Contains(breach.Statement, "90%") {
		t.Fatalf("breach fact must carry magnitudes: %s", breach.Statement)
	}
	if !strings.Contains(breach.Statement, "2026-12-03 14:20:00") {
		t.Fatalf("peak time must appear: %s", breach.Statement)
	}
	if pattern == nil || !strings.Contains(pattern.Statement, "持续型") {
		t.Fatalf("single-episode full-window breach must be sustained: %+v", pattern)
	}
	if !strings.Contains(pattern.Statement, "3600") {
		t.Fatalf("duration must appear: %s", pattern.Statement)
	}
}

func TestDeriveFactsEpisodicPattern(t *testing.T) {
	fixture := cpuFixture()
	fixture.Metrics[0].BreachEpisodes = 5
	fixture.Metrics[0].LongestBreachSeconds = 600
	fixture.Metrics[0].BreachDurationSeconds = 2400
	fixture.Metrics[0].BreachDays = 3
	fixture.Metrics[0].BreachTopHours = "02时(5次)"
	facts := New().DeriveFacts([]engine.Evidence{{
		EvidenceID: "ev-metric-1", Type: "metrics", Status: "ok", Payload: fixture,
	}})
	var pattern *engine.Fact
	for i := range facts {
		if facts[i].Kind == "saturation_pattern" {
			pattern = &facts[i]
		}
	}
	if pattern == nil || !strings.Contains(pattern.Statement, "阵发型") {
		t.Fatalf("multi-episode must be episodic: %+v", pattern)
	}
	if !strings.Contains(pattern.Statement, "5 个越限片段") || !strings.Contains(pattern.Statement, "跨 3 个自然日") {
		t.Fatalf("episodes and days must appear: %s", pattern.Statement)
	}
}

func TestClassifyCpuSaturationDriverUndetermined(t *testing.T) {
	rc := New().Classify(nil, []engine.Evidence{{
		EvidenceID: "ev-metric-1", Type: "metrics", Status: "ok", Payload: cpuFixture(),
	}})
	if rc == nil || rc.Code != "cpu_saturation" || rc.Confidence != "high" {
		t.Fatalf("cpu saturation must classify confirmed: %+v", rc)
	}
	if !strings.Contains(rc.Summary, "负载驱动因") || !strings.Contains(rc.Summary, "未定") {
		t.Fatalf("driver must stay undetermined: %s", rc.Summary)
	}
	if strings.Contains(rc.Summary, "进程") == false {
		t.Fatalf("process-level evidence hint missing: %s", rc.Summary)
	}
}

func TestClassifyFallsBackToEnvelopeEvidenceID(t *testing.T) {
	fixture := cpuFixture()
	fixture.EvidenceID = ""
	fixture.Metrics[0].EvidenceID = ""
	rc := New().Classify(nil, []engine.Evidence{{
		EvidenceID: "ev-envelope", Type: "metrics", Status: "ok", Payload: fixture,
	}})
	if rc == nil || len(rc.EvidenceIDs) != 1 || rc.EvidenceIDs[0] != "ev-envelope" {
		t.Fatalf("classification must retain envelope evidence anchor: %+v", rc)
	}
}

func TestClassifyMemoryAndDisk(t *testing.T) {
	for metric, want := range map[string]string{"mem_util": "memory_saturation", "disk_util": "disk_saturation"} {
		fixture := cpuFixture()
		fixture.Metrics[0].Metric = metric
		rc := New().Classify(nil, []engine.Evidence{{
			EvidenceID: "ev-metric-1", Type: "metrics", Status: "ok", Payload: fixture,
		}})
		if rc == nil || rc.Code != want {
			t.Fatalf("%s must classify %s: %+v", metric, want, rc)
		}
	}
}

func TestClassifyNilWithoutBreach(t *testing.T) {
	fixture := cpuFixture()
	fixture.Metrics[0].Peak = float64p(50)
	if rc := New().Classify(nil, []engine.Evidence{{
		EvidenceID: "ev-metric-1", Type: "metrics", Status: "ok", Payload: fixture,
	}}); rc != nil {
		t.Fatalf("no breach must not classify: %+v", rc)
	}
}

func TestClassifyRejectsLowUtilizationRuleDirection(t *testing.T) {
	fixture := cpuFixture()
	fixture.Metrics[0].Operator = "<"
	fixture.Metrics[0].Peak = float64p(97.5)
	items := []engine.Evidence{{EvidenceID: "ev-metric-1", Type: "metrics", Status: "ok", Payload: fixture}}
	if rc := New().Classify(nil, items); rc != nil {
		t.Fatalf("low-utilization rule direction must not classify saturation: %+v", rc)
	}
	observation := false
	for _, fact := range New().DeriveFacts(items) {
		if fact.Kind == "saturation_breach" || fact.Kind == "saturation_pattern" {
			t.Fatalf("low-utilization rule direction must not produce saturation fact %s: %+v", fact.Kind, fact)
		}
		if fact.Kind == "saturation_metric_observation" {
			observation = true
			if !strings.Contains(fact.Statement, "未确认窗口内发生高水位饱和") {
				t.Fatalf("neutral observation must not imply high-watermark saturation: %q", fact.Statement)
			}
		}
	}
	if !observation {
		t.Fatal("low-utilization rule must still retain a neutral metric observation fact")
	}
}

func TestClassifyAcceptsEqualPeakForGreaterOrEqualRule(t *testing.T) {
	fixture := cpuFixture()
	fixture.Metrics[0].Operator = ">="
	fixture.Metrics[0].Peak = float64p(90)
	rc := New().Classify(nil, []engine.Evidence{{
		EvidenceID: "ev-metric-1", Type: "metrics", Status: "ok", Payload: fixture,
	}})
	if rc == nil {
		t.Fatal("equal peak must classify when rule operator is >=")
	}
	if !strings.Contains(rc.Summary, "达到或超过阈值") {
		t.Fatalf(">= summary must not claim strict exceed: %s", rc.Summary)
	}
}

func TestClassifyWithoutBreachStatisticsKeepsPatternUnknown(t *testing.T) {
	fixture := cpuFixture()
	fixture.Metrics[0].BreachPoints = 0
	fixture.Metrics[0].BreachDurationSeconds = 0
	fixture.Metrics[0].LongestBreachSeconds = 0
	fixture.Metrics[0].BreachEpisodes = 0
	rc := New().Classify(nil, []engine.Evidence{{
		EvidenceID: "ev-metric-1", Type: "metrics", Status: "ok", Payload: fixture,
	}})
	if rc == nil {
		t.Fatal("threshold breach must still classify when only pattern statistics are absent")
	}
	if !strings.Contains(rc.Summary, "模式未知") {
		t.Fatalf("missing breach statistics must not be invented as a pattern: %s", rc.Summary)
	}
	if strings.Contains(rc.Summary, "持续型") || strings.Contains(rc.Summary, "阵发型") {
		t.Fatalf("missing breach statistics must not claim sustained/episodic pattern: %s", rc.Summary)
	}
}

func TestRecommendationsUnknownPatternDoesNotClaimEpisodic(t *testing.T) {
	items := New().Recommendations(nil, &engine.RootCause{Code: "cpu_saturation"}, nil)
	joined := ""
	for _, item := range items {
		joined += item.Text + "\n"
	}
	if strings.Contains(joined, "负载为阵发型") {
		t.Fatalf("unknown pattern must not be mislabeled episodic: %s", joined)
	}
	if !strings.Contains(joined, "持续模式证据不足") {
		t.Fatalf("unknown pattern must ask for pattern evidence: %s", joined)
	}
}

func TestRecommendationsSustainedVsEpisodic(t *testing.T) {
	sustainedFacts := []engine.Fact{{Kind: "saturation_pattern", Statement: "指标 cpu_util 越限模式为持续型：累计越限 3600 秒"}}
	items := New().Recommendations(sustainedFacts, &engine.RootCause{Code: "cpu_saturation"}, nil)
	joined := ""
	for _, item := range items {
		joined += item.Text + "\n"
	}
	if !strings.Contains(joined, "升配/扩容") {
		t.Fatalf("sustained cpu must mention capacity evaluation: %s", joined)
	}
	if !strings.Contains(joined, "待人工确认") {
		t.Fatalf("must require manual confirmation: %s", joined)
	}
	episodicFacts := []engine.Fact{{Kind: "saturation_pattern", Statement: "指标 cpu_util 越限模式为阵发型：累计越限 2400 秒"}}
	items2 := New().Recommendations(episodicFacts, &engine.RootCause{Code: "cpu_saturation"}, nil)
	joined2 := ""
	for _, item := range items2 {
		joined2 += item.Text + "\n"
	}
	if !strings.Contains(joined2, "阵发型") || strings.Contains(joined2, "升配/扩容；变更只生成") {
		t.Fatalf("episodic must defer capacity: %s", joined2)
	}
	if strings.Contains(joined2, "重启") {
		t.Fatalf("must never suggest restart: %s", joined2)
	}
}

func TestPromptAppendixSafetyWording(t *testing.T) {
	appendix := New().PromptAppendix()
	if !strings.Contains(appendix, "饱和是状态不是根因") {
		t.Fatalf("appendix must carry core constraint: %s", appendix)
	}
	if !strings.Contains(appendix, "不得建议重启") {
		t.Fatalf("appendix must forbid restart: %s", appendix)
	}
}
