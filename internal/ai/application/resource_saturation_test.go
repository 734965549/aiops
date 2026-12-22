package application

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/internal/ai/toolgateway"
)

type resourceSaturationTestCollector struct {
	mu      sync.Mutex
	queries []MetricEvidenceQuery
	points  int
	empty   bool
}

func (f *resourceSaturationTestCollector) Collect(_ context.Context, userID string, q MetricEvidenceQuery) (*MetricEvidenceResult, error) {
	f.mu.Lock()
	f.queries = append(f.queries, q)
	f.mu.Unlock()
	evidenceID := "ev-" + strings.ReplaceAll(q.Metric, "_", "-")
	pointCount := f.points
	if pointCount <= 0 {
		pointCount = 2
	}
	points := make([][2]float64, 0, pointCount)
	for i := 0; i < pointCount; i++ {
		points = append(points, [2]float64{float64(q.From + int64(i)), float64(10 + i)})
	}
	if f.empty {
		points = nil
	}
	item := MetricEvidence{
		Namespace: q.Namespace, Metric: q.Metric, Unit: "Percent", EvidenceID: evidenceID, Points: points,
	}
	if len(points) > 0 {
		first, last := points[0][1], points[len(points)-1][1]
		peak := points[0][1]
		for _, point := range points[1:] {
			if point[1] > peak {
				peak = point[1]
			}
		}
		item.First, item.Peak, item.Last = &first, &peak, &last
	}
	return &MetricEvidenceResult{
		Status:  EvidenceStatusOK,
		Metrics: []MetricEvidence{item},
	}, nil
}

func (f *resourceSaturationTestCollector) collectedMetrics() map[string]bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]bool{}
	for _, q := range f.queries {
		out[q.Metric] = true
	}
	return out
}

type resourceSaturationTestStore struct {
	mu    sync.Mutex
	calls int
}

func (f *resourceSaturationTestStore) Save(_ context.Context, _ MetricEvidenceQuery, _ *MetricEvidenceResult) error {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	return nil
}

func (f *resourceSaturationTestStore) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func TestDerivePostgresResourceSaturationQueries(t *testing.T) {
	queries, skip := deriveResourceSaturationQueries(longTransactionTestAlert(), postgresResourceSaturationMetrics)
	specs := postgresResourceSaturationMetrics
	if skip != "" {
		t.Fatalf("unexpected skip: %s", skip)
	}
	if len(queries) != 4 || len(specs) != 4 {
		t.Fatalf("expected cpu/memory/connections/io queries, got %d", len(queries))
	}
	want := []string{"rds001_cpu_util", "rds002_mem_util", "rds083_conn_usage", "disk_io_usage"}
	for i, metric := range want {
		q := queries[i]
		if q.Metric != metric || specs[i].Metric != metric {
			t.Fatalf("query %d metric = %q, want %q", i, q.Metric, metric)
		}
		if q.Threshold != nil || q.Operator != "" {
			t.Fatalf("resource query must not inherit alert threshold: %+v", q)
		}
		if q.Namespace != "SYS.RDS" || q.Dimensions["rds_cluster_id"] == "" || q.AccountID != "acc-1" {
			t.Fatalf("resource query did not reuse RDS identity/window: %+v", q)
		}
	}
}

func TestCollectPostgresResourceSaturationAggregatesSuccessfulSeries(t *testing.T) {
	collector := &resourceSaturationTestCollector{}
	store := &resourceSaturationTestStore{}
	observations, aggregate := collectResourceSaturation(context.Background(), collector, store, "u-1", longTransactionTestAlert(), postgresResourceSaturationMetrics, evidenceSnapshotOptions{})
	if len(observations) != 4 || aggregate == nil || len(aggregate.Metrics) != 4 {
		t.Fatalf("unexpected collection result: observations=%d aggregate=%+v", len(observations), aggregate)
	}
	if store.count() != 4 {
		t.Fatalf("each resource metric must persist an independent snapshot, got %d", store.count())
	}
	for _, metric := range []string{"rds001_cpu_util", "rds002_mem_util", "rds083_conn_usage", "disk_io_usage"} {
		if !collector.collectedMetrics()[metric] {
			t.Fatalf("metric %s not collected: %+v", metric, collector.collectedMetrics())
		}
	}
	if aggregate.OriginalCount != 8 || aggregate.RetainedCount != 8 {
		t.Fatalf("aggregate point counts = %d/%d, want 8/8", aggregate.OriginalCount, aggregate.RetainedCount)
	}
	if aggregate.Period == 0 {
		t.Fatal("same-period RDS companion aggregate should retain its shared query period")
	}
	if got := evidenceIDs(aggregate); len(got) != 4 {
		t.Fatalf("aggregate evidence ids = %+v", got)
	}
	for _, obs := range observations {
		if obs.Status != EvidenceStatusOK || obs.EvidenceID == "" || obs.Data["resource_saturation"] != true {
			t.Fatalf("bad resource observation: %+v", obs)
		}
	}
	status, evidenceID, reason := resourceSaturationCoverage(&chatContextData{Observations: observations, ResourceEvidence: aggregate})
	if status != EvidenceCoverageOK || evidenceID == "" || reason != "" {
		t.Fatalf("coverage = %s/%s/%s, want complete ok", status, evidenceID, reason)
	}
}

func TestResourceSaturationCoverageUsesScenarioSpecificSpecs(t *testing.T) {
	collector := &resourceSaturationTestCollector{}
	alert := evidenceTestAlert()
	specs := scenarioCompanionSpecs(alert)
	observations, aggregate := collectResourceSaturation(context.Background(), collector, &resourceSaturationTestStore{}, "u-1", alert, specs, evidenceSnapshotOptions{})
	if len(observations) != 7 || aggregate == nil {
		t.Fatalf("unexpected hostsat collection: observations=%d aggregate=%+v", len(observations), aggregate)
	}
	if aggregate.Period != 0 {
		t.Fatalf("mixed SYS/AGT companion aggregate must not claim a single period, got %d", aggregate.Period)
	}
	status, evidenceID, reason := resourceSaturationCoverage(&chatContextData{Alert: alert, Observations: observations, ResourceEvidence: aggregate})
	if status != EvidenceCoverageOK || evidenceID == "" || reason != "" {
		t.Fatalf("hostsat coverage must use ECS companion specs, got %s/%s/%s", status, evidenceID, reason)
	}

	rdsAlert := rdsConnectionTestAlert()
	rdsSpecs := scenarioCompanionSpecs(rdsAlert)
	rdsObservations, rdsAggregate := collectResourceSaturation(context.Background(), collector, &resourceSaturationTestStore{}, "u-1", rdsAlert, rdsSpecs, evidenceSnapshotOptions{})
	status, evidenceID, reason = resourceSaturationCoverage(&chatContextData{Alert: rdsAlert, Observations: rdsObservations, ResourceEvidence: rdsAggregate})
	if status != EvidenceCoverageOK || evidenceID == "" || reason != "" {
		t.Fatalf("rdsconn coverage must include connection count/active aspects, got %s/%s/%s", status, evidenceID, reason)
	}
}

func TestCollectECSResourceSaturationRecordsSkippedCompanions(t *testing.T) {
	alert := evidenceTestAlert()
	delete(alert.Labels, "instance_id")
	alert.Labels["mount_point"] = "/var/lib/docker" // 主指标仍可推导，实例级伴随维度不可定位
	specs := scenarioCompanionSpecs(alert)
	collector := &resourceSaturationTestCollector{}
	observations, aggregate := collectResourceSaturation(context.Background(), collector, &resourceSaturationTestStore{}, "u-1", alert, specs, evidenceSnapshotOptions{})
	if len(observations) != len(specs) {
		t.Fatalf("skipped companions must leave one observation per spec, got %d want %d", len(observations), len(specs))
	}
	if len(collector.queries) != 0 {
		t.Fatalf("missing instance dimension must not reach provider: %+v", collector.queries)
	}
	if aggregate != nil {
		t.Fatalf("skipped companions must not fabricate aggregate evidence: %+v", aggregate)
	}
	for _, obs := range observations {
		if obs.Status != EvidenceStatusSkipped || obs.Reason != "missing_dimension_instance_id" {
			t.Fatalf("companion observation = %s/%s, want skipped missing_dimension_instance_id", obs.Status, obs.Reason)
		}
		if obs.Data["resource_saturation"] != true || obs.Data["resource_aspect"] == "" {
			t.Fatalf("skipped companion lost resource metadata: %+v", obs.Data)
		}
	}
	status, evidenceID, reason := resourceSaturationCoverage(&chatContextData{Alert: alert, Observations: observations, ResourceEvidence: aggregate})
	if status != EvidenceCoverageMissing || evidenceID != "" || !strings.Contains(reason, "missing_dimension_instance_id") {
		t.Fatalf("skipped companion coverage = %s/%s/%s, want missing with explicit reason", status, evidenceID, reason)
	}
}

func TestResourceSaturationCoverageUnobservedSpecsAreMissingNotFailed(t *testing.T) {
	alert := evidenceTestAlert()
	observations := []ChatObservation{{
		ToolCode: chatToolMetricsQuery,
		Status:   EvidenceStatusSkipped,
		Reason:   "missing_dimension_instance_id",
		Data: map[string]any{
			"resource_saturation": true,
			"resource_aspect":     "memory",
			"metric":              "mem_usedPercent",
		},
	}}
	status, evidenceID, reason := resourceSaturationCoverage(&chatContextData{Alert: alert, Observations: observations})
	if status != EvidenceCoverageMissing || evidenceID != "" {
		t.Fatalf("unobserved companion specs must be missing coverage, got %s/%s/%s", status, evidenceID, reason)
	}
	if !strings.Contains(reason, "memory:missing_dimension_instance_id") || !strings.Contains(reason, "io_wait:not_collected") {
		t.Fatalf("coverage reason must distinguish skipped and unobserved aspects: %q", reason)
	}

	observations[0].Status = EvidenceStatusError
	observations[0].Reason = "permission_denied"
	status, _, _ = resourceSaturationCoverage(&chatContextData{Alert: alert, Observations: observations})
	if status != EvidenceCoverageFailed {
		t.Fatalf("hard collection failure must remain failed coverage, got %s", status)
	}
}

func TestCollectPostgresResourceSaturationCapsAggregateView(t *testing.T) {
	collector := &resourceSaturationTestCollector{points: 100}
	observations, aggregate := collectResourceSaturation(context.Background(), collector, &resourceSaturationTestStore{}, "u-1", longTransactionTestAlert(), postgresResourceSaturationMetrics, evidenceSnapshotOptions{
		MaxBytes: 4000,
	})
	if len(observations) != 4 || aggregate == nil {
		t.Fatalf("unexpected capped collection: observations=%d aggregate=%+v", len(observations), aggregate)
	}
	if !aggregate.Truncated || len(aggregate.Metrics) != 4 {
		t.Fatalf("aggregate view must be byte-capped but keep metric statistics: %+v", aggregate)
	}
	for _, metric := range aggregate.Metrics {
		if len(metric.Points) != 0 || metric.EvidenceID == "" || metric.Peak == nil {
			t.Fatalf("capped aggregate metric lost stats/evidence anchor: %+v", metric)
		}
	}
}

func TestCollectPostgresResourceSaturationExcludesZeroDataSeries(t *testing.T) {
	collector := &resourceSaturationTestCollector{empty: true}
	observations, aggregate := collectResourceSaturation(context.Background(), collector, &resourceSaturationTestStore{}, "u-1", longTransactionTestAlert(), postgresResourceSaturationMetrics, evidenceSnapshotOptions{})
	if len(observations) != 4 {
		t.Fatalf("expected four collection observations, got %d", len(observations))
	}
	if aggregate != nil {
		t.Fatalf("zero-data series must not enter aggregate view/facts: %+v", aggregate)
	}
	status, evidenceID, reason := resourceSaturationCoverage(&chatContextData{Observations: observations, ResourceEvidence: aggregate})
	if status != EvidenceCoverageMissing || evidenceID != "" || !strings.Contains(reason, "no_data_points") {
		t.Fatalf("zero-data coverage = %s/%s/%s, want missing without evidence anchor", status, evidenceID, reason)
	}
}

func TestResourceSaturationCoveragePartialAndFailure(t *testing.T) {
	observations := []ChatObservation{}
	for _, spec := range postgresResourceSaturationMetrics {
		observations = append(observations, ChatObservation{
			Status: EvidenceStatusOK, EvidenceID: "ev-" + spec.Aspect,
			Data: map[string]any{"resource_saturation": true, "resource_aspect": spec.Aspect, "metric": spec.Metric, "point_count": 2},
		})
	}
	observations[1].Status = EvidenceStatusError
	observations[1].Reason = "metric query timeout"
	observations[1].EvidenceID = "ev-memory-failed"
	status, evidenceID, reason := resourceSaturationCoverage(&chatContextData{Observations: observations})
	if status != EvidenceCoveragePartial || evidenceID == "" || !strings.Contains(reason, "memory:metric query timeout") {
		t.Fatalf("partial coverage = %s/%s/%s", status, evidenceID, reason)
	}

	for i := range observations {
		observations[i].Status = EvidenceStatusError
		observations[i].Reason = "denied"
	}
	status, evidenceID, _ = resourceSaturationCoverage(&chatContextData{Observations: observations})
	if status != EvidenceCoverageFailed || evidenceID != "" {
		t.Fatalf("failed coverage = %s/%s", status, evidenceID)
	}

	zeroData := []ChatObservation{}
	for _, spec := range postgresResourceSaturationMetrics {
		zeroData = append(zeroData, ChatObservation{
			Status: EvidenceStatusOK, EvidenceID: "ev-" + spec.Aspect,
			Data: map[string]any{"resource_saturation": true, "resource_aspect": spec.Aspect, "metric": spec.Metric, "point_count": 0},
		})
	}
	status, _, zeroReason := resourceSaturationCoverage(&chatContextData{Observations: zeroData})
	if status != EvidenceCoverageMissing || !strings.Contains(zeroReason, "no_data_points") {
		t.Fatalf("zero-data coverage = %s/%s, want missing", status, zeroReason)
	}

	status, _, _ = resourceSaturationCoverage(&chatContextData{})
	if status != EvidenceCoverageOptional {
		t.Fatalf("uncollected optional evidence status = %s", status)
	}
	status, _, denialReason := resourceSaturationCoverage(&chatContextData{Observations: []ChatObservation{{
		ToolCode: chatToolMetricsQuery, Status: "denied", Reason: "tool permission denied",
	}}})
	if status != EvidenceCoverageFailed || !strings.Contains(denialReason, "tool permission denied") {
		t.Fatalf("metrics permission denial must be visible in optional coverage: %s/%s", status, denialReason)
	}
}

func TestAnalyzeServiceIncludesResourceSaturationEvidence(t *testing.T) {
	invoker := &fakeToolInvoker{resp: &toolgateway.ToolResponse{Allowed: true, Data: map[string]any{}}}
	collector := &resourceSaturationTestCollector{}
	svc := NewAnalyzeService(&fakeAnalyzeAlertReader{alert: longTransactionTestAlert()}, invoker, "provider-1", NoopAuditRecorder{})
	svc.SetMetricEvidence(collector)
	svc.SetEvidenceSnapshots(&resourceSaturationTestStore{}, 0)

	out, err := svc.AnalyzeAlert(context.Background(), "u-1", AnalyzeAlertInput{AlertID: "a1", IncludeMetrics: true})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	resource, ok := invoker.captured.Payload["resource_saturation"].(*MetricEvidenceResult)
	if !ok || len(resource.Metrics) != 4 {
		t.Fatalf("provider payload missing resource saturation evidence: %#v", invoker.captured.Payload["resource_saturation"])
	}
	entries, ok := invoker.captured.Payload["resource_saturation_collection"].([]map[string]any)
	if !ok || len(entries) != 4 {
		t.Fatalf("provider payload missing collection entries: %#v", invoker.captured.Payload["resource_saturation_collection"])
	}
	if !strings.Contains(invoker.captured.UserPrompt, "resource_saturation_collection") {
		t.Fatal("type-c user prompt must carry per-aspect collection states")
	}
	if out.Diagnosis == nil || out.Diagnosis.Coverage == nil {
		t.Fatalf("diagnosis coverage missing: %+v", out)
	}
	var item *EvidenceCoverageItem
	for i := range out.Diagnosis.Coverage.Items {
		if out.Diagnosis.Coverage.Items[i].Evidence == "resource_saturation_metrics" {
			item = &out.Diagnosis.Coverage.Items[i]
		}
	}
	if item == nil || item.Status != EvidenceCoverageOK || item.EvidenceID == "" {
		t.Fatalf("resource saturation coverage item = %+v", item)
	}
	foundResourceRef := false
	for _, ref := range out.References {
		if strings.Contains(ref, "ev-rds001-cpu-util") {
			foundResourceRef = true
		}
	}
	if !foundResourceRef {
		t.Fatalf("resource evidence reference missing: %+v", out.References)
	}
}

func TestChatCollectsResourceSaturationForLongTransactionAlert(t *testing.T) {
	svc, repo, _, _, _, _ := newChatTestService(t)
	svc.alerts = &fakeAnalyzeAlertReader{alert: longTransactionTestAlert()}
	collector := &resourceSaturationTestCollector{}
	svc.evidence = collector
	svc.SetEvidenceSnapshots(&resourceSaturationTestStore{}, 0)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1"})

	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "分析这条长事务告警",
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	metrics := collector.collectedMetrics()
	for _, metric := range []string{"oldest_transaction_duration", "rds001_cpu_util", "rds002_mem_util", "rds083_conn_usage", "disk_io_usage"} {
		if !metrics[metric] {
			t.Fatalf("metric %s not collected in chat path: %+v", metric, metrics)
		}
	}
	if result.Answer.Diagnosis == nil {
		t.Fatalf("diagnosis missing: %+v", result.Answer)
	}
	foundCPU := false
	foundMemory := false
	for _, fact := range result.Answer.Diagnosis.Facts {
		if strings.Contains(fact.Statement, "rds001_cpu_util") && strings.Contains(fact.EvidenceID, "ev-rds001-cpu-util") {
			foundCPU = fact.Pointer == "/metrics/0"
		}
		if strings.Contains(fact.Statement, "rds002_mem_util") && strings.Contains(fact.EvidenceID, "ev-rds002-mem-util") {
			foundMemory = fact.Pointer == "/metrics/0"
		}
	}
	if !foundCPU || !foundMemory {
		t.Fatalf("resource saturation facts must point into independent snapshots: %+v", result.Answer.Diagnosis.Facts)
	}
}

func TestResourceEvidenceIDsAreValidAnswerCitations(t *testing.T) {
	id := "ev-11111111-1111-1111-1111-111111111111"
	data := withEvidenceEnvelopes(&chatContextData{ResourceEvidence: &MetricEvidenceResult{
		Status:  EvidenceStatusOK,
		Metrics: []MetricEvidence{{Metric: "rds001_cpu_util", EvidenceID: id}},
	}})
	answer := ChatAnswer{Summary: "CPU 伴随升高 " + id}
	validation := validateAnswerReferences(&answer, data)
	if validation.failed() {
		t.Fatalf("resource evidence citation must be accepted: %+v", validation)
	}

	failedID := "ev-22222222-2222-2222-2222-222222222222"
	data = withEvidenceEnvelopes(&chatContextData{Observations: []ChatObservation{{Status: EvidenceStatusError, EvidenceID: failedID}}})
	answer = ChatAnswer{Summary: "引用失败证据 " + failedID}
	validation = validateAnswerReferences(&answer, data)
	if !validation.failed() || len(validation.FailedIDs) != 1 {
		t.Fatalf("failed resource observation citation must be rejected: %+v", validation)
	}
}
