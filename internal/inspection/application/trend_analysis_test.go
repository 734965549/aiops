package application

import (
	"context"
	"math"
	"testing"

	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
)

type captureObsPort struct {
	lastMetric obsdomain.MetricQuery
	series     []obsdomain.MetricSeries
}

func (c *captureObsPort) QueryMetrics(_ context.Context, _ obsapp.Actor, q obsdomain.MetricQuery) (*obsapp.MetricQueryResult, error) {
	c.lastMetric = q
	return &obsapp.MetricQueryResult{Series: c.series, EvidenceID: "ev-trend"}, nil
}
func (c *captureObsPort) SearchLogs(context.Context, obsapp.Actor, obsdomain.LogQuery) (*obsapp.LogSearchResult, error) {
	return nil, nil
}
func (c *captureObsPort) QueryTraces(context.Context, obsapp.Actor, obsdomain.TraceQuery) (*obsapp.TraceQueryResult, error) {
	return nil, nil
}
func (c *captureObsPort) QueryTopology(context.Context, obsapp.Actor, obsdomain.TopologyQuery) (*obsapp.TopologyQueryResult, error) {
	return nil, nil
}

func risingSeries(n int) []obsdomain.MetricSeries {
	base := int64(1_700_000_000)
	points := make([]obsdomain.MetricPoint, 0, n)
	for i := 0; i < n; i++ {
		points = append(points, obsdomain.MetricPoint{TS: base + int64(i*3600), Value: 40 + float64(i)*1.8})
	}
	return []obsdomain.MetricSeries{{Metric: "cpu_util", Unit: "%", Points: points}}
}

func TestCollectEvidenceTrendCheckUsesSevenDayHourlyWindow(t *testing.T) {
	port := &captureObsPort{series: risingSeries(24)}
	analyzer := NewEvidenceAnalyzer(port)
	to := int64(1_700_100_000)
	ev, err := analyzer.CollectEvidence(context.Background(), Actor{UserID: "u"}, CheckEvidenceInput{
		Check: "metrics.cpu_trend", AccountID: "acc-1", Provider: "fake",
		Region: "r", Namespace: "SYS.ECS", Dimensions: map[string]string{"instance_id": "ecs-1"},
		DimensionTarget: "ecs-1", From: to - 3600, To: to,
	})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	q := port.lastMetric
	if q.To-q.From != trendWindowSeconds || q.Period != trendPeriodSeconds || !q.AllowLongWindow {
		t.Fatalf("trend query window/period wrong: %+v", q)
	}
	if q.Metric != "cpu_util" || q.Dimensions["instance_id"] != "ecs-1" {
		t.Fatalf("trend query identity wrong: %+v", q)
	}
	if ev.Stats == nil || ev.Stats.PointCount != 24 || len(ev.Series) != 24 {
		t.Fatalf("stats/series missing: stats=%+v series=%d", ev.Stats, len(ev.Series))
	}
	if ev.Threshold != 70 || ev.Operator != ">" || ev.Unit != "%" {
		t.Fatalf("threshold/unit wrong: %+v", ev)
	}
	if !ev.Stats.SustainedRise || ev.Stats.Trend != "rising" {
		t.Fatalf("expected sustained rise: %+v", ev.Stats)
	}
}

func TestAnalyzeMetricTrendProducesStructuredFinding(t *testing.T) {
	port := &captureObsPort{series: risingSeries(24)}
	analyzer := NewEvidenceAnalyzer(port)
	to := int64(1_700_100_000)
	ev, err := analyzer.CollectEvidence(context.Background(), Actor{UserID: "u"}, CheckEvidenceInput{
		Check: "metrics.cpu_trend", AccountID: "acc-1", Provider: "fake",
		Namespace: "SYS.ECS", Dimensions: map[string]string{"instance_id": "ecs-1"},
		DimensionTarget: "ecs-1", From: to - 3600, To: to,
	})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	out, err := analyzer.Analyze(context.Background(), []string{"metrics.cpu_trend"}, []EvidenceSummary{*ev})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if len(out.Results) != 1 {
		t.Fatalf("expected 1 trend finding, got %d", len(out.Results))
	}
	res := out.Results[0]
	if res.Category != "metrics.cpu_trend" || res.RiskLevel == "low" || res.Summary == "" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if len(res.Recommendations) != 1 {
		t.Fatalf("expected structured recommendation, got %+v", res.Recommendations)
	}
	rec := res.Recommendations[0]
	if len(rec.Steps) == 0 || rec.Impact == "" || rec.Verification == "" || rec.Rollback == "" || rec.ExpectedEffect == "" {
		t.Fatalf("structured solution fields missing: %+v", rec)
	}
	if !rec.CanCreateExecution {
		t.Fatal("trend recommendation should allow read-only diagnostic execution")
	}
	if res.RiskLevel == "high" {
		// high 发现建议转执行时降级 medium，保持平台执行安全不变量。
		if rec.RiskLevel != "medium" {
			t.Fatalf("expected rec risk downgrade to medium, got %s", rec.RiskLevel)
		}
	}
}

func TestAnalyzeMetricTrendIgnoresFlatSeries(t *testing.T) {
	base := int64(1_700_000_000)
	series := []obsdomain.MetricSeries{{Metric: "cpu_util", Unit: "%", Points: []obsdomain.MetricPoint{}}}
	for i := 0; i < 48; i++ {
		series[0].Points = append(series[0].Points, obsdomain.MetricPoint{TS: base + int64(i*3600), Value: 30 + math.Mod(float64(i), 2)})
	}
	port := &captureObsPort{series: series}
	analyzer := NewEvidenceAnalyzer(port)
	ev, err := analyzer.CollectEvidence(context.Background(), Actor{UserID: "u"}, CheckEvidenceInput{
		Check: "metrics.memory_trend", AccountID: "acc-1", Provider: "fake",
		Namespace: "SYS.ECS", Dimensions: map[string]string{"instance_id": "ecs-1"},
		From: base, To: base + 48*3600,
	})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	out, err := analyzer.Analyze(context.Background(), []string{"metrics.memory_trend"}, []EvidenceSummary{*ev})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if len(out.Results) != 0 {
		t.Fatalf("flat series must not produce finding, got %+v", out.Results)
	}
}

func TestParseAIAnalysisOutputStructuredSolution(t *testing.T) {
	checks := []string{"metrics.cpu"}
	evidence := []EvidenceSummary{{Check: "metrics.cpu", Type: "metrics", EvidenceID: "ev-cpu", Service: "svc", MaxValue: 90}}
	raw := `{"findings":[{"category":"metrics.cpu","risk_level":"high","summary":"cpu","detail":"d","affected_services":["svc"],"evidence_refs":["ev-cpu"],"confidence":0.9,"uncertainty":"u","recommendations":[{"title":"t","reason":"r","suggested_action":"a","steps":["step-a"],"impact":"imp","verification":"ver","rollback":"rb","expected_effect":"eff"}]}]}`
	results, err := parseAIAnalysisOutput(raw, checks, evidence)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	rec := results[0].Recommendations[0]
	if len(rec.Steps) != 1 || rec.Steps[0] != "step-a" || rec.Impact != "imp" || rec.Rollback != "rb" {
		t.Fatalf("model structured fields not preserved: %+v", rec)
	}

	// 模型省略结构化字段时以平台模板兜底。
	rawMinimal := `{"findings":[{"category":"metrics.cpu","risk_level":"high","summary":"cpu","detail":"d","affected_services":["svc"],"evidence_refs":["ev-cpu"],"confidence":0.9,"uncertainty":"u","recommendations":[{"title":"t","reason":"r","suggested_action":"a"}]}]}`
	results, err = parseAIAnalysisOutput(rawMinimal, checks, evidence)
	if err != nil {
		t.Fatalf("parse minimal: %v", err)
	}
	rec = results[0].Recommendations[0]
	if len(rec.Steps) == 0 || rec.Impact == "" || rec.Verification == "" || rec.Rollback == "" || rec.ExpectedEffect == "" {
		t.Fatalf("template fallback missing: %+v", rec)
	}
}
