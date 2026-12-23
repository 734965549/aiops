package application

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/internal/ai/evidence"
)

type fakeCoverageScanner struct {
	rows      []aiAnalysisOutputCoverageRowFixture
	err       error
	gotLimit  int
	gotSince  time.Time
	callCount int
}

type aiAnalysisOutputCoverageRowFixture = AnalysisOutputCoverageRow

func (f *fakeCoverageScanner) ScanCoverageRows(ctx context.Context, since time.Time, limit int) ([]AnalysisOutputCoverageRow, error) {
	f.gotSince = since
	f.gotLimit = limit
	f.callCount++
	return f.rows, f.err
}

type fakeGapDetailPort struct {
	occurrences []EvidenceGapOccurrence
	total       int64
	err         error
	gotCode     string
	gotLimit    int
	gotOffset   int
}

func (f *fakeGapDetailPort) ListGapOccurrences(ctx context.Context, gapCode string, since time.Time, limit, offset int) ([]EvidenceGapOccurrence, int64, error) {
	f.gotCode = gapCode
	f.gotLimit = limit
	f.gotOffset = offset
	return f.occurrences, f.total, f.err
}

type fakeProbeRepo struct {
	rows []domain.GapProbeResult
	err  error
}

func (f *fakeProbeRepo) Upsert(ctx context.Context, result *domain.GapProbeResult) error {
	return nil
}

func (f *fakeProbeRepo) ListLatest(ctx context.Context) ([]domain.GapProbeResult, error) {
	return f.rows, f.err
}

func (f *fakeProbeRepo) DeleteExcept(ctx context.Context, probeType string, keepTargetKeys []string) error {
	return nil
}

func coverageJSON(t *testing.T, items []map[string]string) json.RawMessage {
	t.Helper()
	payload := map[string]interface{}{"profile": "postgres.long_transaction.v2", "status": "ok", "items": items}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func gapItem(evidenceName, status, gapCode string) map[string]string {
	return map[string]string{"evidence": evidenceName, "level": "required", "status": status, "gap_code": gapCode}
}

func TestEvidenceGapSummaryAggregatesByGapCode(t *testing.T) {
	now := time.Now()
	scanner := &fakeCoverageScanner{rows: []AnalysisOutputCoverageRow{
		{OutputID: "o1", AlertID: "a1", RunType: "analyze_alert", CreatedAt: now.Add(-time.Hour), Coverage: coverageJSON(t, []map[string]string{
			gapItem("postgres_activity", "ok", ""),
			gapItem("application_log", "missing", evidence.GapLTSNotConfigured),
		})},
		{OutputID: "o2", AlertID: "a2", RunType: "analyze_alert", CreatedAt: now.Add(-2 * time.Hour), Coverage: coverageJSON(t, []map[string]string{
			gapItem("application_log", "missing", evidence.GapLTSNotConfigured),
			gapItem("workload_resolution", "missing", evidence.GapCCERBACDenied),
		})},
		{OutputID: "o3", AlertID: "a1", RunType: "chat_message", CreatedAt: now.Add(-3 * time.Hour), Coverage: coverageJSON(t, []map[string]string{
			gapItem("application_log", "missing", evidence.GapLTSNotConfigured),
		})},
	}}
	svc := NewEvidenceGapService(scanner, nil, nil)
	summary, err := svc.Summary(context.Background(), 168)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Truncated || summary.ScannedRows != 3 {
		t.Fatalf("unexpected scan state: truncated=%v rows=%d", summary.Truncated, summary.ScannedRows)
	}
	var lts, rbac *EvidenceGapSummaryItem
	for i := range summary.Items {
		switch summary.Items[i].GapCode {
		case evidence.GapLTSNotConfigured:
			lts = &summary.Items[i]
		case evidence.GapCCERBACDenied:
			rbac = &summary.Items[i]
		}
	}
	if lts == nil || rbac == nil {
		t.Fatalf("expected both gap codes present: %+v", summary.Items)
	}
	// lts：3 次出现、2 个不同告警（a1 两行只算一个告警）。
	if lts.OccurrenceCount != 3 || lts.AlertCount != 2 {
		t.Fatalf("lts aggregation wrong: %+v", lts)
	}
	if len(lts.EvidenceItems) != 1 || lts.EvidenceItems[0] != "application_log" {
		t.Fatalf("lts evidence items wrong: %+v", lts.EvidenceItems)
	}
	if len(lts.SampleAlerts) != 2 {
		t.Fatalf("lts sample alerts wrong: %+v", lts.SampleAlerts)
	}
	// a1 最新出现于 o1（1 小时前），样例按时间倒序。
	if lts.SampleAlerts[0].AlertID != "a1" {
		t.Fatalf("sample ordering wrong: %+v", lts.SampleAlerts)
	}
	if lts.Remediation.Owner != "cloud_ops" || lts.Remediation.Priority != "p1" {
		t.Fatalf("remediation not attached: %+v", lts.Remediation)
	}
	// p1 的 lts 必须排在 p1 的 rbac 前或相邻——两者同优先级时按告警数：lts(2) > rbac(1)。
	if summary.Items[0].GapCode != evidence.GapLTSNotConfigured {
		t.Fatalf("priority ordering wrong: %+v", summary.Items)
	}
	if rbac.AlertCount != 1 || rbac.OccurrenceCount != 1 {
		t.Fatalf("rbac aggregation wrong: %+v", rbac)
	}
}

func TestEvidenceGapSummaryMergesProbeOnlyCodes(t *testing.T) {
	now := time.Now()
	scanner := &fakeCoverageScanner{rows: []AnalysisOutputCoverageRow{}}
	probes := &fakeProbeRepo{rows: []domain.GapProbeResult{
		{ProbeResultID: "p1", ProbeType: domain.GapProbeTypeCCERBACPods, TargetKey: "acc1/cluster-a", GapCode: evidence.GapCCERBACDenied, Status: domain.GapProbeStatusGap, ProbedAt: now.Add(-time.Hour)},
		{ProbeResultID: "p2", ProbeType: domain.GapProbeTypeCCERBACPods, TargetKey: "acc1/cluster-b", GapCode: evidence.GapCCERBACDenied, Status: domain.GapProbeStatusError, ProbedAt: now.Add(-30 * time.Minute)},
		{ProbeResultID: "p3", ProbeType: domain.GapProbeTypeCCERBACPods, TargetKey: "acc1/cluster-c", GapCode: evidence.GapCCERBACDenied, Status: domain.GapProbeStatusOK, ProbedAt: now.Add(-20 * time.Minute)},
	}}
	svc := NewEvidenceGapService(scanner, nil, probes)
	summary, err := svc.Summary(context.Background(), 168)
	if err != nil {
		t.Fatal(err)
	}
	// 窗口内无诊断缺口，但探测发现的码必须出现（闭环 C：不等告警发生才发现）。
	if len(summary.Items) != 1 {
		t.Fatalf("expected exactly one probe-only item: %+v", summary.Items)
	}
	item := summary.Items[0]
	if item.GapCode != evidence.GapCCERBACDenied {
		t.Fatalf("wrong gap code: %s", item.GapCode)
	}
	if item.Probe == nil {
		t.Fatalf("probe aggregate missing: %+v", item)
	}
	if item.Probe.TargetsTotal != 3 || item.Probe.TargetsGap != 1 || item.Probe.TargetsError != 1 {
		t.Fatalf("probe aggregate wrong: %+v", item.Probe)
	}
	// ok 目标计入总数但不在 gap/error/unknown 计数里。
	if item.Probe.TargetsUnknown != 0 {
		t.Fatalf("unknown count wrong: %+v", item.Probe)
	}
	if len(item.Probe.SampleTargets) != 1 || item.Probe.SampleTargets[0] != "acc1/cluster-a" {
		t.Fatalf("sample targets wrong: %+v", item.Probe.SampleTargets)
	}
	if item.Probe.LatestProbedAt.IsZero() {
		t.Fatal("latest probed at missing")
	}
}

func TestEvidenceGapSummaryOmitsHealthyProbeOnlyCodes(t *testing.T) {
	now := time.Now()
	scanner := &fakeCoverageScanner{rows: []AnalysisOutputCoverageRow{}}
	probes := &fakeProbeRepo{rows: []domain.GapProbeResult{
		{ProbeResultID: "p1", ProbeType: domain.GapProbeTypeCCERBACPods, TargetKey: "acc1/cluster-a", GapCode: evidence.GapCCERBACDenied, Status: domain.GapProbeStatusOK, ProbedAt: now.Add(-time.Minute)},
		{ProbeResultID: "p2", ProbeType: domain.GapProbeTypeLTSConfig, TargetKey: "lts:acc1", GapCode: evidence.GapLTSNotConfigured, Status: domain.GapProbeStatusOK, ProbedAt: now.Add(-time.Minute)},
		{ProbeResultID: "p3", ProbeType: domain.GapProbeTypeRDSParameters, TargetKey: "rds:acc1/inst-1", GapCode: evidence.GapRDSLogDisconnectionsOff, Status: domain.GapProbeStatusGap, ProbedAt: now.Add(-time.Minute)},
	}}
	svc := NewEvidenceGapService(scanner, nil, probes)
	summary, err := svc.Summary(context.Background(), 168)
	if err != nil {
		t.Fatal(err)
	}
	if len(summary.Items) != 1 || summary.Items[0].GapCode != evidence.GapRDSLogDisconnectionsOff {
		t.Fatalf("only probe-detected gaps should remain: %+v", summary.Items)
	}
}

func TestEvidenceGapSummaryTruncation(t *testing.T) {
	scanner := &fakeCoverageScanner{}
	svc := NewEvidenceGapService(scanner, nil, nil)
	svc.scanLimit = 2
	now := time.Now()
	scanner.rows = []AnalysisOutputCoverageRow{
		{OutputID: "o1", AlertID: "a1", CreatedAt: now, Coverage: coverageJSON(t, []map[string]string{gapItem("x", "missing", evidence.GapLTSNotConfigured)})},
		{OutputID: "o2", AlertID: "a2", CreatedAt: now, Coverage: coverageJSON(t, []map[string]string{gapItem("x", "missing", evidence.GapLTSNotConfigured)})},
		{OutputID: "o3", AlertID: "a3", CreatedAt: now, Coverage: coverageJSON(t, []map[string]string{gapItem("x", "missing", evidence.GapLTSNotConfigured)})},
	}
	summary, err := svc.Summary(context.Background(), 168)
	if err != nil {
		t.Fatal(err)
	}
	if !summary.Truncated {
		t.Fatal("expected truncated=true when rows exceed scan limit")
	}
	if summary.ScannedRows != 2 {
		t.Fatalf("scanned rows wrong: %d", summary.ScannedRows)
	}
	// 扫描口探测：limit+1 传给仓储用于截断检测。
	if scanner.gotLimit != 3 {
		t.Fatalf("scan limit probe wrong: %d", scanner.gotLimit)
	}
}

func TestEvidenceGapSummaryWindowValidation(t *testing.T) {
	svc := NewEvidenceGapService(&fakeCoverageScanner{}, nil, nil)
	summary, err := svc.Summary(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if summary.WindowHours != 168 {
		t.Fatalf("default window wrong: %d", summary.WindowHours)
	}
	summary, _ = svc.Summary(context.Background(), 24*365)
	if summary.WindowHours != 168 {
		t.Fatalf("out-of-range window should fall back to 168: %d", summary.WindowHours)
	}
}

type fakeProbeTargetMetadataResolver struct {
	metadata map[string]ProbeTargetMetadata
}

func (f *fakeProbeTargetMetadataResolver) ResolveProbeTargets(ctx context.Context, targets []EvidenceGapProbeTarget) map[string]ProbeTargetMetadata {
	return f.metadata
}

func TestEvidenceGapProbeTargetsFilterAndOrder(t *testing.T) {
	now := time.Now()
	probes := &fakeProbeRepo{rows: []domain.GapProbeResult{
		{ProbeResultID: "p1", ProbeType: domain.GapProbeTypeRDSParameters, TargetKey: "rds:acc1/inst-b", GapCode: evidence.GapRDSLogDisconnectionsOff, Status: domain.GapProbeStatusOK, ProbedAt: now},
		{ProbeResultID: "p2", ProbeType: domain.GapProbeTypeRDSParameters, TargetKey: "rds:acc1/inst-a", GapCode: evidence.GapRDSLogDisconnectionsOff, Status: domain.GapProbeStatusGap, ProbedAt: now},
		{ProbeResultID: "p3", ProbeType: domain.GapProbeTypeCCERBACPods, TargetKey: "cce:acc1/cluster", GapCode: evidence.GapCCERBACDenied, Status: domain.GapProbeStatusOK, ProbedAt: now},
	}}
	svc := NewEvidenceGapService(nil, nil, probes)
	svc.SetProbeTargetMetadataResolver(&fakeProbeTargetMetadataResolver{metadata: map[string]ProbeTargetMetadata{
		"rds:acc1/inst-a": {DisplayName: "bi_prd_pg_a", AccountName: "华为ces只读", Region: "cn-south-1", ResourceID: "inst-a"},
	}})
	got, err := svc.ProbeTargets(context.Background(), evidence.GapRDSLogDisconnectionsOff)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].TargetKey != "rds:acc1/inst-a" || got[0].Status != domain.GapProbeStatusGap || got[1].TargetKey != "rds:acc1/inst-b" {
		t.Fatalf("probe targets filter/order wrong: %+v", got)
	}
	if got[0].DisplayName != "bi_prd_pg_a" || got[0].AccountName != "华为ces只读" || got[0].Region != "cn-south-1" || got[0].ResourceID != "inst-a" {
		t.Fatalf("probe target metadata not enriched: %+v", got[0])
	}
	if _, err := svc.ProbeTargets(context.Background(), "made_up_code"); !EvidenceGapUnknownCodeError(err) {
		t.Fatalf("expected unknown code error, got %v", err)
	}
}

func TestEvidenceGapDetailsValidation(t *testing.T) {
	details := &fakeGapDetailPort{occurrences: []EvidenceGapOccurrence{{OutputID: "o1"}}, total: 1}
	svc := NewEvidenceGapService(nil, details, nil)
	// 闭集外缺口码拒绝。
	if _, _, err := svc.Details(context.Background(), "made_up_code", 168, 50, 0); !EvidenceGapUnknownCodeError(err) {
		t.Fatalf("expected unknown code error, got %v", err)
	}
	if _, _, err := svc.Details(context.Background(), "", 168, 50, 0); !EvidenceGapUnknownCodeError(err) {
		t.Fatalf("expected error for empty code, got %v", err)
	}
	rows, total, err := svc.Details(context.Background(), evidence.GapLTSNotConfigured, 168, 500, -1)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(rows) != 1 {
		t.Fatalf("details wrong: %+v", rows)
	}
	// limit 超上限回落 200 内默认值，offset 负数归零。
	if details.gotLimit != 50 || details.gotOffset != 0 {
		t.Fatalf("pagination normalization wrong: limit=%d offset=%d", details.gotLimit, details.gotOffset)
	}
}
