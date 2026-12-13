package application

import (
	"context"
	"testing"
)

// 周期画像长窗采集链路测试（P1-6 L10）。

func TestMetricPeriodicityCollectsLongWindow(t *testing.T) {
	svc, _ := newDiagnosticToolTestService(t)
	collector := &fakeEvidenceCollector{result: &MetricEvidenceResult{
		Status: EvidenceStatusOK, WindowStart: 1000, WindowEnd: 2000,
		Metrics: []MetricEvidence{{Metric: "oldest_transaction_duration", Points: [][2]float64{{1000, 5}, {2000, 9}}}},
	}}
	svc.evidence = collector
	svc.SetEvidenceSnapshots(&fakeEvidenceSnapshotStore{}, 0)
	data := &chatContextData{
		Alert: longTransactionTestAlert(),
		Evidence: &MetricEvidenceResult{
			Status: EvidenceStatusOK, WindowStart: 1000, WindowEnd: 2000,
		},
	}
	var observations []ChatObservation
	svc.appendMetricPeriodicityEvidence(context.Background(), "user-1", data.Alert, data, func(obs ChatObservation) {
		observations = append(observations, obs)
	})
	if collector.calls != 1 {
		t.Fatalf("periodicity query must execute once, got %d", collector.calls)
	}
	q := collector.got
	if q.Metric != "oldest_transaction_duration" {
		t.Fatalf("must query the alert metric: %+v", q)
	}
	if q.To-q.From != metricPeriodicityWindowSeconds {
		t.Fatalf("window must be 14 days: from=%d to=%d", q.From, q.To)
	}
	if q.Period != metricPeriodicityPeriodSeconds {
		t.Fatalf("period must be hourly: %d", q.Period)
	}
	if q.To != 2000 {
		t.Fatalf("window must anchor at primary evidence window end: %+v", q)
	}
	// 观测与信封均携带 purpose 标注。
	if len(observations) != 1 {
		t.Fatalf("observation missing: %+v", observations)
	}
	if purpose, _ := observations[0].Data["purpose"].(string); purpose != EvidencePurposeMetricPeriodicity {
		t.Fatalf("observation must carry periodicity purpose: %+v", observations[0].Data)
	}
	found := false
	for _, env := range data.EvidenceItems {
		if env.Type == "metrics" && env.Purpose == EvidencePurposeMetricPeriodicity {
			found = true
		}
	}
	if !found {
		t.Fatalf("periodicity envelope missing")
	}
}

func TestMetricPeriodicitySkippedWhenPrimaryFailed(t *testing.T) {
	svc, _ := newDiagnosticToolTestService(t)
	collector := &fakeEvidenceCollector{result: &MetricEvidenceResult{Status: EvidenceStatusOK}}
	svc.evidence = collector
	// 主指标失败：长窗查询注定同样失败，不浪费链预算。
	data := &chatContextData{
		Alert:    longTransactionTestAlert(),
		Evidence: &MetricEvidenceResult{Status: EvidenceStatusError, Reason: "boom"},
	}
	svc.appendMetricPeriodicityEvidence(context.Background(), "user-1", data.Alert, data, nil)
	if collector.calls != 0 {
		t.Fatalf("failed primary must skip periodicity query")
	}
	// 无证据：同样跳过。
	data = &chatContextData{Alert: longTransactionTestAlert()}
	svc.appendMetricPeriodicityEvidence(context.Background(), "user-1", data.Alert, data, nil)
	if collector.calls != 0 {
		t.Fatalf("missing primary must skip periodicity query")
	}
}

func TestMetricPeriodicityScenarioDeclaration(t *testing.T) {
	// PG 长事务告警声明周期画像。
	if !scenarioDeclaresMetricPeriodicity(longTransactionTestAlert()) {
		t.Fatalf("pglongtx must declare metric_periodicity")
	}
	// generic 告警（无场景标签）也声明。
	alert := evidenceTestAlert()
	alert.Labels = map[string]string{"account_id": "acc-1", "region": "cn-north-4"}
	if !scenarioDeclaresMetricPeriodicity(alert) {
		t.Fatalf("generic must declare metric_periodicity")
	}
	if scenarioDeclaresMetricPeriodicity(nil) {
		t.Fatalf("nil alert must not declare")
	}
}

// 覆盖度：metric_periodicity 条目按信封 purpose 检测。
func TestCoverageV2MetricPeriodicityItem(t *testing.T) {
	coverage := evaluatePostgresLongTransactionProfile(gapTestData(&PostgresEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-pg", ResourceID: "res-1"}))
	item := gapItems(coverage)["metric_periodicity"]
	if item.Status != EvidenceCoverageOptional || item.GapTool != "metrics.query" {
		t.Fatalf("metric_periodicity without envelope: %+v", item)
	}
	data := gapTestData(&PostgresEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-pg", ResourceID: "res-1"})
	appendEvidenceEnvelope(data, EvidenceEnvelope{
		EvidenceID: "ev-mp", Type: "metrics", Purpose: EvidencePurposeMetricPeriodicity, Status: EvidenceStatusOK,
		Payload: &MetricEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-mp"},
	})
	coverage = evaluatePostgresLongTransactionProfile(data)
	item = gapItems(coverage)["metric_periodicity"]
	if item.Status != EvidenceCoverageOK || item.GapTool != "" || item.EvidenceID != "ev-mp" {
		t.Fatalf("metric_periodicity with ok envelope: %+v", item)
	}
	// 无 purpose 的 metrics 信封不得误判为周期画像。
	data = gapTestData(&PostgresEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-pg", ResourceID: "res-1"})
	appendEvidenceEnvelope(data, EvidenceEnvelope{
		EvidenceID: "ev-am", Type: "metrics", Purpose: EvidencePurposeAlertMetric, Status: EvidenceStatusOK,
	})
	coverage = evaluatePostgresLongTransactionProfile(data)
	item = gapItems(coverage)["metric_periodicity"]
	if item.Status != EvidenceCoverageOptional {
		t.Fatalf("alert metric envelope must not satisfy periodicity: %+v", item)
	}
}
